package application

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// RequestIdentity 保存 HTTP 入口已从 TLS 和实际路由提取的认证材料。
// 指纹来自经过 CA 验证的直接连接，不是转发头；对象仅在确切版本读取路径设置。
// 该事实只用于认证路由分流，不直接授予对象权限。
type RequestIdentity struct {
	PeerSHA256        string
	Workflow, Version string
}

type requestIdentityKey struct{}

func WithRequestIdentity(ctx context.Context, material RequestIdentity) context.Context {
	return context.WithValue(ctx, requestIdentityKey{}, material)
}

func RequestIdentityFrom(ctx context.Context) RequestIdentity {
	material, _ := ctx.Value(requestIdentityKey{}).(RequestIdentity)
	return material
}

type debugObjectProofKey struct{}

// WithDebugObjectProof 仅在入口 DEBUG 专用身份验真后保存当前请求内的原始委托。
// 只供向 Identity 换取对象判权凭据，不写入 Caller、数据库、日志或 Governance 请求。
func WithDebugObjectProof(ctx context.Context, proof string) context.Context {
	return context.WithValue(ctx, debugObjectProofKey{}, proof)
}

func DebugObjectProofFrom(ctx context.Context) string {
	proof, _ := ctx.Value(debugObjectProofKey{}).(string)
	return proof
}

// DebugVersionPolicy 以已认证原员工、范围及本域不可变事实在线检查当前调试权限。
// Identity 的签发或验真成功不是该策略的允许结论；故障不得降级为所有者匹配。
// 这里只决定 Definition metadata 投影读取，不替 Governance 许可资源执行或创建任务。
type DebugVersionPolicy interface {
	AuthorizeDebugRead(context.Context, domain.Scope, string, domain.VersionSummary) error
}
