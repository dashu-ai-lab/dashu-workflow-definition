// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// EXECUTION_READ/VERSION 的现时执行读权与对账治理视图相互隔离。
// 对账视图不返回完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
// 旧纪元缓存、证据到期与凭据混传被拒且重新在线验权，缓存不能代替验权。
// 证据截止不得刷新或延长，过期按原意图重查，不回退其他视图。
// 历史 1.0 读回不补锁、不重算；1.1 由 Engine 独立复核双摘要。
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

// ReconciliationRequest 只承载任务中心对账六坐标与专用视图头。
type ReconciliationRequest struct {
	Coordination
	View string
}

// ReconciliationEnvelope 是对账治理视图的唯一正文：双摘要、稳定路径与失败传播策略。
// 类型层面不含完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
type ReconciliationEnvelope struct {
	TaskID           string             `json:"task_id"`
	AttemptID        string             `json:"attempt_id"`
	RunID            string             `json:"run_id"`
	ExecutionEpoch   string             `json:"execution_epoch"`
	Workflow         string             `json:"workflow_id"`
	Version          string             `json:"version_id"`
	Purpose          string             `json:"purpose"`
	DefinitionDigest string             `json:"definition_digest"`
	ManifestDigest   string             `json:"manifest_digest"`
	PolicySchema     string             `json:"policy_schema_version"`
	Policies         []PolicyProjection `json:"policies"`
	CheckedAt        time.Time          `json:"checked_at"`
	ExpiresAt        time.Time          `json:"expires_at"`
}

// ExecutionRequest 是现时执行读权的六坐标请求；不接受视图头、旧 grant 或员工委托。
type ExecutionRequest struct {
	Coordination
}

// ExecutionVersion 只给不含布局的不可变版本与双摘要， Layout 从不进入执行读回。
type ExecutionVersion struct {
	Workflow, ID, Purpose            string
	DSLSchemaVersion                 string
	DSL                              json.RawMessage
	DependencyManifest               []ManifestItem
	ComponentLocks                   []ComponentLock
	DefinitionDigest, ManifestDigest string
	Epoch                            string
}

// ReconciliationView 经独立在线核验原绑定及任务中心对账资格后返回专用视图。
// 旧纪元缓存、证据到期、凭据混传或坐标不符一律拒绝，并重新在线验权。
// 在线核验后返回对账治理专用视图。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// EXECUTION_READ/VERSION 的现时执行读权与对账治理视图相互隔离。
// 对账视图不返回完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
// 旧纪元缓存、证据到期与凭据混传被拒且重新在线验权，缓存不能代替验权。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) ReconciliationView(ctx context.Context, p Principal,
	req ReconciliationRequest) (ReconciliationEnvelope, error) {
	if !reconciliationIdentity(p, req) {
		return ReconciliationEnvelope{}, domain.ErrInput
	}
	fact := Fact{Workflow: req.Workflow, Version: req.Version,
		Action: actionReconcileRead, Epoch: req.Epoch}
	if err := s.authorize(ctx, p, actionReconcileRead, fact); err != nil {
		return ReconciliationEnvelope{}, err
	}
	evidence, err := s.onlineEvidence(ctx, p, req)
	if err != nil {
		return ReconciliationEnvelope{}, err
	}
	v, err := s.Store.Version(ctx, p.Scope, req.Workflow, req.Version)
	if err != nil {
		return ReconciliationEnvelope{}, err
	}
	if err = s.matchEvidence(ctx, p, v, evidence); err != nil {
		return ReconciliationEnvelope{}, err
	}
	return ReconciliationEnvelope{TaskID: req.TaskID, AttemptID: req.AttemptID,
		RunID: req.RunID, ExecutionEpoch: req.Epoch, Workflow: v.Workflow,
		Version: v.ID, Purpose: v.Purpose, DefinitionDigest: v.DefinitionDigest,
		ManifestDigest: v.ManifestDigest, PolicySchema: evidence.PolicyRevision,
		Policies: evidence.Policies, CheckedAt: evidence.CheckedAt,
		ExpiresAt: evidence.ExpiresAt}, nil
}

// reconciliationIdentity 要求对账专用 mTLS 身份、显式视图头与完整六坐标。
// 旧 grant、员工委托、执行身份或混传凭据都不能在此切换到治理分支。
// 要求对账专用身份与完整六坐标。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// 对账视图不返回完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
// 旧纪元缓存、证据到期与凭据混传被拒且重新在线验权，缓存不能代替验权。
// 证据截止不得刷新或延长，过期按原意图重查，不回退其他视图。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func reconciliationIdentity(p Principal, req ReconciliationRequest) bool {
	return p.Audience == audienceReconcile && p.VersionView == viewReconciliation &&
		req.View == viewReconciliation && p.Delegation == "" && p.DispatchGrant == "" &&
		req.TaskID != "" && req.AttemptID != "" && req.RunID != "" && req.Epoch != "" &&
		req.Workflow != "" && req.Version != ""
}

// onlineEvidence 先取当前纪元再查对账资格；缓存与旧纪元不构成可用证据。
// 查当前纪元与对账资格证据。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// 旧纪元缓存、证据到期与凭据混传被拒且重新在线验权，缓存不能代替验权。
// 证据截止不得刷新或延长，过期按原意图重查，不回退其他视图。
// 历史 1.0 读回不补锁、不重算；1.1 由 Engine 独立复核双摘要。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) onlineEvidence(ctx context.Context, p Principal,
	req ReconciliationRequest) (PolicyEvidence, error) {
	if s.Reconciliation == nil {
		return PolicyEvidence{}, domain.ErrAuthUnavailable
	}
	epoch, err := s.Reconciliation.CurrentEpoch(ctx, p, req.Workflow, req.Version)
	if err != nil || epoch == "" || epoch != req.Epoch {
		return PolicyEvidence{}, domain.ErrAuthUnavailable
	}
	evidence, err := s.Reconciliation.Verify(ctx, p, req.Coordination)
	if err != nil || evidence.Coordination != req.Coordination {
		return PolicyEvidence{}, domain.ErrAuthUnavailable
	}
	return evidence, nil
}

