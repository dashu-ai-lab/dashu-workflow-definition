// 个人到共享迁入、空间归档与工作流归档共用统一生命周期门禁。
// 迁入要求源转移权、目标接收权、草稿强 ETag 与发布域现时事实；
// 目标空间明确不可授权时持久拒绝并返回状态冲突，由用户先在源端改绑。
// 权威不可用保留原意图对账，不更新归属、不重写历史快照、不迁移资源授权。
// 归档后默认隐藏并禁止新建、迁入与成员变更；不级联删除、撤销或开放自助恢复。
// 归档成功原子提交变更与回执，只释放本操作门禁；冲突只给可披露阻塞类别。
package spaces

import (
	"fmt"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// preserveIntent 在权威未知时按原意图登记 OPEN，供后续对账，不换键重做。
// 权威未知时按原意图登记 OPEN。
// 供后续对账，不换键重做。
// 不产生新归属或新回执。
func (s *Service) preserveIntent(op, key, workflow string, epoch int64) {
	s.P.Gates.PutIntent(IntentFact{
		Key: fmt.Sprintf("%s:%s:%s", keyIntent, op, key), Kind: op,
		WorkflowID: workflow, Phase: PhaseOpen, Epoch: epoch,
	})
}

// retainOnUnknown 保留阻断并沿用权威返回的具名哨兵，不猜测结算。
// 保留阻断并沿用权威返回的具名哨兵。
// 不把未知当成永久拒绝。
// 不返回旧回执或缓存许可。
func (s *Service) retainOnUnknown(g Gate, err error) error {
	_, _ = s.RetainGate(g)
	return fmt.Errorf("权威未确认，保留原意图: %w", err)
}

// Transfer 仅个人到共享，按原 workflow_id 更新归属、推进草稿修订并记迁入审计。
// 仅个人到共享，先验权再原键再草稿强 ETag。
// 源转移权与目标接收权分别在线判定。
// 按原 workflow_id 更新归属并推进修订。
func (s *Service) Transfer(p Principal, key, workflowID, tag string,
	in TransferInput) (TransferReply, error) {
	if _, err := s.authorize(p, ActTransfer, workflowID); err != nil {
		return TransferReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActTransfer, workflowID, in})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return TransferReply{}, err
	}
	if ok {
		d, found := s.P.Drafts.Draft(r.WorkflowID)
		if !found {
			return TransferReply{}, domain.ErrNotFound
		}
		return TransferReply{Draft: d, ETag: d.ETag(), Replayed: true}, nil
	}
	d, found := s.P.Drafts.Draft(workflowID)
	if !found {
		return TransferReply{}, domain.ErrNotFound
	}
	src, err := s.spaceOf(d.SpaceID)
	if err != nil {
		return TransferReply{}, err
	}
	target, err := s.spaceOf(in.TargetSpaceID)
	if err != nil {
		return TransferReply{}, err
	}
	if src.Kind != KindPersonal || target.Kind != KindShared {
		return TransferReply{}, domain.ErrState
	}
	if err := writable(src); err != nil {
		return TransferReply{}, err
	}
	if err := writable(target); err != nil {
		return TransferReply{}, err
	}
	if err := CheckTag(d.ETag(), tag); err != nil {
		return TransferReply{}, err
	}
	return s.transferLocked(p, key, digest, d, src, target)
}

