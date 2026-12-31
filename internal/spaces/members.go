// 成员管理、列表游标与唯一草稿的纯规则编排。
// 空间角色模板只描述关系，任何资源使用、调试、发布或审批动作恒不被授予。
// 成员写入一律使用空间强 ETag 并推进空间修订；草稿标签与空间标签不混用。
// 个人空间不可加成员、转让或自行归档；共享空间禁止降级或移除最后一位管理员。
// 退出重放只回原 {space_id}，且必须先取得回执访问权，不回传已失权空间详情。
package spaces

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// ListMembers 只由管理员读取，按 member_ref ASC；游标绑定空间修订与当前授权。
// 管理员按 member_ref ASC 读取关系。
// 游标绑定空间修订与当前授权主体。
// 不返回草稿正文，修订漂移须从第一页重读。
func (s *Service) ListMembers(p Principal, spaceID string, q MemberQuery) (MemberPage, error) {
	if _, err := s.authorize(p, ActListMembers, spaceID); err != nil {
		return MemberPage{}, err
	}
	sp, err := s.spaceOf(spaceID)
	if err != nil {
		return MemberPage{}, err
	}
	after := ""
	if q.Cursor != "" {
		parts := strings.SplitN(q.Cursor, "|", 3)
		if len(parts) != 3 || parts[0] != strconv.FormatInt(sp.Revision, 10) || parts[2] != p.KeyDomain() {
			return MemberPage{}, domain.ErrCondition
		}
		after = parts[1]
	}
	items := s.P.Members.Members(spaceID)
	SortMembers(items)
	page := MemberPage{Revision: sp.Revision}
	for _, m := range items {
		if m.Ref <= after {
			continue
		}
		page.Items = append(page.Items, m)
		if q.Limit > 0 && len(page.Items) == q.Limit {
			break
		}
	}
	if len(page.Items) > 0 {
		last := page.Items[len(page.Items)-1]
		page.Next = fmt.Sprintf("%d|%s|%s", sp.Revision, last.Ref, p.KeyDomain())
	}
	return page, nil
}

// memberWrite 归集成员写命令的公共前置：验权、原键、空间状态与空间强标签。
// 个人空间或非 ACTIVE 空间一律拒绝且不推进空间修订。
// 成员写公共前置：验权、原键、空间类别与强标签。
// 个人空间加成员被拒且不推进空间修订。
// 归档空间禁止成员变更。
func (s *Service) memberWrite(p Principal, key, spaceID, tag, action string,
	digest string) (Space, Receipt, bool, error) {
	if _, err := s.authorize(p, action, spaceID); err != nil {
		return Space{}, Receipt{}, false, err
	}
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return Space{}, Receipt{}, false, err
	}
	if ok {
		sp, err := s.spaceOf(r.SpaceID)
		return sp, r, true, err
	}
	sp, err := s.spaceOf(spaceID)
	if err != nil {
		return Space{}, Receipt{}, false, err
	}
	if sp.Kind != KindShared {
		return sp, Receipt{}, false, domain.ErrState
	}
	if err := writable(sp); err != nil {
		return sp, Receipt{}, false, err
	}
	if err := CheckTag(sp.ETag(), tag); err != nil {
		return sp, Receipt{}, false, err
	}
	return sp, Receipt{}, false, nil
}

// commitMember 原子推进空间修订并固化回执；所有成员变更共用此出口。
// 所有成员变更统一推进空间修订并固化回执。
// 空间修订不替代草稿修订。
// 重放不重复推进修订。
func (s *Service) commitMember(key, action string, sp Space, digest string) Space {
	sp.Advance(s.P.Clock.Now())
	s.P.Spaces.PutSpace(sp)
	s.record(key, action, sp.ID, "", sp.ETag(), digest, sp.Revision)
	return sp
}

