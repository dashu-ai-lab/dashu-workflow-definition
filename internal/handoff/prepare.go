package handoff

// 本文件实现 WDPH-01 的准备、送审与目标引用来源规则。
// 选定确切候选版本后按权限只读回一次版本详情，三处共用。
// 新提交的 release_target_ref 只取审批原输入读回的原值。
// 不用审批 ID、绑定 ID、预览结果或当前目标拼接引用。
// 无有效引用不发起发布、不拼装、不走通用写入口，也不重新取引用。
// 批准必须绑定确切版本与计划，不能移用到其他版本或计划。
// 材料、目标、代次或权限变化都使旧批准绑定失效。
// 变化场景返回 Recheck 计划与条件冲突，由上层按策略重新办理审批。
// 草稿编辑只推进草稿修订，不改写待审的确切版本。
// 在线判权失败关闭，不把引用视为发布授权。
// 权威不可用沿用具名哨兵，不取旧档或汇总值兜底。

import (
	"context"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 引用长度上限与字符集来自 API §2.10；不透明引用不能当作地址或凭据。
const maxRefLength = 1 << 7

// Prepare 按 WDPH-01 完成准备、送审与目标引用来源核对。
// 确切版本详情只读回一次；release_target_ref 仅取审批原输入读回。
// 无有效引用返回 ErrInput 且计划为空，不发起发布、不拼装、不走通用写入口。
// 材料、目标、代次或权限变化时返回 ErrCondition 与 Recheck 计划，
// 表示重新核对并按策略办理审批，旧批准绑定不再沿用。
func Prepare(ctx context.Context, scope domain.Scope, workflow, version, approval string,
	a Authorities) (Plan, error) {
	if a.Inputs == nil || a.Versions == nil || a.Approval == nil || a.Policy == nil {
		return Plan{}, domain.ErrUnavailable
	}
	// 预览、登记与送审共用这一次读回，失败关闭不取旧档或汇总值兜底。
	detail, err := a.Versions.Read(ctx, scope, workflow, version)
	if err != nil {
		return Plan{}, err
	}
	// 非候选版本、坐标漂移或双摘要缺失都不是可发布定义。
	if detail.Purpose != PurposeCandidate || detail.Workflow != workflow || detail.Version != version ||
		detail.Definition == "" || detail.Manifest == "" {
		return Plan{}, domain.ErrState
	}
	// 新提交只取原输入读回的原引用，空值或不合法字符一律不提交。
	target, err := a.Inputs.OriginalTarget(ctx, scope, approval)
	if err != nil {
		return Plan{}, err
	}
	if !validRef(target) {
		return Plan{}, domain.ErrInput
	}
	bound, err := a.Approval.Bound(ctx, scope, approval)
	if err != nil {
		return Plan{}, err
	}
	perm, err := a.Policy.Current(ctx, scope, workflow)
	if err != nil {
		return Plan{}, err
	}
	if !perm.Allowed {
		return Plan{}, domain.ErrDenied
	}
	// 计划只由权威读回的事实组成，不掺入客户端自报字段。
	plan := Plan{Approval: approval, Material: detail, Target: target,
		Permission: perm.Generation}
	// 批准必须绑定同一确切版本、同一计划、同一原引用与当前权限代次。
	// 任何差异都不沿用旧批准绑定，也不重新取引用充当新提交。
	if !sameMaterial(bound.Material, detail) || bound.Target != target ||
		bound.Permission != perm.Generation || !bound.Eligible {
		plan.Recheck = true
		return plan, domain.ErrCondition
	}
	// 只走发布域唯一写入口，通用写入口永不由准备结论产生。
	plan.Eligible, plan.Entry = true, EntryPublication
	return plan, nil
}

// 字符集与长度来自目标契约，越界字符直接判非法。
// 引用不透明，规则不解析其内部结构或推导目标地址。

// validRef 只接受原值透传的不透明引用，不拼接、不重新取引用充当新提交。
func validRef(value string) bool {
	if value == "" || len(value) > maxRefLength {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '.' || r == ':' || r == '-':
		default:
			return false
		}
	}
	return true
}

// sameMaterial 逐字段核对双摘要与代次，任何变化都使旧批准绑定失效。
func sameMaterial(a, b Material) bool {
	return a.Workflow == b.Workflow && a.Version == b.Version &&
		a.Definition == b.Definition && a.Manifest == b.Manifest &&
		a.Generation == b.Generation && a.Purpose == b.Purpose
}

// OnDraftEdit 说明草稿编辑只推进草稿修订，不改写待审的确切版本。
// 返回原计划本身，禁止调用方借编辑后的草稿更新批准绑定或原引用。
func OnDraftEdit(p Plan, draftRevision int64) Plan {
	_ = draftRevision
	return p
}

// 提交资格只覆盖确切工作流绑定的 PUBLISH，不借用控制面身份。

// MaySubmit 只有经批准且走唯一发布写入口的计划才可进入本域提交。
func MaySubmit(p Plan) bool {
	return p.Eligible && !p.Recheck && p.Entry == EntryPublication && validRef(p.Target)
}
