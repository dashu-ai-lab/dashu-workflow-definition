package bootstrap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// NewOTLPTracer 创建部署显式配置的 OTLP/HTTP 导出器，不修改进程全局追踪状态。
// 采样比例只用于无上游父链的根 Span；有效父链沿用父级采样决定。
// 宿主拥有生命周期，停止接收请求后应以有界上下文调用 Shutdown 刷新批次。
func NewOTLPTracer(ctx context.Context, endpoint string, roots *x509.CertPool,
	sampleRatio float64) (*sdktrace.TracerProvider, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.Path != "/v1/traces" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		!(sampleRatio > 0 && sampleRatio <= 1) {
		return nil, domain.ErrInput
	}
	// 独立客户端不读取代理配置或跟随跳转，采集数据只发往选定接收端。
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	client := &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: tlsConfig},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	exporter, err := otlptracehttp.New(ctx,
		otlptracehttp.WithEndpointURL(u.String()), otlptracehttp.WithHTTPClient(client),
		otlptracehttp.WithHeaders(map[string]string{}), otlptracehttp.WithTimeout(3*time.Second),
		otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}))
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	res := resource.NewSchemaless(attribute.String("service.name", "dashu-workflow-definition"))
	return sdktrace.NewTracerProvider(sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(sampleRatio))),
		sdktrace.WithBatcher(exporter, sdktrace.WithExportTimeout(4*time.Second))), nil
}