// AddMember 只接纳同企业有效员工；重复关系返回状态冲突，不提权企业员工身份。
// 只接纳同企业有效员工且每人一条关系。
// 重复关系返回状态冲突。
// 不把企业员工身份自动提权为空间管理员。
func (s *Service) AddMember(p Principal, key, spaceID, tag string,
	in MemberInput) (MemberReply, error) {
	digest := domain.Digest([]any{p.KeyDomain(), ActAddMember, spaceID, in})
	sp, r, replayed, err := s.memberWrite(p, key, spaceID, tag, ActAddMember, digest)
	if err != nil {
		return MemberReply{}, err
	}
	if replayed {
		m, ok := s.P.Members.Member(r.SpaceID, in.Ref)
		if !ok {
			return MemberReply{}, domain.ErrNotFound
		}
		return MemberReply{Member: m, ETag: sp.ETag()}, nil
	}
	if in.Enterprise != sp.Enterprise || !in.Valid || !validRole(in.Role) || in.Ref == "" {
		return MemberReply{}, domain.ErrInput
	}
	if _, exists := s.P.Members.Member(spaceID, in.Ref); exists {
		return MemberReply{}, domain.ErrState
	}
	m := Member{
		SpaceID: spaceID, Ref: in.Ref, Enterprise: in.Enterprise,
		Role: in.Role, Valid: true, Updated: s.P.Clock.Now(),
	}
	s.P.Members.PutMember(m)
	sp = s.commitMember(key, ActAddMember, sp, digest)
	return MemberReply{Member: m, ETag: sp.ETag()}, nil
}

// UpdateMemberRole 禁止降级最后一位有效管理员；角色模板不产生额外权限。
// 禁止降级最后一位有效管理员。
// 角色只作模板，不授予资源、调试、发布或审批权。
// 旧标签按条件失败并保留本地改动。
func (s *Service) UpdateMemberRole(p Principal, key, spaceID, ref, tag,
	role string) (MemberReply, error) {
	digest := domain.Digest([]any{p.KeyDomain(), ActPatchMember, spaceID, ref, role})
	sp, _, replayed, err := s.memberWrite(p, key, spaceID, tag, ActPatchMember, digest)
	if err != nil {
		return MemberReply{}, err
	}
	m, ok := s.P.Members.Member(spaceID, ref)
	if !ok {
		return MemberReply{}, domain.ErrNotFound
	}
	if replayed {
		return MemberReply{Member: m, ETag: sp.ETag()}, nil
	}
	if !validRole(role) {
		return MemberReply{}, domain.ErrInput
	}
	if m.Role == RoleAdmin && role != RoleAdmin && activeAdmins(s.P.Members.Members(spaceID)) <= 1 {
		return MemberReply{}, domain.ErrState
	}
	m.Role = role
	s.P.Members.PutMember(m)
	sp = s.commitMember(key, ActPatchMember, sp, digest)
	return MemberReply{Member: m, ETag: sp.ETag()}, nil
}

// RemoveMember 禁止移除最后一位有效管理员，接管须走受控运维流程并留审计。
// 禁止移除最后一位有效管理员。
// 接管须走受控运维流程并留审计。
// 所有变更推进空间修订。
func (s *Service) RemoveMember(p Principal, key, spaceID, ref, tag string) (SpaceReply, error) {
	digest := domain.Digest([]any{p.KeyDomain(), ActRemoveMember, spaceID, ref})
	sp, _, replayed, err := s.memberWrite(p, key, spaceID, tag, ActRemoveMember, digest)
	if err != nil {
		return SpaceReply{}, err
	}
	if replayed {
		return SpaceReply{Space: sp, ETag: sp.ETag(), Replayed: true}, nil
	}
	m, ok := s.P.Members.Member(spaceID, ref)
	if !ok {
		return SpaceReply{}, domain.ErrNotFound
	}
	if m.Role == RoleAdmin && activeAdmins(s.P.Members.Members(spaceID)) <= 1 {
		return SpaceReply{}, domain.ErrState
	}
	s.P.Members.DeleteMember(spaceID, ref)
	sp = s.commitMember(key, ActRemoveMember, sp, digest)
	return SpaceReply{Space: sp, ETag: sp.ETag()}, nil
}

