package handoff

// 本文件只定义注入式权威端口与纯数据结构，不装配任何实现。
// 设计边界：审批原输入读回、确切版本详情、批准绑定与在线判权分开注入。
// 任一权威缺失或不可用即失败关闭，不用本地缓存、旧档回执或汇总值兜底。
// 端口不接受员工令牌或短期委托，只传稳定主体引用与不可变业务坐标。
// 查证委托与写入委托职责分离，查证端口不提供投递能力。
// 本地事务登记端口不含远程能力，外部调用必须发生在事务提交之后。
// 门禁端口以原子回调串行更新，回调内只做本地规则判定。
// 两域分别原子落库、按原键重放与对账，不引入分布式提交。
// 所有失败语义沿用 domain.Err* 具名哨兵，不构造第二套错误框架。
// 坐标、双摘要与代次逐字段核对，缺项、改键或半条意图都视为冲突。
// 回执状态只描述本域操作与交接，不描述发布域生效。
// 可披露视图不含无权任务、人员或资源标识，也不回显原因链。
// 端口类型是 Fake／Stub 的注入点，测试可断言调用次数与调用顺序。
// 不持久化凭据：Claim.Caller 只是待核对的稳定主体引用。
// 权威账本窗口完整性、批准消费与在途消费由 Ledger 事实表达。
// 未知、超时或查无记录一律保留在途，不推断成功或永久拒绝。

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// ApprovalInputs 是控制面审批原输入读回的唯一来源。
// 空引用表示未披露；实现不得用审批 ID、绑定 ID 或预览结果拼装。
type ApprovalInputs interface {
	OriginalTarget(context.Context, domain.Scope, string) (string, error)
}

// VersionDetails 提供确切版本详情的一次读回，供预览、登记与送审共用。
type VersionDetails interface {
	Read(context.Context, domain.Scope, string, string) (Material, error)
}

// ApprovalBinding 复核批准绑定的确切版本、计划与代次。
// 批准绑定不能移用，材料变化须重新核对并按策略办理审批。
type ApprovalBinding interface {
	Bound(context.Context, domain.Scope, string) (Plan, error)
}

// WritePolicy 在线判定当前写入资格与权限代次，不接受客户端自报身份。
type WritePolicy interface {
	Current(context.Context, domain.Scope, string) (Permission, error)
}

// Authorities 汇总准备与送审阶段的只读权威端口，缺一即失败关闭。
type Authorities struct {
	Inputs   ApprovalInputs
	Versions VersionDetails
	Approval ApprovalBinding
	Policy   WritePolicy
}

// LifecycleGate 与迁入、归档共用同一串行边界，返回持久阻断事实。
type LifecycleGate interface {
	Check(context.Context, domain.Scope, string) (Lifecycle, error)
}

// IntentLedger 在同一本地事务登记意图、在途与原意图。
// 端口不含远程能力，外部调用必须在登记事务提交之后发生。
type IntentLedger interface {
	Register(context.Context, Registration) (application.Claim, error)
}

// PublicationAuthority 复用既有发布域适配边界，Submit 按原键去重。
type PublicationAuthority = application.PublicationAuthority

// AdmissionAuthority 只读核对权威终态证据，用于 CLOSED 前的证据回读。
type AdmissionAuthority interface {
	Outcome(context.Context, domain.Scope, string) (Outcome, error)
}

// OperationAuthority 只读核对发布域原操作的生效事实。
// 持久受理与首次生效 OPEN 之间的窗口不得提前结算。
type OperationAuthority interface {
	Effect(context.Context, domain.Scope, string) (Effect, error)
}

// GateStore 原子串行更新门禁；回调内只做本地规则判定，不得远程调用。
// 两域分别原子落库、按原键重放和对账，不引入分布式提交。
type GateStore interface {
	Update(context.Context, string, func(GateRecord) (GateRecord, error)) (GateRecord, error)
}

// 以下结构全部为值对象，不持有连接、客户端或上下文。
// 字段只承载可核对的非凭据事实，便于表驱动用例逐项断言。
// 提交与回执共用同一坐标口径，避免两处解析产生漂移。

// Material 是确切版本与批准计划共用的不可变坐标，含双摘要与代次。
type Material struct {
	Workflow   string
	Version    string
	Definition string // 定义摘要
	Manifest   string // 清单摘要
	Generation int64
	Purpose    string
}

// Plan 是批准绑定的确切版本、计划、原引用与权限代次。
type Plan struct {
	Approval   string
	Material   Material
	Target     string
	Permission int64
	Eligible   bool
	Recheck    bool
	Entry      string
}

// Permission 是当前在线判权结论，Allowed 不替代发布域自身验权。
type Permission struct {
	Allowed    bool
	Generation int64
}