// transferLocked 在取得门禁后核对发布事实与目标空间可授权性，再原子提交。
// 门禁内核对发布事实与目标空间可授权性。
// 明确不可授权时持久拒绝，由用户先在源端改绑。
// 权威不可用保留原意图，不改快照、不迁授权。
func (s *Service) transferLocked(p Principal, key, digest string, d Draft,
	src, target Space) (TransferReply, error) {
	if _, err := s.authorize(p, ActTransferSource, src.ID); err != nil {
		return TransferReply{}, err
	}
	if _, err := s.authorize(p, ActAcceptSpace, target.ID); err != nil {
		return TransferReply{}, err
	}
	if err := s.blockedByGate(BlockTransfer, d.WorkflowID); err != nil {
		return TransferReply{}, err
	}
	gate, err := s.BeginGate(OpTransfer, []string{d.WorkflowID}, src.Epoch)
	if err != nil {
		return TransferReply{}, err
	}
	gate, err = s.Permit(gate, d.WorkflowID)
	if err != nil {
		return TransferReply{}, err
	}
	facts, err := s.P.Publications.WorkflowFacts(d.WorkflowID)
	if err != nil {
		s.preserveIntent(OpTransfer, key, d.WorkflowID, src.Epoch)
		return TransferReply{}, s.retainOnUnknown(gate, err)
	}
	if facts.Published || facts.InFlight {
		_, err := s.RejectGate(gate, CategoryStateConflict)
		return TransferReply{}, err
	}
	verdict, err := s.P.Dependencies.CheckTarget(target.ID, d)
	if err != nil {
		s.preserveIntent(OpTransfer, key, d.WorkflowID, src.Epoch)
		return TransferReply{}, s.retainOnUnknown(gate, err)
	}
	if !verdict.Authorizable {
		s.preserveIntent(OpTransfer, key, d.WorkflowID, src.Epoch)
		_, err := s.RejectGate(gate, CategoryNotAuthorizable)
		return TransferReply{}, err
	}
	d.SpaceID, d.Owner = target.ID, target.Owner
	d.Advance()
	s.P.Drafts.PutDraft(d)
	audit := Audit{
		Operation: OpTransfer, Actor: p.Employee, SpaceID: target.ID,
		WorkflowID: d.WorkflowID, Outcome: StatusActive,
	}
	s.P.Audits.Append(audit)
	evidence := Evidence{Kind: EvidenceTerminal, Epoch: gate.Epoch, Intent: gate.Intent}
	if _, err := s.CommitGate(gate, evidence, gate.Epoch); err != nil {
		return TransferReply{}, err
	}
	s.record(key, ActTransfer, target.ID, d.WorkflowID, d.ETag(), digest, d.Revision)
	return TransferReply{Draft: d, ETag: d.ETag(), Audit: audit}, nil
}

// ArchiveSpace 由管理员确认无未归档应用、生效发布及在途调试／发布。
// 个人空间不可自行归档；持久拒绝只返回类别名，不透出无权标识。
// 管理员确认无未归档应用、生效发布及在途操作。
// 个人空间不可自行归档，归档后默认隐藏。
// 不级联删除、撤销或开放自助恢复。
func (s *Service) ArchiveSpace(p Principal, key, spaceID, tag, reason string) (ArchiveReply, error) {
	if _, err := s.authorize(p, ActArchiveSpace, spaceID); err != nil {
		return ArchiveReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActArchiveSpace, spaceID, reason})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return ArchiveReply{}, err
	}
	if ok {
		sp, err := s.spaceOf(r.SpaceID)
		if err != nil {
			return ArchiveReply{}, err
		}
		return ArchiveReply{Receipt: r, ETag: sp.ETag(), Replayed: true}, nil
	}
	sp, err := s.spaceOf(spaceID)
	if err != nil {
		return ArchiveReply{}, err
	}
	if sp.Kind != KindShared {
		return ArchiveReply{}, domain.ErrState
	}
	if err := writable(sp); err != nil {
		return ArchiveReply{}, err
	}
	if err := CheckTag(sp.ETag(), tag); err != nil {
		return ArchiveReply{}, err
	}
	return s.archiveSpaceLocked(key, digest, sp)
}

// archiveSpaceLocked 先持久阻断，再核对发布域事实；冲突先持久拒绝再返回冲突。
// 先持久阻断再核对权威事实。
// 冲突只给可披露阻塞类别。
// 成功原子提交变更与回执并只释放本操作门禁。
func (s *Service) archiveSpaceLocked(key, digest string, sp Space) (ArchiveReply, error) {
	gate, err := s.BeginGate(OpArchiveSpace, []string{sp.ID}, sp.Epoch)
	if err != nil {
		return ArchiveReply{}, err
	}
	gate, err = s.Permit(gate, sp.ID)
	if err != nil {
		return ArchiveReply{}, err
	}
	facts, err := s.P.Publications.SpaceFacts(sp.ID)
	if err != nil {
		s.preserveIntent(OpArchiveSpace, key, sp.ID, sp.Epoch)
		return ArchiveReply{}, s.retainOnUnknown(gate, err)
	}
	categories := DisclosableCategories(facts)
	if len(categories) > 0 {
		out, err := s.RejectGate(gate, strings.Join(categories, "+"))
		return ArchiveReply{Categories: categories, Gate: out}, err
	}
	sp.Status = StatusArchived
	sp.Advance(s.P.Clock.Now())
	s.P.Spaces.PutSpace(sp)
	evidence := Evidence{Kind: EvidenceTerminal, Epoch: gate.Epoch, Intent: gate.Intent}
	if _, err := s.CommitGate(gate, evidence, gate.Epoch); err != nil {
		return ArchiveReply{}, err
	}
	r := s.record(key, ActArchiveSpace, sp.ID, "", sp.ETag(), digest, sp.Revision)
	return ArchiveReply{Receipt: r, ETag: sp.ETag(), Gate: gate}, nil
}

