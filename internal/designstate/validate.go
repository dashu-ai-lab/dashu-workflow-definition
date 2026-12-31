// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 封存以已确认修订、强 ETag、用途与独立幂等键发起，服务端独立复核。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 企业上下文类别仅按显式配置封存，缺省不启用，失败不回退旧版。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"context"
	"strconv"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// ValidationRequest 只对已保存修订按 DEBUG 或 RELEASE 诊断，不携带封存意图。
type ValidationRequest struct {
	Workflow, Revision, Mode string
}

// Validate 返回只读 ValidationResult；图问题返回 200 valid:false，不写任何版本或回执。
// 依赖故障返回正式依赖错误，而非 valid:true 或空问题列表。
// 返回只读诊断结果。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 封存以已确认修订、强 ETag、用途与独立幂等键发起，服务端独立复核。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) Validate(ctx context.Context, p Principal, req ValidationRequest) (ValidationResult, error) {
	if req.Workflow == "" || (req.Mode != modeDebug && req.Mode != modeRelease) ||
		p.Audience != audienceBFF {
		return ValidationResult{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, "VALIDATE_DRAFT",
		Fact{Workflow: req.Workflow, Purpose: req.Mode, Action: "VALIDATE"}); err != nil {
		return ValidationResult{}, err
	}
	snap, err := s.Store.Draft(ctx, p.Scope, req.Workflow)
	if err != nil {
		return ValidationResult{}, err
	}
	if req.Revision != "" && strconv.FormatInt(snap.Revision, 10) != req.Revision {
		return ValidationResult{}, domain.ErrState
	}
	ev, err := s.evaluate(ctx, p, snap, req.Mode)
	if err != nil {
		return ValidationResult{}, err
	}
	// dsl_schema_version 由 Definition 按实际保存修订读取，不由客户端或 BFF 猜测。
	ev.Result.Schema = snap.Schema
	return ev.Result, nil
}

// SealRequest 以已确认修订、强 ETag、用途与独立幂等键发起封存。
// EnterpriseCategories 只按显式配置启用，缺省不启用企业上下文类别。
type SealRequest struct {
	Workflow, Key, IfMatch, Revision, Purpose string
	EnterpriseCategories                      []string
}

// SealOutcome 返回原 201 版本摘要与操作 ID；同键重放不新增版本、不改草稿状态。
type SealOutcome struct {
	Replay  ReplayRecord
	Version VersionRecord
}

// SealVersion 独立复核全图、默认值、端口、作用域、类型、依赖与授权。
// 提交时再次由 Store 复核修订、强 ETag、草稿摘要及目录事实，全部通过才原子落盘。
// 独立复核后发起封存。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) SealVersion(ctx context.Context, p Principal, req SealRequest) (SealOutcome, error) {
	if req.Workflow == "" || req.Key == "" || req.IfMatch == "" || req.Revision == "" ||
		(req.Purpose != purposeDebug && req.Purpose != purposeRC) || p.Audience != audienceBFF {
		return SealOutcome{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, "SEAL_VERSION",
		Fact{Workflow: req.Workflow, Purpose: req.Purpose, Action: "SEAL"}); err != nil {
		return SealOutcome{}, err
	}
	if err := s.resolveEnterpriseCategories(req); err != nil {
		return SealOutcome{}, err
	}
	k, err := writeKey(p, "SEAL", req.Key, []any{req.Workflow, req.IfMatch,
		req.Revision, req.Purpose, req.EnterpriseCategories})
	if err != nil {
		return SealOutcome{}, err
	}
	return s.sealChecked(ctx, p, req, k)
}

// sealChecked 先查原键，再读取已确认修订并做独立复核；同键重放只返回原结果。
// 查原键、复核修订并做独立校验。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 企业上下文类别仅按显式配置封存，缺省不启用，失败不回退旧版。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) sealChecked(ctx context.Context, p Principal, req SealRequest,
	k WriteKey) (SealOutcome, error) {
	res, hit, err := s.Store.Replay(ctx, k)
	if err != nil {
		return SealOutcome{}, err
	}
	if hit {
		return SealOutcome{Replay: replayResponse(res)}, nil
	}
	snap, err := s.Store.Draft(ctx, p.Scope, req.Workflow)
	if err != nil {
		return SealOutcome{}, err
	}
	if err = snap.match(req.IfMatch); err != nil {
		return s.sealFailure(ctx, k, err)
	}
	n, err := strconv.ParseInt(req.Revision, 10, 64)
	if err != nil || n != snap.Revision || strconv.FormatInt(n, 10) != req.Revision {
		return s.sealFailure(ctx, k, domain.ErrState)
	}
	mode := modeDebug
	if req.Purpose == purposeRC {
		mode = modeRelease
	}
	ev, err := s.evaluate(ctx, p, snap, mode)
	if err != nil {
		return s.sealFailure(ctx, k, err)
	}
	if !ev.Result.Valid {
		return s.sealFailure(ctx, k, domain.ErrState)
	}
	return s.sealCommit(ctx, p, req, k, snap, ev)
}

