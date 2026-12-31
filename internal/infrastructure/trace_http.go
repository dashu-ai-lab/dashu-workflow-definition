package infrastructure

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var outboundParent = regexp.MustCompile(`^00-[a-f0-9]{32}-[a-f0-9]{16}-[a-f0-9]{2}$`)
var outboundRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

// doTraced 分配每次请求（含目录各页）的 HTTP 客户端 Span。
// Span 只覆盖网络往返至响应头，不声称响应内容已通过上游契约检查。
// 上游错误消息、原始地址、游标和凭据均不进入追踪数据。
func doTraced(client *http.Client, req *http.Request, operation string) (*http.Response, error) {
	if err := outboundTrace(req); err != nil {
		return nil, err
	}
	parent := trace.SpanFromContext(req.Context())
	if !parent.SpanContext().IsValid() {
		return client.Do(req)
	}
	tracer := parent.TracerProvider().Tracer("workflow-definition/http-client")
	ctx, span := tracer.Start(req.Context(), operation, trace.WithSpanKind(trace.SpanKindClient))
	defer span.End()
	(propagation.TraceContext{}).Inject(ctx, propagation.HeaderCarrier(req.Header))
	req.Header.Del("tracestate")
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		span.SetStatus(codes.Error, "upstream transport failed")
		return nil, err
	}
	span.SetAttributes(attribute.Int("http.response.status_code", resp.StatusCode))
	if resp.StatusCode >= http.StatusBadRequest {
		span.SetStatus(codes.Error, "upstream rejected request")
	}
	return resp, nil
}

// outboundTrace 保持当前请求 ID，并为未装配追踪 SDK 的调用提供线规传播。
// 未确认的供应商 tracestate 不转发，且绝不将追踪字段作为访问凭据。
func outboundTrace(req *http.Request) error {
	trace := application.TraceFrom(req.Context())
	requestID := trace.RequestID
	if !outboundRequestID.MatchString(requestID) {
		id, err := randomHex(16)
		if err != nil {
			return err
		}
		requestID = id
	}
	p := trace.Parent
	root, flags := "", "00"
	if outboundParent.MatchString(p) && p[3:35] != strings.Repeat("0", 32) && p[36:52] != strings.Repeat("0", 16) {
		root, flags = p[3:35], p[53:55]
	} else {
		id, err := randomHex(16)
		if err != nil {
			return err
		}
		root = id
	}
	span, err := randomHex(8)
	if err != nil {
		return err
	}
	req.Header.Set("X-Request-ID", requestID)
	req.Header.Set("traceparent", "00-"+root+"-"+span+"-"+flags)
	return nil
}

// randomHex 从操作系统随机源分配非零技术标识；失败时拒绝出站而不是发送非法追踪 ID。
func randomHex(size int) (string, error) {
	data := make([]byte, size)
	if _, err := rand.Read(data); err != nil {
		return "", domain.ErrUnavailable
	}
	id := hex.EncodeToString(data)
	if id == strings.Repeat("0", size*2) {
		return "", domain.ErrUnavailable
	}
	return id, nil
}
