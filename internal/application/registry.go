package application

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// NodeRegistryReader 是读取执行域能力的出站端口。必须按当前已验证主体取得目录，
// 不能通过服务级全量缓存绕过环境、用户或动作授权。
type NodeRegistryReader interface {
	Read(context.Context, Caller) (domain.Registry, error)
}

// RegistryValidator 组装权威能力读取与领域静态规则。此阶段仅基础图可以封存，
// 资源核验端尚未签约；不得返回虚构的资源清单或将注册表可用判断当作资源授权。
type RegistryValidator struct{ Reader NodeRegistryReader }

// Check 每次校验都重新读取当前能力；封存由应用用例在数据库锁定后再次核对原修订。
// 返回的兼容性来自实际目录修订；空依赖清单只适用于确实不使用受管资源的基础图。
func (v RegistryValidator) Check(ctx context.Context, c Caller, mode string, g domain.Graph) (
	[]domain.Issue, []domain.Dependency, domain.Compatibility, error) {
	if v.Reader == nil || (mode != "DEBUG" && mode != "RELEASE") {
		return nil, nil, domain.Compatibility{}, domain.ErrUnavailable
	}
	registry, err := v.Reader.Read(ctx, c)
	if err != nil {
		return nil, nil, domain.Compatibility{}, err
	}
	issues, err := domain.CheckRegistry(g, registry)
	if err != nil || len(issues) > 0 {
		return issues, nil, domain.Compatibility{}, err
	}
	compat := domain.Compatibility{Schema: g.Schema, Registry: registry.Revision, Major: "1"}
	return issues, []domain.Dependency{}, compat, nil
}

var _ ValidationAuthority = RegistryValidator{}