// sealCommit 组装不可变版本、回执与原 201 响应，并交给 Store 原子提交。
// 失败不生成版本、不回退旧版，也不改变草稿状态。
// 组装封存事实并原子提交。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 企业上下文类别仅按显式配置封存，缺省不启用，失败不回退旧版。
// 校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) sealCommit(ctx context.Context, p Principal, req SealRequest, k WriteKey,
	snap Snapshot, ev Evaluation) (SealOutcome, error) {
	compat, err := s.compatibility(ctx, p, snap, ev)
	if err != nil {
		return s.sealFailure(ctx, k, err)
	}
	record, err := s.sealRecord(p, snap, ev, req.Purpose, compat)
	if err != nil {
		return s.sealFailure(ctx, k, err)
	}
	res, hit, err := s.Store.Replay(ctx, k)
	if err != nil {
		return SealOutcome{}, err
	}
	if hit {
		return SealOutcome{Replay: replayResponse(res)}, nil
	}
	if err = s.Store.CommitSeal(ctx, k, snap, record); err != nil {
		return s.sealFailure(ctx, k, err)
	}
	return SealOutcome{Replay: record.Replay, Version: record.Version}, nil
}

// sealFailure 在返回复核或条件错误前优先保留已完成的同键原结果。
// 返回错误前保留同键原结果。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 企业上下文类别仅按显式配置封存，缺省不启用，失败不回退旧版。
// 校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 封存以已确认修订、强 ETag、用途与独立幂等键发起，服务端独立复核。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) sealFailure(ctx context.Context, k WriteKey, failure error) (SealOutcome, error) {
	res, hit, err := s.Store.Replay(ctx, k)
	if hit || err != nil {
		return SealOutcome{Replay: res}, err
	}
	return SealOutcome{}, failure
}

// compatibility 按封存 schema 记录本次权威能力契约；不能由目录已发布推断。
// 记录本次权威能力契约。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 封存以已确认修订、强 ETag、用途与独立幂等键发起，服务端独立复核。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) compatibility(ctx context.Context, p Principal, snap Snapshot,
	ev Evaluation) (domain.Compatibility, error) {
	c := domain.Compatibility{Schema: snap.Schema}
	if snap.Schema == schemaLegacy {
		if s.Registry == nil {
			return c, domain.ErrUnavailable
		}
		registry, err := s.Registry.Snapshot(ctx, p, snap.Workflow)
		if err != nil || registry.Revision == "" {
			return c, domain.ErrUnavailable
		}
		c.Registry, c.Major = registry.Revision, registry.Revision
		return c, nil
	}
	if len(ev.Facts) == 0 {
		return c, domain.ErrUnavailable
	}
	c.Registry, c.Major = "component-locks-1.1", ev.Facts[0].Major
	return c, nil
}

// sealRecord 把规范 DSL、锁、归因、双摘要与回执绑定到同一个封存事实。
// layout 只随版本保存，从不进入 definition_digest 或 manifest_digest。
// 绑定规范 DSL、锁、归因、双摘要与回执。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 封存以已确认修订、强 ETag、用途与独立幂等键发起，服务端独立复核。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) sealRecord(p Principal, snap Snapshot, ev Evaluation, purpose string,
	compat domain.Compatibility) (SealRecord, error) {
	id, err := s.newID()
	if err != nil {
		return SealRecord{}, err
	}
	v := VersionRecord{Workflow: snap.Workflow, ID: id, Purpose: purpose,
		Environment: p.Scope.Environment, Number: snap.Next, SourceRevision: snap.Revision,
		DefinitionDigest: ev.DefinitionDigest, ManifestDigest: ev.ManifestDigest,
		DSL: snap.DSL, Layout: snap.Layout, Schema: snap.Schema, Locks: ev.Manifest.Locks,
		Attribution: ev.Manifest.Attribution, Manifest: ev.Manifest.Manifest,
		Legacy: ev.Result.Manifest, Compatibility: compat, Triggers: ev.Plan.Triggers,
		InputSchema: inputSchema(ev.Plan), Created: s.now()}
	body, err := canonical(map[string]any{"version": map[string]any{"workflow_id": v.Workflow,
		"version_id": v.ID, "purpose": v.Purpose, "definition_digest": v.DefinitionDigest,
		"manifest_digest": v.ManifestDigest}, "operation_id": id})
	if err != nil {
		return SealRecord{}, err
	}
	res := ReplayRecord{Status: statusCreate, Body: body, OperationID: id,
		Location: "/internal/v1/workflow-definitions/" + snap.Workflow + "/versions/" + id}
	return SealRecord{Version: v, Replay: res,
		Receipt: ReceiptRecord{ID: id, Workflow: snap.Workflow, Version: id,
			Kind: "SEAL", State: "CONFIRMED"}}, nil
}

// inputSchema 只从归一化计划派生可调范围的输入类型，不回显 DSL 正文。
// 派生范围输入类型而不回显正文。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 提交时再次核对修订、强标签、草稿摘要及目录事实，全部通过才原子写。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func inputSchema(plan Plan) map[string]string {
	out := map[string]string{}
	for key := range plan.Inputs {
		out[key] = "VALUE"
	}
	return out
}

// resolveEnterpriseCategories 拒绝未显式配置或缺省的类别；本期不启用企业侧能力。
// 只接受显式配置的企业上下文类别。
// 设计意图：校验是非持久诊断：不运行节点、不生成版本或回执、不作封存凭据。
// 图错误返回 domain.ErrState，旧标签返回 domain.ErrCondition 且保留改动。
// 同键重放只返回原 201 版本摘要及操作 ID，不新增版本、不改变草稿状态。
// 企业上下文类别仅按显式配置封存，缺省不启用，失败不回退旧版。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) resolveEnterpriseCategories(req SealRequest) error {
	for _, category := range req.EnterpriseCategories {
		if category == "" || !s.ExplicitEnterpriseCategories[category] {
			return domain.ErrDenied
		}
	}
	return nil
}
