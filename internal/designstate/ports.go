// 端口分面口径：每个端口都是被调用方定义的窄接口，规则层不反向依赖装配层。
// Plan 归一化两种 schema 的节点与连线，不携带布局、凭据或运行期调度信息。
// PlanNode 的路径是封存稳定路径，归因与锁按同一路径逐段对账。
// PlanEdge 只保留同层端点与端口，跨层直连由 1.1 拓扑规则拒绝。
// CapabilityRequest 以组件类型、节点版本和契约摘要组成去重批查键。
// CapabilityFact 的可用性与处理器只是本次目标环境事实，不是运行授权。
// ResourceFact 区分精确版本事实与权限事实，缺任一项都不能形成许可。
// KnowledgeFact 的证据有效期由权威给出，本地不延长、不缓存正向结论。
// TerminalEvidence 的 202 受理不计入终态，永久拒绝证据才允许关闭门禁。
// Admission 记录统一生命周期门禁当前状态，CLOSED 之后不得重开。
// Coordination 是任务中心六坐标，不含 Bearer、旧 grant 或自报员工身份。
// PolicyProjection 只给稳定路径与失败传播策略，不返回业务表达式正文。
// PolicyEvidence 的 checked_at 取权威证据时刻，expires_at 不得被刷新。
// Store 不提供跨域查询；版本列表只用于断言版本选择路径未调用它。
// SaveRecord 把草稿替换、操作回执与原键响应绑在同一原子提交内。
// SealRecord 原子写不可变版本、回执与原键响应，草稿状态不因封存改变。
// AuthorityPort 的动作名只用于区分用途，不把动作名当作授权凭证。
// RegistryPort 的目录修订漂移由规则失败关闭，不按目录可见性放行。
// CapabilityPort 回包同长度同顺序是 D7 缺项／错序失败关闭的判定依据。
// ResourcePort 与 KnowledgePort 属不同责任域，任一未知都不互相替代。
// DebugPort 只提供门禁与终态证据，不创建任务、不写运行快照。
// ReconciliationPort 的当前纪元用于排除旧纪元缓存，资格证据须在线取回。
// Service 只组合端口、显式配置与时钟，不引入连接池、网络客户端或缓存。
// ExplicitEnterpriseCategories 缺省为空，企业上下文类别不因缺省启用。
// 注入时钟统一 UTC 口径，证据到期判定不用本地缓存时间放宽。
// 测试用 Fake 必须复现并发推进、原子提交与未知结果，不得放宽条件。
// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 所有外部事实通过注入式端口取得，Fake 实现不得放宽条件或伪造许可。
// Store 的原子提交在写版本与回执前复核期望快照，失败不留半成功条目。
// AuthorityPort 每次在线判权，权威未知返回 domain.ErrAuthUnavailable。
// CapabilityPort 回包须同长度同顺序逐项吻合，缺项或错序失败关闭。
// ResourcePort 确认精确版本与权限，目录已发布不能替代资源权威事实。
// KnowledgePort 只承接静态多库组合资格证据，不新增通用知识验权路由。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// PlanNode 是两种 schema 归一化后的节点事实；路径按封存稳定路径逐段比较。
type PlanNode struct {
	Path           []string
	ID             string
	Type           string
	Version        string
	ContractDigest string
	Standalone     bool
	Bindings       map[string]json.RawMessage
	Keys           []DependencyKey
}

// PlanEdge 只保留同一层内的连线；跨层直连由 1.1 拓扑规则单独拒绝。
type PlanEdge struct {
	From, To   []string
	SourcePort string
	TargetPort string
}

// Plan 是只读核验输入，不含布局、凭据或运行期调度信息。
type Plan struct {
	Schema   string
	Mode     string
	Workflow string
	Nodes    []PlanNode
	Edges    []PlanEdge
	Triggers []string
	Inputs   map[string]json.RawMessage
	Outputs  map[string]json.RawMessage
	Issues   []domain.Issue
}

