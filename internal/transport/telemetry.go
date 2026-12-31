package transport

import (
	"net/http"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// serveTraced 只接续唯一的 W3C 父头，不继承供应商状态或身份字段。
// 只记录静态操作与状态码，避免路径变量、凭据、请求正文进入追踪后端。
func (h Handler) serveTraced(next http.Handler, w http.ResponseWriter, r *http.Request) {
	if h.Tracer == nil {
		next.ServeHTTP(w, r)
		return
	}
	carrier := propagation.MapCarrier{}
	if parents := r.Header.Values("traceparent"); len(parents) == 1 && tracePattern.MatchString(parents[0]) {
		carrier.Set("traceparent", parents[0])
	}
	ctx := (propagation.TraceContext{}).Extract(r.Context(), carrier)
	ctx, span := h.Tracer.Start(ctx, "workflow-definition HTTP", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	// 旧端口仍能读取 TraceFrom；此时应看到 SDK 生成的实际服务端 Span。
	local := propagation.MapCarrier{}
	(propagation.TraceContext{}).Inject(ctx, local)
	if parent := local.Get("traceparent"); parent != "" {
		meta := application.TraceFrom(ctx)
		meta.Parent = parent
		ctx = application.WithTrace(ctx, meta)
	}
	result := &spanResponse{ResponseWriter: w}
	next.ServeHTTP(result, r.WithContext(ctx))
	if result.status == 0 {
		result.status = http.StatusOK
	}
	span.SetAttributes(attribute.Int("http.response.status_code", result.status))
	if result.status >= http.StatusInternalServerError {
		span.SetStatus(codes.Error, "request failed")
	}
}

// spanResponse 保留最终响应码；中间 1xx 不会覆盖随后的业务结果。
// Unwrap 保留 net/http 对底层连接的控制能力。
type spanResponse struct {
	http.ResponseWriter
	status int
}

func (w *spanResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *spanResponse) WriteHeader(status int) {
	if w.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *spanResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}
