// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 新建版本分支固定编辑快照，有未保存改动才按强 If-Match 保存。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"context"
	"encoding/json"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// VersionSelection 表达「先选版本，再决定是否封存」；Diagnostic 服务端显式忽略。
// 已知 version_id 时不先列版本、不写草稿，也不生成新版本。
type VersionSelection struct {
	Workflow   string
	Version    string
	Purpose    string
	Diagnostic *ValidationResult
}

// EditSession 固定一次编辑快照及其本地改动；冲突时改动保留供合并比对。
type EditSession struct {
	Base   Snapshot
	DSL    json.RawMessage
	Layout json.RawMessage
}

// SaveRequest 用草稿强标签与原键提交全量替换；不接受版本列表标签。
type SaveRequest struct {
	Workflow, Key, IfMatch string
	Session                EditSession
}

// SaveOutcome 返回原键回执、新修订与强标签；冲突时 LocalChanges 不为空。
type SaveOutcome struct {
	Replay       ReplayRecord
	Revision     int64
	ETag         string
	Digest       string
	LocalChanges []byte
}

// SelectVersion 按确切版本详情核对用途、环境、源修订及双摘要。
// 诊断结果、版本列表与草稿写入都不参与本路径；跨域读权另走专用入口。
// 按确切版本详情完成版本选择优先路径。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 新建版本分支固定编辑快照，有未保存改动才按强 If-Match 保存。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) SelectVersion(ctx context.Context, p Principal, sel VersionSelection) (VersionRecord, error) {
	if sel.Workflow == "" || sel.Version == "" || p.Audience != audienceBFF ||
		p.DispatchGrant != "" || p.VersionView != "" {
		return VersionRecord{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, "VERSION_READ_EXACT",
		Fact{Workflow: sel.Workflow, Version: sel.Version, Purpose: sel.Purpose}); err != nil {
		return VersionRecord{}, err
	}
	v, err := s.Store.Version(ctx, p.Scope, sel.Workflow, sel.Version)
	if err != nil {
		return VersionRecord{}, err
	}
	if err = s.checkVersionFacts(v, sel, p); err != nil {
		return VersionRecord{}, err
	}
	return v, nil
}

// checkVersionFacts 按实际保存修订读取 schema，双摘要与内容不一致返回状态冲突。
// 布局从不进入执行摘要；1.0 历史形状沿用原算法，不补锁、不改写快照。
// 核对用途、环境、源修订及双摘要。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) checkVersionFacts(v VersionRecord, sel VersionSelection, p Principal) error {
	if v.Workflow != sel.Workflow || v.ID != sel.Version || v.Environment != p.Scope.Environment ||
		v.SourceRevision < 1 || v.DefinitionDigest == "" || v.ManifestDigest == "" {
		return domain.ErrState
	}
	if sel.Purpose != "" && v.Purpose != sel.Purpose {
		return domain.ErrState
	}
	definition, err := s.definitionDigest(v.DSL)
	if err != nil || definition != v.DefinitionDigest {
		return domain.ErrState
	}
	manifest, err := s.versionManifestDigest(v)
	if err != nil || manifest != v.ManifestDigest {
		return domain.ErrState
	}
	return nil
}

// versionManifestDigest 按封存时的 schema 复算 manifest_digest，不引入新默认值。
// 按封存 schema 复算 manifest_digest。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) versionManifestDigest(v VersionRecord) (string, error) {
	if v.Schema == schemaModern {
		return s.manifestDigest(SealedManifest{Schema: schemaModern, Locks: v.Locks,
			Manifest: v.Manifest, Attribution: v.Attribution})
	}
	return digest(v.Legacy)
}

// PrepareRelease 不使用一次 200 valid:true 的诊断作为封存或发布凭据。
// 发布准备另按确切版本详情与现时在线授权核对；缺版本或权威未知均失败关闭。
// 发布准备另按确切版本与现时授权核对。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) PrepareRelease(ctx context.Context, p Principal, sel VersionSelection) (VersionRecord, error) {
	if err := s.authorize(ctx, p, actionReleasePrepare,
		Fact{Workflow: sel.Workflow, Version: sel.Version, Purpose: purposeRC}); err != nil {
		return VersionRecord{}, err
	}
	if sel.Version == "" {
		return VersionRecord{}, domain.ErrInput
	}
	return s.SelectVersion(ctx, p, sel)
}

// SaveDraft 只在有未保存改动时按强 If-Match 保存；未完成图可保存但不做图校验。
// 并发修改返回 ErrCondition 并保留本地改动，不覆盖新修订。
// 固定编辑快照后按强 If-Match 保存。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 新建版本分支固定编辑快照，有未保存改动才按强 If-Match 保存。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) SaveDraft(ctx context.Context, p Principal, req SaveRequest) (SaveOutcome, error) {
	if req.Workflow == "" || req.Key == "" || req.IfMatch == "" || p.Audience != audienceBFF {
		return SaveOutcome{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, "SAVE_DRAFT", Fact{Workflow: req.Workflow, Action: "SAVE"}); err != nil {
		return SaveOutcome{}, err
	}
	k, err := writeKey(p, "SAVE", req.Key, []any{req.Workflow, req.IfMatch,
		req.Session.DSL, req.Session.Layout})
	if err != nil {
		return SaveOutcome{}, err
	}
	res, hit, err := s.Store.Replay(ctx, k)
	if hit || err != nil {
		return SaveOutcome{Replay: res}, err
	}
	cur, err := s.Store.Draft(ctx, p.Scope, req.Workflow)
	if err != nil {
		return SaveOutcome{}, err
	}
	out, err := s.saveChanges(ctx, p, req, k, cur)
	if err != nil {
		out.LocalChanges = append([]byte{}, req.Session.DSL...)
	}
	return out, err
}