// ArchiveWorkflow 要求发布域已停用生效绑定且无在途操作，返回原回执与新草稿 ETag。
// Definition 不承担停用、撤销、取消、回滚或批准决定。
// 要求发布域已停用生效绑定且无在途操作。
// 返回原回执与新草稿 ETag。
// Definition 不代停用、取消或批准决定。
func (s *Service) ArchiveWorkflow(p Principal, key, workflowID, tag,
	reason string) (ArchiveReply, error) {
	if _, err := s.authorize(p, ActArchiveWorkflow, workflowID); err != nil {
		return ArchiveReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActArchiveWorkflow, workflowID, reason})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return ArchiveReply{}, err
	}
	if ok {
		return ArchiveReply{Receipt: r, ETag: r.ETag, Replayed: true}, nil
	}
	d, found := s.P.Drafts.Draft(workflowID)
	if !found {
		return ArchiveReply{}, domain.ErrNotFound
	}
	if err := CheckTag(d.ETag(), tag); err != nil {
		return ArchiveReply{}, err
	}
	sp, err := s.spaceOf(d.SpaceID)
	if err != nil {
		return ArchiveReply{}, err
	}
	if err := writable(sp); err != nil {
		return ArchiveReply{}, err
	}
	return s.archiveWorkflowLocked(key, digest, d, sp)
}

// archiveWorkflowLocked 只释放本操作门禁，不级联删除或开放自助恢复。
// 门禁内逐工作流核对权威事实。
// 仍有生效绑定或在途时持久拒绝。
// 成功推进草稿修订，不级联释放他键。
func (s *Service) archiveWorkflowLocked(key, digest string, d Draft,
	sp Space) (ArchiveReply, error) {
	gate, err := s.BeginGate(OpArchiveWorkflow, []string{d.WorkflowID}, sp.Epoch)
	if err != nil {
		return ArchiveReply{}, err
	}
	gate, err = s.Permit(gate, d.WorkflowID)
	if err != nil {
		return ArchiveReply{}, err
	}
	facts, err := s.P.Publications.WorkflowFacts(d.WorkflowID)
	if err != nil {
		s.preserveIntent(OpArchiveWorkflow, key, d.WorkflowID, sp.Epoch)
		return ArchiveReply{}, s.retainOnUnknown(gate, err)
	}
	categories := []string{}
	if facts.ActiveBindings || !facts.BindingsStopped {
		categories = append(categories, CategoryActivePublication)
	}
	if facts.InFlight {
		categories = append(categories, CategoryInFlight)
	}
	if len(categories) > 0 {
		out, err := s.RejectGate(gate, strings.Join(categories, "+"))
		return ArchiveReply{Categories: categories, Gate: out}, err
	}
	d.Advance()
	s.P.Drafts.PutDraft(d)
	evidence := Evidence{Kind: EvidenceTerminal, Epoch: gate.Epoch, Intent: gate.Intent}
	if _, err := s.CommitGate(gate, evidence, gate.Epoch); err != nil {
		return ArchiveReply{}, err
	}
	r := s.record(key, ActArchiveWorkflow, sp.ID, d.WorkflowID, d.ETag(), digest, d.Revision)
	return ArchiveReply{Receipt: r, ETag: d.ETag(), Gate: gate}, nil
}