// CapabilityRequest 按组件版本及摘要去重后的批查请求，顺序确定性由规则保证。
type CapabilityRequest struct {
	Type, Version, Digest string
}

// CapabilityFact 是引擎对目标环境实际可调度处理器、沙箱和双语言运行时的回包。
// 缺项、错序或环境不符一律失败关闭；单实例 PASS 不构成整图放行。
type CapabilityFact struct {
	Request     CapabilityRequest
	Handler     string
	Environment string
	Contract    string
	Major       string
	Sandbox     bool
	Runtimes    []string
	Available   bool
	InputPorts  []string
	OutputPorts []string
}

// ResourceFact 由资源权威确认精确版本及权限；目录已发布不能替代该事实。
type ResourceFact struct {
	Key        DependencyKey
	VersionOK  bool
	Permission bool
	Contract   string
}

// KnowledgeFact 是知识域对原资源版本、目标环境与组合资格的证据。
// 取证契约待联签，本包不新增通用知识验权路由，也不缓存正向结论。
type KnowledgeFact struct {
	Environment string
	Eligible    bool
	Versions    []DependencyKey
	Expires     time.Time
	Publisher   string
}

// TerminalEvidence 是同一准入 ID 的权威终态或永久拒绝证据；202 受理不算终态。
type TerminalEvidence struct {
	AdmissionID string
	Workflow    string
	Version     string
	Epoch       string
	Scope       string
	Terminal    bool
	Permanent   bool
	Accepted    bool
}

// Admission 记录统一生命周期门禁的当前状态；CLOSED 之后不得重开。
type Admission struct {
	ID, Workflow, Version, State, Epoch string
	Scope                               DebugScope
	Evidence                            string
}

// Coordination 是任务中心的六坐标，不含令牌、Bearer 或自报员工身份。
type Coordination struct {
	TaskID, AttemptID, RunID, Epoch string
	Workflow, Version               string
}

// PolicyProjection 只投影确切封存版本的稳定路径与失败传播策略。
type PolicyProjection struct {
	NodePath         []string `json:"node_path"`
	FailurePolicy    string   `json:"failure_policy"`
	AncestorPolicies []string `json:"ancestor_policies"`
}

// PolicyEvidence 是对账资格的在线证据；截止不得由本地时间刷新或延长。
type PolicyEvidence struct {
	Coordination
	Purpose                          string
	DefinitionDigest, ManifestDigest string
	PolicyRevision                   string
	CheckedAt, ExpiresAt             time.Time
	Policies                         []PolicyProjection
}

// Store 是注入式本地事务端口；Fake 只在端口内模拟并发与原子性。
// CommitSave 与 CommitSeal 均在提交前复核期望快照，失败不得留下半成功写入。
type Store interface {
	Draft(context.Context, Scope, string) (Snapshot, error)
	Version(context.Context, Scope, string, string) (VersionRecord, error)
	Versions(context.Context, Scope, string) ([]VersionRecord, error)
	Replay(context.Context, WriteKey) (ReplayRecord, bool, error)
	CommitSave(context.Context, WriteKey, Snapshot, Snapshot, SaveRecord) error
	CommitSeal(context.Context, WriteKey, Snapshot, SealRecord) error
}

// SaveRecord 把草稿全量替换、操作回执与原键响应绑定在同一原子提交内。
type SaveRecord struct {
	Receipt ReceiptRecord
	Replay  ReplayRecord
}

// SealRecord 原子写不可变版本、回执与原键响应；草稿状态不因封存改变。
type SealRecord struct {
	Version VersionRecord
	Receipt ReceiptRecord
	Replay  ReplayRecord
}

// AuthorityPort 每次动作在线判权；权威未知返回 ErrAuthUnavailable 而非旧许可。
type AuthorityPort interface {
	Authorize(context.Context, Principal, string, Fact) error
}

// RegistryPort 提供按当前调用身份过滤的完整节点目录；修订漂移由规则失败关闭。
type RegistryPort interface {
	Snapshot(context.Context, Principal, string) (domain.Registry, error)
}

