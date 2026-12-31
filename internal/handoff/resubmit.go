package handoff

// 本文件实现 WDPH-04 的严格重交条件与接管查证边界。
// 只有权威确认 ABSENT 且从未取得下游 ID 才可能重交。
// 原键有效、账本窗口完整、无受理及无批准或在途消费缺一不可。
// 复验当前写入授权、原批准与绑定代次后才允许同键同参重交。
// 首次写入调用前先持久标记可能已写入，接管先查证。
// 委托失效或续取失败不构成永久拒绝，不以失效委托写入。
// 异步发布委托恢复未联签，恢复分支本期不启用。

import (
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// MayResubmit 按 WDPH-04 收窄同键同参重交条件，缺任一事实都失败关闭。
// 只有权威确认 ABSENT、从未取得下游 ID、原键有效、账本窗口完整，
// 并证实无受理及无批准／在途消费、复验当前写入授权、原批准与绑定代次后才允许。
func MayResubmit(f Fact, l Ledger, knownID string) bool {
	return f.Decision == FactAbsent && f.Err == nil && knownID == "" && !l.EverHadID &&
		l.KeyValid && l.WindowComplete && l.NoAcceptance && l.NoApprovalConsumption &&
		l.NoInflightConsumption && l.WriteAuthorized && l.ApprovalBound && l.GenerationMatch
}

// MarkPossiblyWritten 在首次写入调用前持久标记可能已写入。
// 接管不能从 HTTP 超时或响应丢失推断「尚未尝试」。
func MarkPossiblyWritten(l Ledger) Ledger {
	l.MaybeWritten = true
	return l
}

// Takeover 接管一律先按原键与固定材料私有查证，不得改投或换键。
// 已尝试或无法证明未尝试时，查证委托也不具备写入资格。
func Takeover(l Ledger) Step {
	_ = l
	return Step{State: StateReconciling, LookupOnly: true, Action: ActionLookup}
}

// SameKeySameMaterial 校验重交仍是同键同参；重解析引用或换键属重放冲突。
func SameKeySameMaterial(candidate, original application.Claim) error {
	if candidate.Intent.Key != original.Intent.Key || candidate.Intent != original.Intent ||
		candidate.Receipt.ID != original.Receipt.ID {
		return domain.ErrReplay
	}
	return nil
}

// DelegationOutcome 委托过期、撤权或续取失败只保持待核对，不是永久拒绝证据。
// 查证委托不能用于写入，失效委托下的任何提交都不发生。
func DelegationOutcome(d Delegation) Step {
	step := Step{State: StateReconciling, LookupOnly: true, Action: ActionHold}
	if !d.Valid || d.RefreshErr != nil {
		step.Action = ActionLookup
	}
	return step
}

// AsyncRecovery 返回异步发布委托恢复分支状态；未联签前恒不启用。
func AsyncRecovery() bool { return AsyncDelegationRecoveryEnabled }

// WriteWithInvalidDelegation 说明失效委托绝不能成为写入依据。
func WriteWithInvalidDelegation(d Delegation) bool { return d.Valid && d.RefreshErr == nil }