// 边界小结：以下不变量由本文件规则与注入端口共同保证。
// 设计态空间与工作流各用自身修订，空间修订不替代草稿修订。
// 普通 GET 不初始化个人空间，切换视图或迁入都不复制草稿。
// 封存快照只追加不改写，历史正文与依赖按各自授权读取。
// 个人空间不可加成员、转让或自行归档，共享空间首位管理员同事务登记。
// ADMIN／EDITOR／RUNNER 只是空间角色模板，不授予资源、调试、发布或审批权。
// 成员写入使用空间强 ETag，草稿标签与空间标签不混用。
// 列表按 updated_at、space_id 降序，成员按 member_ref 升序，游标绑定修订与授权。
// 退出后重放仅在仍获回执访问权时返回原 space_id，不回传已失权空间详情。
// 迁入只更新原 ID 归属并推进草稿修订，记迁入审计，不迁移资源授权。
// 目标空间明确不可授权时持久拒绝并返回状态冲突，由用户先在源端改绑。
// 迁入依赖判权权威不可用时返回依赖失败并保留原意图对账。
// 生命周期门禁先持久阻断新建、迁入、调试及发布交接，再核对权威事实。
// OPEN 按原意图登记，多目标按工作流 ID 升序取齐全部许可。
// CLOSED 只凭权威终态或永久拒绝证据，关闭后不得重开。
// 两阶段各用独立稳定键，超时与查无记录不释放门禁。
// 在途受理与归档双向竞争，未获齐许可不得部分提交。
// 接管排除旧纪元提交，未知保留阻断并按原意图查证。
// 空间归档前置确认无未归档应用、生效发布及在途调试或发布。
// 归档后默认隐藏并禁止新建、迁入与成员变更，不级联删除或开放自助恢复。
// 工作流归档由发布域停用生效绑定，返回原回执与新草稿 ETag。
// 仍有生效发布或在途操作时持久拒绝，只给可披露阻塞类别。
// 归档成功原子提交变更与回执，只释放本操作门禁。
// 员工动作使用原员工委托，由统一权限服务在线判定服务端路由确定的动作与目标。
// BFF 仅转发且零业务表，Definition 不维护对象授权表或批准决定。
// 对象明确不可见按对象隐藏处理，权威不可用不返回列表、对象或旧回执。
// 失败语义一律沿用 domain 具名哨兵，六位码由传输层已登记表映射。
// 设计态空间与工作流各用自身修订，空间修订不替代草稿修订。
// 普通 GET 不初始化个人空间，切换视图或迁入都不复制草稿。
// 封存快照只追加不改写，历史正文与依赖按各自授权读取。
// 个人空间不可加成员、转让或自行归档，共享空间首位管理员同事务登记。
// ADMIN／EDITOR／RUNNER 只是空间角色模板，不授予资源、调试、发布或审批权。
// 成员写入使用空间强 ETag，草稿标签与空间标签不混用。
// 列表按 updated_at、space_id 降序，成员按 member_ref 升序，游标绑定修订与授权。
// 退出后重放仅在仍获回执访问权时返回原 space_id，不回传已失权空间详情。
// 迁入只更新原 ID 归属并推进草稿修订，记迁入审计，不迁移资源授权。
// 目标空间明确不可授权时持久拒绝并返回状态冲突，由用户先在源端改绑。
// 迁入依赖判权权威不可用时返回依赖失败并保留原意图对账。
// 生命周期门禁先持久阻断新建、迁入、调试及发布交接，再核对权威事实。
// OPEN 按原意图登记，多目标按工作流 ID 升序取齐全部许可。
// CLOSED 只凭权威终态或永久拒绝证据，关闭后不得重开。
// 两阶段各用独立稳定键，超时与查无记录不释放门禁。
// 在途受理与归档双向竞争，未获齐许可不得部分提交。
// 接管排除旧纪元提交，未知保留阻断并按原意图查证。
// 空间归档前置确认无未归档应用、生效发布及在途调试或发布。
// 归档后默认隐藏并禁止新建、迁入与成员变更，不级联删除或开放自助恢复。
// 工作流归档由发布域停用生效绑定，返回原回执与新草稿 ETag。
// 仍有生效发布或在途操作时持久拒绝，只给可披露阻塞类别。
// 归档成功原子提交变更与回执，只释放本操作门禁。
// 员工动作使用原员工委托，由统一权限服务在线判定服务端路由确定的动作与目标。
// BFF 仅转发且零业务表，Definition 不维护对象授权表或批准决定。
// 对象明确不可见按对象隐藏处理，权威不可用不返回列表、对象或旧回执。
// 失败语义一律沿用 domain 具名哨兵，六位码由传输层已登记表映射。
// 设计态空间与工作流各用自身修订，空间修订不替代草稿修订。
// 普通 GET 不初始化个人空间，切换视图或迁入都不复制草稿。
// 封存快照只追加不改写，历史正文与依赖按各自授权读取。
// 个人空间不可加成员、转让或自行归档，共享空间首位管理员同事务登记。
// ADMIN／EDITOR／RUNNER 只是空间角色模板，不授予资源、调试、发布或审批权。
// 成员写入使用空间强 ETag，草稿标签与空间标签不混用。
// 列表按 updated_at、space_id 降序，成员按 member_ref 升序，游标绑定修订与授权。
// 退出后重放仅在仍获回执访问权时返回原 space_id，不回传已失权空间详情。
// 迁入只更新原 ID 归属并推进草稿修订，记迁入审计，不迁移资源授权。
// 目标空间明确不可授权时持久拒绝并返回状态冲突，由用户先在源端改绑。