// Depart 只退出本人；重放时仍须在线取得回执访问权才返回原 {space_id}。
// 只退出本人，重放先在线取得回执访问权。
// 只回原 space_id，不回传已失权空间详情。
// 失权后返回权限不足或对象不可见。
func (s *Service) Depart(p Principal, key, spaceID, tag string) (DepartReply, error) {
	digest := domain.Digest([]any{p.KeyDomain(), ActDepart, spaceID})
	if _, err := s.authorize(p, ActDepart, spaceID); err != nil {
		return DepartReply{}, err
	}
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return DepartReply{}, err
	}
	if ok {
		if _, err := s.authorize(p, ActReceipt, r.SpaceID); err != nil {
			return DepartReply{}, err
		}
		return DepartReply{SpaceID: r.SpaceID, Replayed: true}, nil
	}
	sp, _, _, err := s.memberWrite(p, key, spaceID, tag, ActDepart, digest)
	if err != nil {
		return DepartReply{}, err
	}
	m, ok := s.P.Members.Member(spaceID, p.Employee)
	if !ok {
		return DepartReply{}, domain.ErrNotFound
	}
	if m.Role == RoleAdmin && activeAdmins(s.P.Members.Members(spaceID)) <= 1 {
		return DepartReply{}, domain.ErrState
	}
	s.P.Members.DeleteMember(spaceID, p.Employee)
	s.commitMember(key, ActDepart, sp, digest)
	return DepartReply{SpaceID: sp.ID}, nil
}

// draftReader 区分个人空间本人与共享空间角色模板，RUNNER 恒不读草稿。
// 个人空间仅本人读，共享空间按角色模板判读。
// RUNNER 恒不读草稿。
// 隐藏对象按对象不可见处理。
func (s *Service) draftReader(sp Space, p Principal) error {
	if sp.Kind == KindPersonal {
		if sp.Owner != p.Employee {
			return domain.ErrNotFound
		}
		return nil
	}
	m, ok := s.P.Members.Member(sp.ID, p.Employee)
	if !ok || !m.Valid || !RoleAllows(m.Role, ActReadDraft) {
		return domain.ErrNotFound
	}
	return nil
}

// ReadDraft 先在线判权，再按角色模板隐藏；不以空间角色推定草稿读权。
// 先在线判权，再按角色模板隐藏。
// 不以空间角色推定对象级草稿读权。
// 权威不可用不返回草稿正文。
func (s *Service) ReadDraft(p Principal, workflowID string) (Draft, error) {
	if _, err := s.authorize(p, ActReadDraft, workflowID); err != nil {
		return Draft{}, err
	}
	d, ok := s.P.Drafts.Draft(workflowID)
	if !ok {
		return Draft{}, domain.ErrNotFound
	}
	sp, err := s.spaceOf(d.SpaceID)
	if err != nil {
		return Draft{}, err
	}
	if err := s.draftReader(sp, p); err != nil {
		return Draft{}, err
	}
	return d, nil
}