// CapabilityPort 按版本与摘要去重批查引擎能力，回包须同长度同顺序逐项吻合。
type CapabilityPort interface {
	Batch(context.Context, Principal, []CapabilityRequest) ([]CapabilityFact, error)
}

// ResourcePort 核对精确资源版本与权限；未知权威一律失败关闭。
type ResourcePort interface {
	Confirm(context.Context, Principal, []DependencyKey) ([]ResourceFact, error)
}

// KnowledgePort 只用于静态多库组合资格取证；不以引擎处理器可用替代组合证据。
type KnowledgePort interface {
	Combination(context.Context, Principal, []DependencyKey, string) (KnowledgeFact, error)
}

// DebugPort 提供调试受理门禁与权威终态证据；不创建任务或运行快照。
type DebugPort interface {
	Admission(context.Context, Principal, string) (Admission, bool, error)
	Register(context.Context, Principal, Admission) error
	Close(context.Context, Principal, Admission) error
	Terminal(context.Context, Principal, string) (TerminalEvidence, error)
}

// ReconciliationPort 提供任务中心对账资格证据与当前纪元；缓存不能代替在线核验。
type ReconciliationPort interface {
	CurrentEpoch(context.Context, Principal, string, string) (string, error)
	Verify(context.Context, Principal, Coordination) (PolicyEvidence, error)
}

// Service 只组合注入端口与时钟；任何网络、数据库或连接池都不进入纯规则。
type Service struct {
	Store          Store
	Authority      AuthorityPort
	Registry       RegistryPort
	Capabilities   CapabilityPort
	Resources      ResourcePort
	Knowledge      KnowledgePort
	Debug          DebugPort
	Reconciliation ReconciliationPort
	// ExplicitEnterpriseCategories 是显式配置的企业上下文类别；缺省不启用。
	ExplicitEnterpriseCategories map[string]bool
	Now                          func() time.Time
	NewID                        func() string
}

// now 统一取注入时钟；证据到期判定从不使用本地缓存时间放宽。
// 统一取注入时钟。
// 设计意图：所有外部事实通过注入式端口取得，Fake 实现不得放宽条件或伪造许可。
// Store 的原子提交在写版本与回执前复核期望快照，失败不留半成功条目。
// AuthorityPort 每次在线判权，权威未知返回 domain.ErrAuthUnavailable。
// CapabilityPort 回包须同长度同顺序逐项吻合，缺项或错序失败关闭。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) now() time.Time {
	if s.Now == nil {
		return time.Time{}
	}
	return s.Now().UTC()
}

// newID 由注入端口分配稳定操作 ID，不把令牌或时间猜测当作 ID。
// 由注入端口分配稳定操作 ID。
// 设计意图：所有外部事实通过注入式端口取得，Fake 实现不得放宽条件或伪造许可。
// AuthorityPort 每次在线判权，权威未知返回 domain.ErrAuthUnavailable。
// CapabilityPort 回包须同长度同顺序逐项吻合，缺项或错序失败关闭。
// ResourcePort 确认精确版本与权限，目录已发布不能替代资源权威事实。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) newID() (string, error) {
	if s.NewID == nil {
		return "", domain.ErrUnavailable
	}
	id := s.NewID()
	if id == "" {
		return "", domain.ErrUnavailable
	}
	return id, nil
}

// authorize 每次调用在线验权；端口未装配不得降级为允许。
// 每次调用在线验权。
// 设计意图：所有外部事实通过注入式端口取得，Fake 实现不得放宽条件或伪造许可。
// CapabilityPort 回包须同长度同顺序逐项吻合，缺项或错序失败关闭。
// ResourcePort 确认精确版本与权限，目录已发布不能替代资源权威事实。
// KnowledgePort 只承接静态多库组合资格证据，不新增通用知识验权路由。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) authorize(ctx context.Context, p Principal, action string, f Fact) error {
	if s.Authority == nil {
		return domain.ErrAuthUnavailable
	}
	return s.Authority.Authorize(ctx, p, action, f)
}
