package handoff

// 本文件实现 WDPH-03 的交接状态机与三类确认分离。
// PENDING 查原操作，RECONCILING 按原键和固定材料私有查证。
// REJECTED 只凭永久拒绝证据收口，CONFIRMED 才给 downstream_ref。
// 交接确认不等于发布生效，生效须另查发布域原操作。
// 下游 UNKNOWN、查证失败、ID 不符或 PENDING 都不重交。
// PENDING 只记原 ID，公开回执保持 RECONCILING 且不填引用。
// 普通错误不能解释为未登记，超时或响应丢失也不推断拒绝。
// 自相矛盾的判定（带引用的 ABSENT／REJECTED）保留未知。
// 持久受理纳入权威读回后才能给可公开读取的引用。
// 发布域持久受理与首次生效 OPEN 之间不提前结算。
// 仅确切版本已切换且必需入口确认新代次才显示生效。
// 不以旧档回执、汇总布尔值或局部入口成功掩盖在途事实。
// 状态迁移只产出下一步动作，不在此处发起外部调用。
// 权威引用不可解析时不进入 CONFIRMED，也不披露下游 ID。
// 下游 PENDING 只记原 ID，不把在途受理当作交接确认。
// 四类状态构成闭合机，未知输入按状态冲突拒绝。
// 确认交接后按可公开读取的权威操作继续核对在途事实。

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Observe 与 application.PublicationWorker.Process 同口径：首次 Submit、后续 Lookup。
// 权威不可用、UNKNOWN 或自相矛盾的判定归一化为待核对事实，绝不推断受理。
func Observe(ctx context.Context, c application.Claim, auth PublicationAuthority, first bool) Fact {
	if auth == nil || DownstreamKey(c) == "" {
		return Fact{Decision: FactUnknown, Err: domain.ErrUnavailable}
	}
	// 首次交接才允许 Submit；接管一律先按原键查证。
	var h application.Handoff
	var err error
	if first {
		h, err = auth.Submit(ctx, c)
	} else {
		h, err = auth.Lookup(ctx, c)
	}
	return FactFrom(h, err)
}

// FactFrom 把私有查证结论归一化；普通错误不能解释为 ABSENT 或永久拒绝。
// 同时带操作引用的 ABSENT、带引用的 REJECTED 都属自相矛盾，保留未知。
func FactFrom(h application.Handoff, err error) Fact {
	if err != nil {
		return Fact{Decision: FactUnknown, Err: err}
	}
	// 默认未知：权威未明确确认前不推进任何终态。
	f := Fact{Decision: FactUnknown, Ref: h.Ref}
	switch h.State {
	case FactConfirmed:
		if validRef(h.Ref) {
			f.Decision = FactConfirmed
		}
	case FactRejected:
		if h.Ref == "" {
			f.Decision, f.Permanent = FactRejected, true
		}
	case FactAbsent:
		if h.Ref == "" {
			f.Decision = FactAbsent
		}
	case FactPending:
		f.Decision = FactPending
	}
	return f
}

// Next 按 WDPH-03 推进交接状态机；UNKNOWN、查证失败或 ID 不符均不重交。
// 仅 CONFIRMED 给出可公开读取的 downstream_ref，其余状态一律置空。
// REJECTED 仅凭永久拒绝证据收口，终态不再重开或重复结算。
func Next(state string, f Fact, knownID string, l Ledger) (Step, error) {
	if !ValidState(state) {
		return Step{}, domain.ErrState
	}
	// 终态不重开、不重复结算，也不再重交。
	if state == StateConfirmed || state == StateRejected {
		return Step{State: state, Action: ActionNoAction}, nil
	}
	// 查证失败保留本地在途，按原意图继续核对。
	if f.Err != nil {
		return hold(f, l), nil
	}
	switch f.Decision {
	case FactConfirmed:
		return confirmed(f, knownID), nil
	case FactRejected:
		if f.Permanent {
			return Step{State: StateRejected, Action: ActionNoAction}, nil
		}
	case FactPending:
		return Step{State: StateReconciling, OriginalID: f.Ref, LookupOnly: true,
			Action: ActionHold}, nil
	// ABSENT 也只有严格重交条件全齐才可同键同参重交。
	case FactAbsent:
		if MayResubmit(f, l, knownID) {
			return Step{State: StateReconciling, Resubmit: true, LookupOnly: true,
				Action: ActionSubmit}, nil
		}
	}
	return hold(f, l), nil
}

// ID 不符说明查到了别的操作，保留在途且不覆盖原 ID。
// 确认交接后仍需另查发布域生效，不在此处结算。

// confirmed 只在权威引用有效且与已记原 ID 吻合时确认交接。
func confirmed(f Fact, knownID string) Step {
	if f.Ref == "" || (knownID != "" && knownID != f.Ref) {
		return Step{State: StateReconciling, OriginalID: knownID, LookupOnly: true,
			Action: ActionHold}
	}
	ref := f.Ref
	return Step{State: StateConfirmed, Downstream: &ref, OriginalID: ref,
		LookupOnly: true, Action: ActionLookup}
}

// 已标记可能已写入时，接管先查证再决定，不直接投递。
// 未知、在途、ID 不符或证据不足统一走这条保守分支。

// hold 保留本地在途，按原键与固定材料继续查证，不重交、不换键。
func hold(f Fact, l Ledger) Step {
	step := Step{State: StateReconciling, OriginalID: f.Ref, LookupOnly: true,
		Action: ActionHold}
	if l.MaybeWritten {
		step.Action = ActionLookup
	}
	return step
}

// 版本或代次不符说明读回的是旧档或其他操作，不得结算。

// Effective 只在确切版本已切换且必需入口确认新代次后显示生效。
// 持久受理与首次生效 OPEN 之间的窗口、汇总值或旧档回执均不提前结算。
func Effective(e Effect, m Material) bool {
	return e.Err == nil && e.FirstOpen && e.EntriesConfirmed &&
		e.Version == m.Version && e.Generation == m.Generation
}

// 必需入口只确认部分代次、或生效 OPEN 尚未读回时都不结算。
// 正式发起另验运行权，本规则不授予运行资格。

// Settle 说明交接确认不等于发布生效；缺权威事实则保留在途。
func Settle(state string, e Effect, m Material) bool {
	return state == StateConfirmed && Effective(e, m)
}