// CreateDraft 在明确空间内创建唯一可变草稿；普通保存不接受 space_id。
// 生命周期门禁已阻断新建时拒绝，归档空间也禁止新建。
// 在明确空间内创建唯一可变草稿。
// 普通保存不接受 space_id。
// 门禁阻断或归档空间一律拒绝，不产生第二份草稿。
func (s *Service) CreateDraft(p Principal, key, spaceID string,
	in CreateDraftInput) (DraftReply, error) {
	if _, err := s.authorize(p, ActCreateDraft, spaceID); err != nil {
		return DraftReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActCreateDraft, spaceID, in})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return DraftReply{}, err
	}
	if ok {
		d, found := s.P.Drafts.Draft(r.WorkflowID)
		if !found {
			return DraftReply{}, domain.ErrNotFound
		}
		return DraftReply{Draft: d, ETag: d.ETag()}, nil
	}
	sp, err := s.spaceOf(spaceID)
	if err != nil {
		return DraftReply{}, err
	}
	if err := writable(sp); err != nil {
		return DraftReply{}, err
	}
	if err := s.blockedByGate(BlockDefinition, spaceID); err != nil {
		return DraftReply{}, err
	}
	if in.WorkflowID == "" {
		return DraftReply{}, domain.ErrInput
	}
	if _, exists := s.P.Drafts.Draft(in.WorkflowID); exists {
		return DraftReply{}, domain.ErrState
	}
	d := Draft{
		WorkflowID: in.WorkflowID, SpaceID: sp.ID, Owner: sp.Owner,
		Revision: revisionSeed, DSL: in.DSL, Layout: in.Layout,
	}
	d.Digest = domain.Digest([]any{d.DSL, d.Layout, d.SpaceID, d.Owner, d.Revision})
	s.P.Drafts.PutDraft(d)
	s.record(key, ActCreateDraft, sp.ID, d.WorkflowID, d.ETag(), digest, d.Revision)
	return DraftReply{Draft: d, ETag: d.ETag()}, nil
}

// SwitchView 是只读视图投影；切换视图不复制草稿、不转移凭据、不改写封存。
// 只读视图投影，切换视图不复制草稿。
// 不转移凭据，不改写历史封存。
// 历史版本正文与依赖仍按各自授权读。
func (s *Service) SwitchView(p Principal, spaceID string) (View, error) {
	if _, err := s.authorize(p, ActSwitchView, spaceID); err != nil {
		return View{}, err
	}
	if _, err := s.spaceOf(spaceID); err != nil {
		return View{}, err
	}
	return View{SpaceID: spaceID, Drafts: s.P.Drafts.Drafts(spaceID)}, nil
}

// Seal 追加不可变封存快照；封存不改变草稿状态，也不覆盖既有历史。
// 追加不可变封存快照。
// 封存不改变草稿状态，历史不覆盖不补写。
// 旧标签重放返回原快照。
func (s *Service) Seal(p Principal, key, workflowID, tag string) (Snapshot, error) {
	if _, err := s.authorize(p, ActSeal, workflowID); err != nil {
		return Snapshot{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActSeal, workflowID})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return Snapshot{}, err
	}
	if ok {
		for _, snap := range s.P.Drafts.Snapshots(workflowID) {
			if snap.Digest == r.ETag {
				return snap, nil
			}
		}
		return Snapshot{}, domain.ErrNotFound
	}
	d, found := s.P.Drafts.Draft(workflowID)
	if !found {
		return Snapshot{}, domain.ErrNotFound
	}
	if err := CheckTag(d.ETag(), tag); err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{
		WorkflowID: d.WorkflowID, VersionID: domain.Digest([]any{d.WorkflowID, d.Revision, key}),
		Digest: d.Digest, Body: d.DSL, Dependencies: []string{},
	}
	s.P.Drafts.AppendSnapshot(snap)
	s.record(key, ActSeal, d.SpaceID, d.WorkflowID, snap.Digest, digest, d.Revision)
	return snap, nil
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
// 迁入依赖判权权威不可用时返回依赖失败并保留原意图对账。
// 生命周期门禁先持久阻断新建、迁入、调试及发布交接，再核对权威事实。
// OPEN 按原意图登记，多目标按工作流 ID 升序取齐全部许可。
// CLOSED 只凭权威终态或永久拒绝证据，关闭后不得重开。
// 两阶段各用独立稳定键，超时与查无记录不释放门禁。
// 在途受理与归档双向竞争，未获齐许可不得部分提交。
// 接管排除旧纪元提交，未知保留阻断并按原意图查证。
// 空间归档前置确认无未归档应用、生效发布及在途调试或发布。
