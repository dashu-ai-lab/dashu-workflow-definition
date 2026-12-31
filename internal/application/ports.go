// Package application 定义用例、事务边界与外部权威端口。
package application

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Caller 只能由凭证验证端创建；稳定标识必须包含受信调用方及委托主体。
type Caller struct {
	Scope                  domain.Scope
	Ref                    string
	Engine                 bool
	Governance             bool   // 仅由认证端设置，不能从 HTTP 头推断角色。
	DispatchGrant          string `json:"-"` // 本次请求携带的引用，不是身份或授权证明。
	VerifiedDraftOperation string `json:"-"`
	VerifiedDebugWorkflow  string `json:"-"`
	VerifiedDebugVersion   string `json:"-"`
}

// Target 供权威端核对动作、对象、用途及引擎任务委托；不会被数据库当作授权凭证。
type Target struct{ Workflow, Version, Owner, Purpose, Operation, ReleaseTarget string }

// Authority 负责验证服务受众、员工委托及当前对象动作授权；不可用必须拒绝。
type Authority interface {
	Authenticate(context.Context, string) (Caller, error)
	Authorize(context.Context, Caller, string, Target) error
}

// VersionAuthority 是专用跨域验权端口，不以普通对象读权限替代。
// Engine 分支须在线向治理验证 VERSION_READ，并核对持有者、范围、原派发引用、
// 当前尝试、用途、有效期及版本的两份摘要；调试分支须重验原员工的调试权限。
// 两种调用均不得依赖节点委托或已创建的调试任务，故障不得返回许可。
type VersionAuthority interface {
	EngineVersionAuthority
	DebugVersionAuthority
}

// EngineVersionAuthority 只绑定已认证 Engine 主体和原派发的确切版本。
type EngineVersionAuthority interface {
	AuthorizeEngineVersion(context.Context, Caller, domain.VersionSummary) error
}

// DebugVersionAuthority 独立核验治理调试受理代表的员工当前权限。
type DebugVersionAuthority interface {
	AuthorizeDebugVersion(context.Context, Caller, domain.VersionSummary) error
}

type draftOperationKey struct{}

// WithDraftOperation 由服务端路由写入已验真操作，绝不从转发请求头读取。
func WithDraftOperation(ctx context.Context, operation string) context.Context {
	return context.WithValue(ctx, draftOperationKey{}, operation)
}

// DraftOperation 读取当前路由绑定的操作；缺失时返回空串，由调用方按未验真拒绝。
func DraftOperation(ctx context.Context) string {
	operation, _ := ctx.Value(draftOperationKey{}).(string)
	return operation
}

// DraftPolicy 是独立于 Identity 的当前对象级决策权威。
// 实现不得把员工登录有效或 owner_ref 当作授权授予，必须在线判权。
type DraftPolicy interface {
	AuthorizeDraft(context.Context, domain.Scope, string, string, Target) error
}

// ValidationAuthority 对批准的节点注册表、端口、类型、策略和精确资源版本进行权威核验。
type ValidationAuthority interface {
	Check(context.Context, Caller, string, domain.Graph) (
		[]domain.Issue, []domain.Dependency, domain.Compatibility, error)
}

// Intent 只保存发布必要事实及稳定下游键，不包含令牌或审批事实。
type Intent struct {
	Reason     string `json:"reason"`
	Target     string `json:"release_target_ref"`
	Definition string `json:"definition_digest"`
	Manifest   string `json:"manifest_digest"`
	Key        string `json:"downstream_key"`
}

// Replay 缓存逻辑响应和业务响应头；追踪信息按每次 HTTP 请求重新生成。
type Replay struct {
	Status   int             `json:"status"`
	Data     json.RawMessage `json:"data"`
	ETag     string          `json:"etag,omitempty"`
	Location string          `json:"location,omitempty"`
}

// WriteKey 将键与规范化请求绑定，允许存储层在提交成功之前保持原子语义。
type WriteKey struct {
	Scope                     domain.Scope
	Caller, Kind, Key, Digest string
}

// Tx 只在本地事务内使用。回调内禁止发生远程调用。
type Tx interface {
	Draft(context.Context, domain.Scope, string) (domain.Draft, error)
	InsertDraft(context.Context, domain.Scope, string, domain.Draft) error
	UpdateDraft(context.Context, domain.Scope, string, domain.Draft) error
	Version(context.Context, domain.Scope, string, string) (domain.Version, error)
	InsertVersion(context.Context, domain.Scope, string, domain.Version) error
	Record(context.Context, WriteKey, domain.Receipt, Replay, *Intent) error
}

// Repository 不提供跨域查询；版本列表和定义列表按稳定键集分批取数据。
type Repository interface {
	Transact(context.Context, WriteKey, func(Tx) (Replay, error)) (Replay, error)
	Replay(context.Context, WriteKey) (Replay, bool, error)
	Draft(context.Context, domain.Scope, string) (domain.Draft, error)
	Version(context.Context, domain.Scope, string, string) (domain.Version, error)
	Receipt(context.Context, domain.Scope, string) (domain.Receipt, error)
	Definitions(context.Context, domain.Scope, string, string, time.Time, string, int) ([]domain.Summary, error)
	Versions(context.Context, domain.Scope, string, string, int64, int) ([]domain.VersionSummary, error)
}

// Service 注入 ID、时钟与端口，便于复验重放及封存竞争，不依赖运行时打桩。
type Service struct {
	Store     Repository
	Auth      Authority
	Validator ValidationAuthority
	Now       func() time.Time
	ID        func() (string, error)
}

// allow 同时维持本地服务边界：引擎仅允许读取确切版本，不可通过授权配置放开其它动作。
func (s Service) allow(ctx context.Context, c Caller, action string, t Target) error {
	// 跨域读取只能经过专用端口，通用对象动作不为这两类主体开放。
	if c.Engine || c.Governance {
		return domain.ErrDenied
	}
	return s.Auth.Authorize(ctx, c, action, t)
}

// now 统一 PostgreSQL 时间精度，避免重放或分页的排序键因截断改变。
func (s Service) now() time.Time { return s.Now().UTC().Truncate(time.Microsecond) }