// matchEvidence 核对本地确切封存版本、双摘要、证据有效期与策略可解释性。
// 过期按原意图重查，不刷新或延长权威提供的截止；1.0 不补锁、不重算。
// 核对本地版本、双摘要与证据有效期。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// 证据截止不得刷新或延长，过期按原意图重查，不回退其他视图。
// 历史 1.0 读回不补锁、不重算；1.1 由 Engine 独立复核双摘要。
// RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) matchEvidence(ctx context.Context, p Principal, v VersionRecord,
	evidence PolicyEvidence) error {
	if v.Workflow != evidence.Workflow || v.ID != evidence.Version ||
		v.Environment != p.Scope.Environment || v.Purpose != evidence.Purpose ||
		v.DefinitionDigest != evidence.DefinitionDigest || v.ManifestDigest != evidence.ManifestDigest ||
		evidence.PolicyRevision == "" || !evidence.CheckedAt.Before(evidence.ExpiresAt) ||
		!expires(evidence.ExpiresAt, s.now()) {
		return domain.ErrAuthUnavailable
	}
	if v.Schema == schemaLegacy && len(evidence.Policies) == 0 {
		return domain.ErrState
	}
	fact := Fact{Workflow: v.Workflow, Version: v.ID, Purpose: v.Purpose,
		Digest: v.DefinitionDigest, ManifestDigest: v.ManifestDigest,
		Epoch: evidence.Epoch, Expires: evidence.ExpiresAt, Action: actionReconcileRead}
	return s.authorize(ctx, p, actionReconcileRead, fact)
}

// ExecutionVersionRead 按确切版本、双摘要及原范围在线核验现时执行读权。
// 与对账治理视图相互隔离；缓存、旧纪元缓存或凭据混传都不放行。
// 按现时执行读权读取确切版本。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// 历史 1.0 读回不补锁、不重算；1.1 由 Engine 独立复核双摘要。
// RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// EXECUTION_READ/VERSION 的现时执行读权与对账治理视图相互隔离。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) ExecutionVersionRead(ctx context.Context, p Principal,
	req ExecutionRequest) (ExecutionVersion, error) {
	if !executionIdentity(p, req) {
		return ExecutionVersion{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, actionExecutionRead,
		Fact{Workflow: req.Workflow, Version: req.Version, Epoch: req.Epoch,
			Action: actionExecutionRead}); err != nil {
		return ExecutionVersion{}, err
	}
	if s.Reconciliation == nil {
		return ExecutionVersion{}, domain.ErrAuthUnavailable
	}
	epoch, err := s.Reconciliation.CurrentEpoch(ctx, p, req.Workflow, req.Version)
	if err != nil || epoch == "" || epoch != req.Epoch {
		return ExecutionVersion{}, domain.ErrAuthUnavailable
	}
	v, err := s.Store.Version(ctx, p.Scope, req.Workflow, req.Version)
	if err != nil {
		return ExecutionVersion{}, err
	}
	if err = s.executionFacts(p, v); err != nil {
		return ExecutionVersion{}, err
	}
	return ExecutionVersion{Workflow: v.Workflow, ID: v.ID, Purpose: v.Purpose,
		DSLSchemaVersion: v.Schema, DSL: v.DSL, DependencyManifest: v.Manifest,
		ComponentLocks: v.Locks, DefinitionDigest: v.DefinitionDigest,
		ManifestDigest: v.ManifestDigest, Epoch: req.Epoch}, nil
}

// executionIdentity 只允许 W1 执行专用身份；视图头、旧 grant 与员工委托须全缺。
// 要求 W1 执行专用身份且无混传凭据。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// EXECUTION_READ/VERSION 的现时执行读权与对账治理视图相互隔离。
// 对账视图不返回完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func executionIdentity(p Principal, req ExecutionRequest) bool {
	return p.Audience == audienceEngine && p.VersionView == "" && p.DispatchGrant == "" &&
		p.Delegation == "" && req.TaskID != "" && req.AttemptID != "" && req.RunID != "" &&
		req.Epoch != "" && req.Workflow != "" && req.Version != ""
}

// executionFacts 对 1.1 读回独立重算双摘要；1.0 沿用历史内容，不补锁、不重算。
// 对 1.1 读回独立重算双摘要。
// 设计意图：RECONCILIATION_POLICY 是专用视图，只回双摘要、稳定路径与失败传播策略。
// EXECUTION_READ/VERSION 的现时执行读权与对账治理视图相互隔离。
// 对账视图不返回完整 DSL、输入、布局或执行权，不把对账资格当作运行许可。
// 旧纪元缓存、证据到期与凭据混传被拒且重新在线验权，缓存不能代替验权。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) executionFacts(p Principal, v VersionRecord) error {
	if v.Workflow == "" || v.ID == "" || v.Environment != p.Scope.Environment ||
		v.DefinitionDigest == "" || v.ManifestDigest == "" {
		return domain.ErrState
	}
	if v.Schema != schemaModern {
		return nil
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
