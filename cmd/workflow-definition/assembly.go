package main

import (
	"crypto/tls"
	"fmt"
)

// 启动期错误码沿用 transport.registeredErrors 的已登记六位码，不自行编号。
// 503002 表示权威不可用，400003 表示配置格式或围栏非法；两者均失败关闭。
// 具名常量避免把边界值散落在判定表达式里，便于与 DEF-TEST-01 档对照。
const (
	codeAuthorityUnavailable = 503002
	codeConfigInvalid        = 400003
	minCursorBytes           = 32
)

// startupFault 让启动期拒绝同时带已登记错误码与可安全展示的错误描述。
// 原因链、DSN、密钥与上游原始错误不进入该描述，也不写入日志或响应正文。
// 该类型只用于进程启动阶段，不替代 internal/domain 的具名哨兵错误。
type startupFault struct {
	code    int
	message string
}

// Error 输出「码：描述」，供组合根在监听之前统一打印固定分类。
// 描述按平台统一错误码规范收敛，不回显请求正文或配置值。
func (f startupFault) Error() string {
	return fmt.Sprintf("%d：%s", f.code, f.message)
}

// Validate 是 production 装配前的强制校验分面，与 --check-config 的静态校验分离。
// 缺任一权威、双向 TLS、游标密钥、数据库角色围栏或可信作用域均拒绝启动，
// 不回落演示适配器、内存 fixture 或静态角色。
// 校验通过只证明可装配，不代表已联签、真实联验或生产放行。
func Validate(c config, factory authorityFactory) error {
	// 生产权威工厂由部署构建注入；未注入时默认二进制不能监听。
	if factory == nil {
		return startupFault{codeAuthorityUnavailable, "未装配生产权威，拒绝启动"}
	}
	// 双向 TLS 与客户端 CA 是服务身份与受众判定的前置条件，不接受普通 Header 自报。
	if c.tls == nil || c.tls.ClientCAs == nil ||
		c.tls.ClientAuth != tls.RequireAndVerifyClientCert {
		return startupFault{codeConfigInvalid, "缺少双向 TLS 客户端 CA 或证书校验"}
	}
	// 游标完整性保护依赖部署提供的独立密钥，长度不足会使分页可伪造。
	if len(c.cursor) < minCursorBytes {
		return startupFault{codeConfigInvalid, "游标签名密钥长度不足"}
	}
	// 运行角色由 Load 的 DSN 围栏确定，进程不执行迁移也不提升权限。
	if c.database == nil || c.database.User == "" {
		return startupFault{codeConfigInvalid, "缺少最小权限数据库运行角色"}
	}
	// 租户与环境来自受信上下文，不接受请求体身份字段或代理转来的裸身份头。
	if c.scope.Tenant == "" || c.scope.Environment == "" {
		return startupFault{codeConfigInvalid, "缺少可信作用域"}
	}
	// 追踪端点与 CA 属于可观测设施；缺失不降级为无追踪的静默运行。
	if c.collector == "" || c.collectorRoots == nil {
		return startupFault{codeConfigInvalid, "缺少受控追踪端点或 CA"}
	}
	return nil
}
