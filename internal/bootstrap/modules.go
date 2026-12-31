package bootstrap

import (
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Modules 是四模块窄端口的单一装配点，供目标增量操作按调用方定义注入。
// 组件目录、空间与定义、校验与封存、发布交接各占一个窄端口，互不共享写角色。
// 同宿主经端口直连，跨宿主才使用私有 HTTP 或可靠消息，不引入第二套宿主拓扑。
type Modules struct {
	Catalog    application.NodeRegistryReader
	Spaces     application.DraftPolicy
	Validation application.ValidationAuthority
	Handoff    application.PublicationAuthority
}

// Validate 要求四个端口齐备且非带类型 nil，任一缺失即失败关闭。
// 缺失时沿用具名哨兵错误，不注入演示适配器、不回落内存 fixture。
// 带类型 nil 由 reflect 判定，避免装配通过后首个调用才崩溃。
// 校验通过只证明可装配，不代表目标增量已接线、已联调或已放行。
// 端口与事务边界按模块评审，不引入通用跨模块权限。
func (m Modules) Validate() error {
	if !presentAuthority(m.Catalog) || !presentAuthority(m.Spaces) ||
		!presentAuthority(m.Validation) || !presentAuthority(m.Handoff) {
		return domain.ErrAuthUnavailable
	}
	return nil
}
