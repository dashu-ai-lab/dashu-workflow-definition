// Package handoff 以纯状态机与规则描述发布意图、交接、门禁与回执。
// 只复用本域的具名哨兵与应用层既有类型，不含网络、数据库或凭据。
package handoff

// 交接四态只描述本域操作与下游交接，不表示发布域已生效。
// PENDING 查原操作，RECONCILING 私有查证，REJECTED 收口，CONFIRMED 给引用。
// 四类状态之外不设「已生效」枚举，生效由发布域权威读回单独确认。
const (
	StatePending     = "PENDING"
	StateReconciling = "RECONCILING"
	StateRejected    = "REJECTED"
	StateConfirmed   = "CONFIRMED"
)

// 下游查证事实与 application.Handoff.State 使用同一口径。
// CONFIRMED 表示持久受理已纳入权威读回；ABSENT 只表示权威确认未登记。
const (
	FactConfirmed = "CONFIRMED"
	FactRejected  = "REJECTED"
	FactPending   = "PENDING"
	FactAbsent    = "ABSENT"
	FactUnknown   = "UNKNOWN"
)

// 原始查证判定是发布域私有入口的返回值，不直接充当交接状态。
const (
	DecisionAccepted    = "ACCEPTED"
	DecisionPending     = "PENDING"
	DecisionNotAccepted = "NOT_ACCEPTED"
	DecisionUnknown     = "UNKNOWN"
)

// 本域回执五类操作；只有 PUBLISH 进入交接状态机。
// 其余四类不展示 downstream_ref，也不借用发布域状态字段。
// 枚举稳定，避免客户端按文案推断操作含义。
// 校验只认精确字符串，不做大小写折叠或别名兼容。
const (
	KindCreate  = "CREATE"
	KindSave    = "SAVE"
	KindSeal    = "SEAL"
	KindPublish = "PUBLISH"
	KindArchive = "ARCHIVE"
)

// 门禁状态、阶段与动作；两阶段各用独立稳定键。
// 发布域在自己事务内办理提交、重试、接管与回滚，Definition 不代提交。
// ACTIVATE／ROLLBACK 均须当前 OPEN，纯停用不在此列。
const (
	GateOpen   = "OPEN"
	GateClosed = "CLOSED"

	PhaseSubmit   = "SUBMIT"
	PhaseRetry    = "RETRY"
	PhaseTakeover = "TAKEOVER"
	PhaseRollback = "ROLLBACK"
	PhasePureStop = "PURE_STOP"

	ActionActivate = "ACTIVATE"
	ActionRollback = "ROLLBACK"
)

// 规则输出动作；HOLD 表示保留在途并继续核对，不是永久拒绝。
// LOOKUP 只读查证，查证委托不具备写入资格。
// SUBMIT 只在严格重交条件或首次交接时成立，且必须同键同参。
const (
	ActionLookup   = "LOOKUP"
	ActionSubmit   = "SUBMIT"
	ActionReplay   = "REPLAY"
	ActionHold     = "HOLD"
	ActionNoAction = "NONE"
)

// 本域 202 只表示意图受理，不宣称发布域已受理或已生效。
// 创作台收到本域操作 ID 后只显示「意图受理」，交接状态另查原操作。
const (
	StatusAccepted   = "ACCEPTED"
	MeaningAccepted  = "INTENT_ACCEPTED"
	PurposeCandidate = "RELEASE_CANDIDATE"
)

// 唯一发布写入口；通用写入口与拼装引用一律不进入准备结论。
const (
	EntryPublication = "PUBLICATION_BINDING_OPERATION"
	EntryGeneric     = "GENERIC_WRITE"
)

// 权威不可用沿用已登记六位码语义，不在纯规则层构造响应正文。
const (
	CodeAuthUnavailable       = 503002
	CodeDependencyUnavailable = 503003
	CodeNone                  = 0
)

// 可披露的脱敏原因类别；不含无权任务、人员或资源标识。
// 只在 PUBLISH+REJECTED 分支给出，其他分支不返回失败原因。
// 未知原因一律脱敏为空，不把权威错误文案带进响应。
const (
	ReasonApprovalRejected   = "APPROVAL_REJECTED"
	ReasonTargetNotAvailable = "TARGET_NOT_AVAILABLE"
	ReasonPolicyDenied       = "POLICY_DENIED"
	ReasonVersionNotEligible = "VERSION_NOT_ELIGIBLE"
	ReasonPublishRejected    = "PUBLISH_REJECTED"
)

// 候选默认关闭，未联签的能力不得借常量开关提级。
// 失败关闭优先于便利路径，未知不推断受理或生效。

// 异步发布委托恢复未联签，本期分支恒不启用。
const AsyncDelegationRecoveryEnabled = false

// 六位码只用于本域失败语义标注，传输层沿用既有码表映射。
// 纯规则层不构造响应正文，也不新造第二套错误框架。
// 权威不可用时仍按 domain.Err* 具名哨兵上抛，原因链不进正文。

// Kinds 返回本域回执五类操作，顺序稳定，供表驱动用例核对。
func Kinds() []string {
	return []string{KindCreate, KindSave, KindSeal, KindPublish, KindArchive}
}

// 枚举顺序固定，避免把顺序差异写成接口契约变化。
// 未知枚举一律按待核对处理，不推断生效或拒绝。

// States 返回交接四类状态，不含下游受理或生效枚举。
func States() []string {
	return []string{StatePending, StateReconciling, StateRejected, StateConfirmed}
}

// ValidKind 只允许五类操作进入本域回执投影。
func ValidKind(kind string) bool {
	for _, k := range Kinds() {
		if k == kind {
			return true
		}
	}
	return false
}

// 校验失败返回 ErrInput 或保留在途，绝不兜底为成功。
// 五类与四类枚举互不混用，也不引入第五类交接状态。

// ValidState 只允许四类交接状态，未知枚举按待核对处理。
func ValidState(state string) bool {
	for _, s := range States() {
		if s == state {
			return true
		}
	}
	return false
}
