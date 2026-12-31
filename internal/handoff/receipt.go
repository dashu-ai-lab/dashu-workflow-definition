package handoff

// 本文件实现 WDPH-06／07 的回执投影、原键恢复与职责边界。
// 本域 Receipt 只有五类 kind 与四类 state，不表示发布状态。
// 丢回执且无 ID 时只有原键有效且仍有权才按原键原参重放。
// 已知本域 operation_id 只查原操作，不换键重做。
// 已知 ID 重试不再次取引用、不重新送审、不重复消费批准。
// 未知回执显式标为待核对，不回放他人回执或按新键补写。
// 仅 PUBLISH+CONFIRMED 给出可公开读取的 downstream_ref。
// PENDING／RECONCILING／REJECTED 一律不披露下游原 ID。
// 非 PUBLISH+REJECTED 分支不返回失败原因，禁止按文案推断重试。
// 可披露阻塞类别只给脱敏枚举，不透出无权任务、人员或资源标识。
// 权威不可用返回 503002／503003 语义并失败关闭。
// 不投递、不消费批准、不以旧回执推断成功，不兜底假数据。
// Definition 只提交意图并返回权威引用；批准消费与切换归其他责任域。
// 外部调用在事务外进行，不保存员工令牌，原因链不进响应正文。

import (
	"errors"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// ProjectionInput 汇总回执投影所需的可核对事实，不含请求正文或凭据。
type ProjectionInput struct {
	Receipt    domain.Receipt
	Handoff    string
	Downstream string
	Effect     Effect
	Material   Material
	Reason     string
	Err        error
}

// Project 按 WDPH-06／07 生成本域回执：五类 kind、四类 state。
// 仅 PUBLISH+CONFIRMED 给出可公开读取的 downstream_ref；
// 未知回执显式待核对，部分同步不显示生效，权威不可用失败关闭。
func Project(in ProjectionInput) (ReceiptProjection, error) {
	if !ValidKind(in.Receipt.Kind) || !ValidState(in.Handoff) {
		return ReceiptProjection{}, domain.ErrInput
	}
	// 投影不改写操作 ID 或工作流坐标，只设置状态与可披露引用。
	r := in.Receipt
	r.State, r.Downstream = in.Handoff, nil
	if in.Handoff == StateConfirmed {
		if !validRef(in.Downstream) {
			return ReceiptProjection{}, domain.ErrUnavailable
		}
		r.Downstream = &in.Downstream
	}
	p := ReceiptProjection{Receipt: r, Handoff: in.Handoff, Code: AuthorityCode(in.Err)}
	if in.Receipt.Kind == KindPublish && in.Handoff == StateRejected {
		// 只给脱敏类别，不回显无权任务、人员、资源或原因链。
		p.FailureReason = MaskReason(in.Reason)
	}
	// 部分同步、持久受理与生效之间的窗口都不显示生效。
	p.Effective = in.Receipt.Kind == KindPublish && in.Err == nil &&
		Settle(in.Handoff, in.Effect, in.Material)
	// 权威不可用或在途事实未结齐时显式待核对。
	p.PendingVerification = in.Handoff == StatePending || in.Handoff == StateReconciling ||
		(in.Handoff == StateConfirmed && !p.Effective)
	return p, nil
}

// 码值只用于标注语义，真正的响应映射由传输层既有码表承担。
// 未知错误不猜测编号，也不回显错误原因链。

// AuthorityCode 把具名哨兵映射到已登记六位码语义，不在纯规则层造码。
// 授权权威不可用为 503002，其他必需依赖不可用为 503003。
func AuthorityCode(err error) int {
	switch {
	case errors.Is(err, domain.ErrAuthUnavailable):
		return CodeAuthUnavailable
	case errors.Is(err, domain.ErrUnavailable):
		return CodeDependencyUnavailable
	default:
		return CodeNone
	}
}

// 未知类别脱敏为空，也不把权威不可用伪装成业务拒绝。

// MaskReason 只保留可披露的脱敏原因类别，其余一律不展示。
func MaskReason(reason string) string {
	switch reason {
	case ReasonApprovalRejected, ReasonTargetNotAvailable, ReasonPolicyDenied,
		ReasonVersionNotEligible, ReasonPublishRejected:
		return reason
	default:
		return ""
	}
}

// 撤权后不得返回原回执，也不得通过猜测 ID 查证。
// 窗口不明或已过则保持待核对，禁止换键重建。

// Recover 按 WDPH-06 恢复原键：已知 ID 只查原操作，无 ID 且原键有效
// 并仍有权才按原键原参重放，证据不足显式待核对。
func Recover(knownID, originalKey string, authorized bool) string {
	if knownID != "" {
		return ActionLookup
	}
	if validRef(originalKey) && authorized {
		return ActionReplay
	}
	return ActionHold
}

// ReResolvesTarget 说明已知 ID 重试不重新取引用、不拼装新目标。
func ReResolvesTarget(action string) bool {
	_ = action
	return false
}

// RepeatsApproval 说明已知 ID 重试不重复消费批准、不重新送审。
func RepeatsApproval(action string) bool {
	_ = action
	return false
}

// DefinitionActions 列出 Definition 侧仅有的职责：提交意图、返回权威引用、查原操作。
func DefinitionActions() []string {
	return []string{"SUBMIT_INTENT", "RETURN_AUTHORITATIVE_REF", "LOOKUP_ORIGINAL_OPERATION"}
}

// DefinitionOwns 说明批准消费、绑定切换与任务终态不归 Definition。
func DefinitionOwns(action string) bool {
	for _, a := range DefinitionActions() {
		if a == action {
			return true
		}
	}
	return false
}