// Lifecycle 是串行门禁的持久事实，Blocked 表示迁入或归档已阻断新准入。
type Lifecycle struct {
	Blocked bool
	Epoch   int
	Err     error
}

// 提交前先做在线验权与原键核对，再在事务内写当前强标签。
// 员工提交键只用于本域幂等，不得外泄为下游键。
// 权限代次用于复验，不作为授权凭证本身。

// Submission 是本域提交命令的只读事实，不含员工令牌或短期委托。
type Submission struct {
	Scope          domain.Scope
	Caller         string // 稳定主体引用，非凭据
	OperationID    string
	IdempotencyKey string
	Reason         string
	Plan           Plan
}

// Registration 是同事务登记的三项事实；下游键固定为本域 operation_id。
type Registration struct {
	Receipt      domain.Receipt
	Intent       application.Intent
	InFlight     bool
	Original     bool
	MaybeWritten bool
}

// Accepted 是本域 202 语义，只表示意图受理，不代表下游受理或生效。
type Accepted struct {
	OperationID  string
	Status       string
	Meaning      string
	State        string
	ExternalCall bool
}

// 交接事实与门禁事实分开表达，避免用门禁许可推断交接受理。
// 下游原 ID 即使已知，在确认交接前也不通过公开回执披露。
// 永久拒绝证据与委托失效、超时、查无记录严格区分。

// Fact 是按原键与固定材料私有查证的结论；Permanent 标记永久拒绝证据。
type Fact struct {
	Decision  string
	Ref       string
	Permanent bool
	Err       error
}

// Ledger 是接管查证的本地账本事实，全部为真才可能同键同参重交。
type Ledger struct {
	KeyValid              bool
	EverHadID             bool
	WindowComplete        bool
	NoAcceptance          bool
	NoApprovalConsumption bool
	NoInflightConsumption bool
	WriteAuthorized       bool
	ApprovalBound         bool
	GenerationMatch       bool
	MaybeWritten          bool
}

// Delegation 描述原员工委托状态；失效或续取失败不是下游拒绝证据。
type Delegation struct {
	Valid      bool
	RefreshErr error
}

// 状态机单步结论不触发外部调用，只描述下一步应做的查证或重交。
// 缺少任一账本事实就保持待核对，不重交、不换键、不重解析。
// 终态不再重开，受理／交接／生效三类确认彼此分离。
// 发布域持久受理与首次生效 OPEN 之间存在可查在途窗口。
// 账本窗口不完整、已见 ID 后 ABSENT、ID 不符都不允许同键重交。

// Step 是状态机单步结论，Resubmit 只在严格重交条件齐备时为真。
type Step struct {
	State      string
	Downstream *string
	OriginalID string
	Resubmit   bool
	LookupOnly bool
	Action     string
}

// Effect 是发布域可公开读取的原操作生效事实，缺任一字段即部分同步。
type Effect struct {
	Version          string
	Generation       int64
	EntriesConfirmed bool
	FirstOpen        bool
	Err              error
}

// Outcome 是权威终态证据回读结论，坐标或证据不符不得关闭门禁。
type Outcome struct {
	Verified         bool
	Permanent        bool
	CoordinatesMatch bool
	Err              error
}

// 两阶段各用独立稳定键，同阶段重试用原键，换键不改坐标。
// 初次登记原子固定可信租户、环境、工作流及阶段业务坐标。
// CLOSED 先到的证据也必须足以确定同一完整坐标。

// Admission 是发布域独立办理的准入请求，OPEN 与 CLOSED 键相互独立。
type Admission struct {
	ID         string
	Workflow   string
	State      string
	Action     string
	Phase      string
	Binding    string
	Operation  string
	Version    string
	Definition string
	Manifest   string
	Evidence   string
	Key        string
	Targets    []string
}

// 关闭后的墓碑不得重开，也不作为受理依据。
// 坐标与证据不符或结果未知时原门禁原样保留并继续对账。

// GateRecord 固定准入 ID、完整坐标、两阶段原键与当前门禁状态。
type GateRecord struct {
	ID          string
	State       string
	OpenKey     string
	CloseKey    string
	Coordinates Admission
}

// 可披露视图只给四类状态与五类操作，不推断生效。
// 权威不可用时明确错误码语义，不兜底假数据或旧回执。
// 未知回执显式标为待核对，不回放他人回执。

// ReceiptProjection 是可披露的本域回执视图，失败关闭且不带无权标识。
type ReceiptProjection struct {
	Receipt             domain.Receipt
	Handoff             string
	FailureReason       string
	PendingVerification bool
	Effective           bool
	Code                int
}
