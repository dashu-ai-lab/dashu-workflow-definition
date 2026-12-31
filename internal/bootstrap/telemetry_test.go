package bootstrap_test

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/infrastructure"

	collector "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// 表驱动核对导出器入参围栏：非法端点与越界采样比例都在装配前按具名哨兵拒绝。
// 断言拒绝后不产生 TracerProvider，避免失败后仍启动后台批次导出。
func TestOTLPTracerEndpointRules(t *testing.T) {
	cases := []struct {
		name     string
		endpoint string
		ratio    float64
	}{
		{"明文端点", "http://collector/v1/traces", 1},
		{"带查询参数", "https://collector/v1/traces?env=test", 1},
		{"带用户身份", "https://user@collector/v1/traces", 1},
		{"零采样比例", "https://collector/v1/traces", 0},
		{"超界采样比例", "https://collector/v1/traces", 1.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tp, err := bootstrap.NewOTLPTracer(context.Background(), tc.endpoint, nil, tc.ratio)
			if !errors.Is(err, domain.ErrInput) || tp != nil {
				t.Fatal("非法导出器参数未按具名哨兵拒绝")
			}
		})
	}
}

// 测试使用真实 HTTPS 上游和 OTLP protobuf 接收端，不使用内存 Span 导出器。
func TestOTLPExport(t *testing.T) {
	const parent = "00-aabbccddeeff00112233445566778899-1234567890abcdef-01"
	observed := make(chan string, 1)
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("tracestate") != "" || r.Header.Get("X-Request-ID") != "request-1" {
			t.Error("出站没有按约定保留请求 ID 或过滤 tracestate")
		}
		observed <- r.Header.Get("traceparent")
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer engine.Close()
	registry, err := infrastructure.NewRegistryHTTP(engine.URL, engine.Client(), traceCredentials{})
	if err != nil {
		t.Fatal(err)
	}
	payloads := make(chan *collector.ExportTraceServiceRequest, 1)
	collectorServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captureOTLP(t, payloads, w, r)
	}))
	defer collectorServer.Close()
	roots := x509.NewCertPool()
	roots.AddCert(collectorServer.Certificate())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tp, err := bootstrap.NewOTLPTracer(ctx, collectorServer.URL+"/v1/traces", roots, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := tp.Shutdown(ctx); err != nil {
			t.Error(err)
		}
	}()
	db, err := sql.Open("pgx", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() // 模拟的鉴权依赖故障发生在任何数据库读取前。
	runtime, err := bootstrap.NewObserved(db, traceAuthority{registry: registry}, authority{},
		&publisher{}, make([]byte, 32), tp)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, b, nil)
	req.Header.Set("Authorization", "Bearer secret-credential")
	req.Header.Set("traceparent", parent)
	req.Header.Set("tracestate", "vendor=private")
	req.Header.Set("X-Request-ID", "request-1")
	response := httptest.NewRecorder()
	runtime.Handler.ServeHTTP(response, req)
	status(t, response, http.StatusServiceUnavailable)
	if err := tp.ForceFlush(ctx); err != nil {
		t.Fatal(err)
	}
	var outgoing string
	select {
	case outgoing = <-observed:
	case <-ctx.Done():
		t.Fatal("未观察到上游请求")
	}
	select {
	case data := <-payloads:
		assertSpanChain(t, data, parent, outgoing)
	case <-ctx.Done():
		t.Fatal("未收到 OTLP 数据")
	}
}

func captureOTLP(t *testing.T, out chan<- *collector.ExportTraceServiceRequest,
	w http.ResponseWriter, r *http.Request) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != "/v1/traces" ||
		r.Header.Get("Content-Type") != "application/x-protobuf" {
		t.Error("非预期的 OTLP 请求")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 65536))
	data := new(collector.ExportTraceServiceRequest)
	if err != nil || proto.Unmarshal(body, data) != nil || strings.Contains(string(body), "secret-credential") ||
		strings.Contains(string(body), "vendor=private") || strings.Contains(string(body), "request-1") {
		t.Error("导出正文不合法或含敏感上下文")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out <- data
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(http.StatusOK)
}

func assertSpanChain(t *testing.T, data *collector.ExportTraceServiceRequest, parent, outgoing string) {
	t.Helper()
	var inbound, outbound *tracepb.Span
	for _, resource := range data.ResourceSpans {
		for _, scope := range resource.ScopeSpans {
			for _, span := range scope.Spans {
				switch span.Kind {
				case tracepb.Span_SPAN_KIND_SERVER:
					inbound = span
				case tracepb.Span_SPAN_KIND_CLIENT:
					outbound = span
				}
			}
		}
	}
	if inbound == nil || outbound == nil {
		t.Fatal("缺少服务端或客户端 Span")
	}
	sid, cid := hex.EncodeToString(inbound.SpanId), hex.EncodeToString(outbound.SpanId)
	if hex.EncodeToString(inbound.TraceId) != parent[3:35] ||
		hex.EncodeToString(inbound.ParentSpanId) != parent[36:52] ||
		hex.EncodeToString(outbound.TraceId) != parent[3:35] ||
		hex.EncodeToString(outbound.ParentSpanId) != sid ||
		sid == cid || outgoing != "00-"+parent[3:35]+"-"+cid+"-01" ||
		inbound.Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR ||
		outbound.Status.GetCode() != tracepb.Status_STATUS_CODE_ERROR {
		t.Fatal("导出 Span 的链路、出站传播或失败状态不一致")
	}
}

type traceCredentials struct{}

func (traceCredentials) ForCapabilities(context.Context, application.Caller) (string, error) {
	return "secret-credential", nil
}

type traceAuthority struct {
	authority
	registry *infrastructure.RegistryHTTP
}

func (a traceAuthority) Authenticate(ctx context.Context, _ string) (application.Caller, error) {
	caller, err := a.authority.Authenticate(ctx, "bff")
	if err != nil {
		return application.Caller{}, err
	}
	_, err = a.registry.Read(ctx, caller)
	return caller, err
}
