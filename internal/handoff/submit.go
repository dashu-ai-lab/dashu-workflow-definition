package handoff

// 本文件实现 WDPH-02 的本域提交、串行门禁与同事务登记。
// 只有有权发布员可提交，且先与迁入、归档门禁串行检查。
// 门禁先取得时返回状态冲突，不登记在途意图，旧写入口不得绕过。
// 同一事务登记发布意图、在途与原意图后才返回本域 202。
// 下游键固定为本域 operation_id，不转用员工提交键或 BFF 幂等键。
// 凭发布宿主专用受众、mTLS 与原员工委托解析引用由事务外适配层承担。
// 双摘要逐字段核对并在登记时固化原材料，后续不再解析。
// 202 只表示意图受理，不宣称发布域已受理，也不显示生效。
// 外部调用一律在事务外；登记事实不含员工令牌或短期委托。
// 回执与登记事实不一致时按重放冲突失败关闭。
// 受理在先时迁入／归档按在途事实拒绝，不穿过交接空窗。
// 受理回执不绑定下游引用，交接状态另查原操作。

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Submit 按 WDPH-02 由有权发布员提交并与迁入、归档门禁串行检查。
// 同一事务经 IntentLedger 登记发布意图、在途与原意图后才返回 202 语义。
// 本函数不发起任何外部调用：交接交给事务外的状态机，员工令牌从不落库。
func Submit(ctx context.Context, s Submission, gate LifecycleGate, ledger IntentLedger) (Accepted, error) {
	if !MaySubmit(s.Plan) {
		return Accepted{}, domain.ErrState
	}
	if gate == nil || ledger == nil || s.Caller == "" || s.Reason == "" ||
		!validRef(s.OperationID) || s.IdempotencyKey == "" || s.Scope.Tenant == "" ||
		s.Scope.Environment == "" {
		return Accepted{}, domain.ErrInput
	}
	// 双摘要缺一即材料不完整，不得固化半条意图。
	if s.Plan.Material.Definition == "" || s.Plan.Material.Manifest == "" {
		return Accepted{}, domain.ErrCondition
	}
	// 门禁先取得则新提交返回状态冲突，且不登记在途意图。
	life, err := gate.Check(ctx, s.Scope, s.Plan.Material.Workflow)
	if err != nil {
		return Accepted{}, err
	}
	if life.Err != nil {
		return Accepted{}, life.Err
	}
	if life.Blocked {
		return Accepted{}, domain.ErrState
	}
	// 登记的三项事实共享同一个本域操作 ID。
	version := s.Plan.Material.Version
	receipt := domain.Receipt{ID: s.OperationID, Workflow: s.Plan.Material.Workflow,
		Version: &version, Kind: KindPublish, State: StatePending}
	// 下游键固定为本域 operation_id，绝不换成员工提交键或 BFF 幂等键。
	intent := application.Intent{Reason: s.Reason, Target: s.Plan.Target,
		Definition: s.Plan.Material.Definition, Manifest: s.Plan.Material.Manifest,
		Key: s.OperationID}
	// 双摘要必须与确切版本详情一致，材料在此刻固化，后续不再解析。
	if intent.Definition != s.Plan.Material.Definition || intent.Manifest != s.Plan.Material.Manifest ||
		intent.Key != s.OperationID || intent.Target != s.Plan.Target {
		return Accepted{}, domain.ErrCondition
	}
	reg := Registration{Receipt: receipt, Intent: intent, InFlight: true, Original: true}
	claim, err := ledger.Register(ctx, reg)
	if err != nil {
		return Accepted{}, err
	}
	// 事务回执也必须绑定原键与原材料，半条意图或改键一律视为重放冲突。
	if claim.Intent.Key != s.OperationID || claim.Receipt.ID != s.OperationID ||
		claim.Intent.Target != s.Plan.Target || claim.Intent.Definition != intent.Definition ||
		claim.Intent.Manifest != intent.Manifest {
		return Accepted{}, domain.ErrReplay
	}
	return Accepted{OperationID: s.OperationID, Status: StatusAccepted,
		Meaning: MeaningAccepted, State: StatePending}, nil
}

// DownstreamAccepted 说明 202 只显示意图受理，不宣称发布域已受理。
func (a Accepted) DownstreamAccepted() bool { return false }

// Effective 说明 202 不显示生效，交接状态须另查原操作。
func (a Accepted) Effective() bool { return false }

// DownstreamKey 返回固定下游键，供后续状态机按原键查证或重交。
func DownstreamKey(c application.Claim) string { return c.Intent.Key }