// saveChanges 复核固定快照、强标签与请求标签，再在同一原子提交内写草稿与回执。
// 复核条件后原子写草稿与回执。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 新建版本分支固定编辑快照，有未保存改动才按强 If-Match 保存。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) saveChanges(ctx context.Context, p Principal, req SaveRequest,
	k WriteKey, cur Snapshot) (SaveOutcome, error) {
	if err := cur.match(req.IfMatch); err != nil {
		return SaveOutcome{}, err
	}
	base := req.Session.Base
	if base.Revision != cur.Revision || base.Digest != cur.Digest || base.ETag != req.IfMatch {
		return SaveOutcome{}, domain.ErrState
	}
	same, err := sameContent(cur, req.Session)
	if err != nil {
		return SaveOutcome{}, err
	}
	if same {
		return SaveOutcome{Revision: cur.Revision, ETag: cur.ETag, Digest: cur.Digest,
			Replay: ReplayRecord{Status: statusOK}}, nil
	}
	dsl, visual, err := canonicalContent(req.Session)
	if err != nil {
		return SaveOutcome{}, err
	}
	next := cur
	next.Revision, next.DSL, next.Layout = cur.Revision+1, dsl, visual
	next.Digest, err = digest([]any{dsl, visual})
	if err != nil {
		return SaveOutcome{}, err
	}
	next.ETag = next.tag()
	res, receipt, err := s.saveReplay(next)
	if err != nil {
		return SaveOutcome{}, err
	}
	if err = s.Store.CommitSave(ctx, k, cur, next, SaveRecord{Receipt: receipt, Replay: res}); err != nil {
		return SaveOutcome{}, err
	}
	return SaveOutcome{Replay: res, Revision: next.Revision, ETag: next.ETag, Digest: next.Digest}, nil
}

// sameContent 只比较规范化 DSL 与布局；格式差异不推进修订。
// 比较规范化 DSL 与布局以判定是否有改动。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 新建版本分支固定编辑快照，有未保存改动才按强 If-Match 保存。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sameContent(cur Snapshot, session EditSession) (bool, error) {
	dsl, visual, err := canonicalContent(session)
	if err != nil {
		return false, err
	}
	oldDSL, err := canonical(cur.DSL)
	if err != nil {
		return false, err
	}
	oldLayout, err := canonical(cur.Layout)
	if err != nil {
		return false, err
	}
	return string(dsl) == string(oldDSL) && string(visual) == string(oldLayout), nil
}

// canonicalContent 规范化本地改动；布局单独保存但不进入执行摘要。
// 规范化本地改动内容。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 并发修改返回 domain.ErrCondition 并保留本地改动，不覆盖新修订。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func canonicalContent(session EditSession) (json.RawMessage, json.RawMessage, error) {
	dsl, err := canonical(session.DSL)
	if err != nil {
		return nil, nil, err
	}
	visual, err := canonical(session.Layout)
	if err != nil {
		return nil, nil, err
	}
	return dsl, visual, nil
}

// saveReplay 在事务内编码原逻辑响应；重放只返回原回执，不重新分配修订。
// 在事务内编码原保存响应与回执。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) saveReplay(next Snapshot) (ReplayRecord, ReceiptRecord, error) {
	id, err := s.newID()
	if err != nil {
		return ReplayRecord{}, ReceiptRecord{}, err
	}
	body, err := canonical(map[string]any{"revision": next.Revision,
		"draft_digest": next.Digest, "operation_id": id})
	if err != nil {
		return ReplayRecord{}, ReceiptRecord{}, err
	}
	return ReplayRecord{Status: statusOK, Body: body, OperationID: id},
		ReceiptRecord{ID: id, Workflow: next.Workflow, Kind: "SAVE", State: "CONFIRMED"}, nil
}

// RecoverSave 先验当前权限，再按有效原键与同参查证；不换键重做、不重复推进修订。
// 丢回执时按原键同参查证。
// 设计意图：已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 布局变化推进修订但不进入执行摘要；双摘要按实际保存修订复算核对。
// 发布准备另按确切版本详情与现时在线授权核对，不复用诊断结果。
// 已知确切 version_id 时不先列版本、不保存也不封存，诊断不是封存凭据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) RecoverSave(ctx context.Context, p Principal, req SaveRequest) (SaveOutcome, error) {
	if req.Key == "" || req.Workflow == "" {
		return SaveOutcome{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, "SAVE_DRAFT", Fact{Workflow: req.Workflow, Action: "SAVE"}); err != nil {
		return SaveOutcome{}, err
	}
	k, err := writeKey(p, "SAVE", req.Key, []any{req.Workflow, req.IfMatch,
		req.Session.DSL, req.Session.Layout})
	if err != nil {
		return SaveOutcome{}, err
	}
	res, hit, err := s.Store.Replay(ctx, k)
	if err != nil {
		return SaveOutcome{}, err
	}
	if !hit {
		return SaveOutcome{}, domain.ErrUnavailable
	}
	return SaveOutcome{Replay: replayResponse(res)}, nil
}
