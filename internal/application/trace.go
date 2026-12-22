package application

import "context"

// Trace 是经过入口校验的技术追踪信息，不包含委托身份、凭据或业务正文。
// 适配器只读取这一上下文，不依赖 HTTP transport，后台恢复也可以独立建立追踪。
type Trace struct {
	RequestID string
	Parent    string
	State     string
}

type traceKey struct{}

// WithTrace 在本地请求上下文中传递元数据，不将追踪信息保存到幂等响应或授权模型。
func WithTrace(ctx context.Context, trace Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, trace)
}

// TraceFrom 返回当前技术上下文；无入站请求时允许为空，不能影响业务授权结果。
func TraceFrom(ctx context.Context) Trace {
	trace, _ := ctx.Value(traceKey{}).(Trace)
	return trace
}
