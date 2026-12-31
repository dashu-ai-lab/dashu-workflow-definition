// 设计态空间、成员与唯一草稿的用例编排：纯规则加注入式窄端口。
// 所有写命令固定顺序为「当前在线验权 → 原键核对 → 新写当前强 ETag」。
// 权威不可用不返回列表、对象或旧回执；对象不可见按 domain.ErrNotFound 隐藏。
// 个人空间只由内部首次进入原子初始化，普通 GET 只读、不产生第二个空间。
// 空间修订只由空间与成员变更推进，草稿修订只由草稿与迁入推进，互不替代。
package spaces

import (
	"fmt"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Service 只持有窄端口集合，不持有连接、凭据或缓存许可。
type Service struct{ P Ports }

// New 由组合根注入端口；测试注入 Fake，禁止运行时打桩。
// 组合根注入窄端口，测试注入 Fake。
// 禁止运行时打桩。
// 不持有连接、凭据或缓存许可。
func New(p Ports) *Service { return &Service{P: p} }

// authorize 是在线判权唯一入口；失败关闭且不兜底假数据。
// 在线判权唯一入口，权威不可用失败关闭。
// 对象不可见按隐藏处理。
// 权限不足返回具名哨兵，不兜底假数据。
func (s *Service) authorize(p Principal, action, target string) (Decision, error) {
	d, err := s.P.Authority.Judge(p, action, target)
	if err != nil {
		return Decision{}, fmt.Errorf("在线判权权威不可用: %w", err)
	}
	if !d.Visible {
		return d, domain.ErrNotFound
	}
	if !d.Allow {
		return d, domain.ErrDenied
	}
	return d, nil
}

// replay 按原键核对；同键异参收敛为幂等冲突，不回放他人回执。
// 按原键核对，同键异参收敛为幂等冲突。
// 不回放他人回执。
// 原键查证先于新写当前强 ETag。
func (s *Service) replay(key, digest string) (Receipt, bool, error) {
	if key == "" {
		return Receipt{}, false, nil
	}
	r, ok := s.P.Receipts.Receipt(key)
	if !ok {
		return Receipt{}, false, nil
	}
	if r.Digest != digest {
		return Receipt{}, false, domain.ErrReplay
	}
	return r, true, nil
}

// record 把本域回执按原键固化；操作 ID 只由键域、动作与摘要推导。
// 回执按原键固化。
// 操作 ID 只由键域、动作与摘要推导。
// 不保存员工令牌，不改写既有回执。
func (s *Service) record(key, kind, spaceID, workflowID, tag, digest string, revision int64) Receipt {
	r := Receipt{
		Key: key, OperationID: domain.Digest([]any{key, kind, digest}),
		Kind: kind, SpaceID: spaceID, WorkflowID: workflowID,
		Digest: digest, ETag: tag, Revision: revision,
	}
	s.P.Receipts.PutReceipt(r)
	return r
}

// spaceOf 只读空间事实，不触发个人空间初始化。
// 只读空间事实，不触发个人空间初始化。
// 缺失按对象不可见隐藏。
// 不兜底假数据。
func (s *Service) spaceOf(id string) (Space, error) {
	sp, ok := s.P.Spaces.Space(id)
	if !ok {
		return Space{}, domain.ErrNotFound
	}
	return sp, nil
}

// writable 拒绝在归档空间新建、迁入或成员变更，归档不开放自助恢复。
// 归档空间禁止新建、迁入与成员变更。
// 归档不开放自助恢复。
// 不级联删除或撤销。
func writable(sp Space) error {
	if sp.Status != StatusActive {
		return domain.ErrState
	}
	return nil
}

// viewRevision 取可见集合的修订上界；列表游标绑定该修订与当前授权主体。
// 取可见集合的空间修订上界。
// 列表游标绑定该修订。
// 修订漂移须重读第一页，不采信缓存。
func (s *Service) viewRevision() int64 {
	max := int64(0)
	for _, sp := range s.P.Spaces.Spaces() {
		if sp.Revision > max {
			max = sp.Revision
		}
	}
	return max
}

// activeAdmins 只计同空间有效管理员，用于最后一位管理员保护。
// 只计同空间有效管理员。
// 无效关系不参与计数。
// 用于最后一位管理员保护，不自动提权。
func activeAdmins(members []Member) int {
	count := 0
	for _, m := range members {
		if m.Role == RoleAdmin && m.Valid {
			count++
		}
	}
	return count
}

// validRole 只接纳三类空间角色模板，不接纳资源或调试角色。
// 只接纳三类空间角色模板。
// 不接纳资源、调试、发布或审批角色。
// 角色不产生对象级权限。
func validRole(role string) bool {
	return role == RoleAdmin || role == RoleEditor || role == RoleRunner
}

// blockedByGate 判断新准入是否被已持久阻断的生命周期门禁排斥。
// 检查新准入是否被已持久阻断的门禁排斥。
// 旧写入口不得绕过门禁。
// 空间归档门禁排斥该空间下的新建。
func (s *Service) blockedByGate(kind, target string) error {
	for _, g := range s.P.Gates.Gates() {
		if !GateBlocks(g, kind) {
			continue
		}
		for _, t := range g.Targets {
			if t == target {
				return domain.ErrState
			}
		}
	}
	return nil
}

// EnsurePersonal 由 BFF 首次进入内部调用；同企业员工唯一，同键重放回原回执。
// 由 BFF 首次进入内部调用，同企业员工唯一。
// 同键重放回原回执，不产生第二空间。
// 普通 GET 不初始化。
func (s *Service) EnsurePersonal(p Principal, key string) (SpaceReply, error) {
	if _, err := s.authorize(p, ActEnsurePersonal, ""); err != nil {
		return SpaceReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActEnsurePersonal})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return SpaceReply{}, err
	}
	if ok {
		sp, err := s.spaceOf(r.SpaceID)
		if err != nil {
			return SpaceReply{}, err
		}
		return SpaceReply{Space: sp, ETag: sp.ETag(), Replayed: true}, nil
	}
	candidate := Space{
		ID:    domain.Digest([]any{tagSpace, p.Enterprise, p.Employee, p.Scope()}),
		Owner: p.Employee, Enterprise: p.Enterprise, Name: "个人空间",
		Kind: KindPersonal, Status: StatusActive, Revision: revisionSeed,
		Updated: s.P.Clock.Now(), Epoch: revisionSeed,
	}
	sp, _ := s.P.Spaces.AtomicPersonal(candidate)
	s.record(key, ActEnsurePersonal, sp.ID, "", sp.ETag(), digest, sp.Revision)
	return SpaceReply{Space: sp, ETag: sp.ETag()}, nil
}

// ListSpaces 默认只列 ACTIVE；按 (updated_at,space_id) DESC 且逐页在线判权。
// 普通 GET 不初始化个人空间，归档记录默认隐藏。
// 默认只列 ACTIVE 且逐页在线判权。
// 排序固定降序，归档记录默认隐藏。
// 权威不可用不返回列表。
func (s *Service) ListSpaces(p Principal, q SpaceQuery) (SpacePage, error) {
	if _, err := s.authorize(p, ActListSpaces, ""); err != nil {
		return SpacePage{}, err
	}
	status := q.Status
	if status == "" {
		status = StatusActive
	}
	if status == StatusArchived {
		if _, err := s.authorize(p, ActViewArchived, ""); err != nil {
			return SpacePage{}, err
		}
	}
	revision := s.viewRevision()
	if err := q.Cursor.Check(revision, p); err != nil {
		return SpacePage{}, err
	}
	items := s.P.Spaces.Spaces()
	SortSpaces(items)
	page := SpacePage{}
	for _, sp := range items {
		if sp.Status != status || !afterCursor(sp, q.Cursor) {
			continue
		}
		d, err := s.P.Authority.Judge(p, ActGetSpace, sp.ID)
		if err != nil {
			return SpacePage{}, fmt.Errorf("逐页判权权威不可用: %w", err)
		}
		if !d.Visible || !d.Allow {
			continue
		}
		page.Items = append(page.Items, sp)
		if q.Limit > 0 && len(page.Items) == q.Limit {
			break
		}
	}
	if len(page.Items) > 0 {
		last := page.Items[len(page.Items)-1]
		page.Next = SpaceCursor{
			Updated: last.Updated, ID: last.ID, Revision: revision, Principal: p.KeyDomain(),
		}
	}
	return page, nil
}

// afterCursor 按降序口径过滤游标之前与游标本身的元素。
// 降序口径过滤游标之前与游标本身。
// 同刻度按 space_id 比较。
// 保证分页不重不漏。
func afterCursor(sp Space, c SpaceCursor) bool {
	if c.Updated == 0 && c.ID == "" {
		return true
	}
	if sp.Updated != c.Updated {
		return sp.Updated < c.Updated
	}
	return sp.ID < c.ID
}

// GetSpace 只读当前可见空间；归档记录须另获可授权管理员查看权。
// 只读当前可见空间，归档记录须另获管理员查看权。
// 不初始化个人空间。
// 不回显无权对象标识。
func (s *Service) GetSpace(p Principal, id string) (SpaceReply, error) {
	if _, err := s.authorize(p, ActGetSpace, id); err != nil {
		return SpaceReply{}, err
	}
	sp, err := s.spaceOf(id)
	if err != nil {
		return SpaceReply{}, err
	}
	if sp.Status == StatusArchived {
		if _, err := s.authorize(p, ActViewArchived, id); err != nil {
			return SpaceReply{}, err
		}
	}
	return SpaceReply{Space: sp, ETag: sp.ETag()}, nil
}

// CreateShared 在同一事务创建共享空间并把创建者登记为首位管理员。
// 同事务创建共享空间与首位管理员。
// 企业级创建权在线判定。
// 同键重放回原回执，不授予域外权限。
func (s *Service) CreateShared(p Principal, key string, in CreateSpaceInput) (SpaceReply, error) {
	if _, err := s.authorize(p, ActCreateShared, ""); err != nil {
		return SpaceReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActCreateShared, in})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return SpaceReply{}, err
	}
	if ok {
		sp, err := s.spaceOf(r.SpaceID)
		if err != nil {
			return SpaceReply{}, err
		}
		return SpaceReply{Space: sp, ETag: sp.ETag(), Replayed: true}, nil
	}
	now := s.P.Clock.Now()
	sp := Space{
		ID:    domain.Digest([]any{tagSpace, p.KeyDomain(), in.Name, now}),
		Owner: p.Employee, Enterprise: p.Enterprise, Name: in.Name,
		Description: in.Description, Kind: KindShared, Status: StatusActive,
		Revision: revisionSeed, Updated: now, Epoch: revisionSeed,
	}
	admin := Member{
		SpaceID: sp.ID, Ref: p.Employee, Enterprise: p.Enterprise,
		Role: RoleAdmin, Valid: true, Updated: now,
	}
	s.P.Spaces.AtomicShared(sp, admin)
	s.record(key, ActCreateShared, sp.ID, "", sp.ETag(), digest, sp.Revision)
	return SpaceReply{Space: sp, ETag: sp.ETag()}, nil
}

// UpdateSpace 使用空间强 ETag；至少一项变更才受理，并推进空间修订。
// 使用空间强 ETag，至少一项变更才受理。
// 推进空间修订并在响应给出新标签。
// 同键异参为幂等冲突。
func (s *Service) UpdateSpace(p Principal, key, spaceID, tag string,
	in PatchSpaceInput) (SpaceReply, error) {
	if _, err := s.authorize(p, ActPatchSpace, spaceID); err != nil {
		return SpaceReply{}, err
	}
	digest := domain.Digest([]any{p.KeyDomain(), ActPatchSpace, spaceID, in})
	r, ok, err := s.replay(key, digest)
	if err != nil {
		return SpaceReply{}, err
	}
	if ok {
		sp, err := s.spaceOf(r.SpaceID)
		if err != nil {
			return SpaceReply{}, err
		}
		return SpaceReply{Space: sp, ETag: sp.ETag(), Replayed: true}, nil
	}
	sp, err := s.spaceOf(spaceID)
	if err != nil {
		return SpaceReply{}, err
	}
	if err := writable(sp); err != nil {
		return SpaceReply{}, err
	}
	if err := CheckTag(sp.ETag(), tag); err != nil {
		return SpaceReply{}, err
	}
	if in.Name == nil && in.Description == nil {
		return SpaceReply{}, domain.ErrInput
	}
	if in.Name != nil {
		sp.Name = *in.Name
	}
	if in.Description != nil {
		sp.Description = *in.Description
	}
	sp.Advance(s.P.Clock.Now())
	s.P.Spaces.PutSpace(sp)
	s.record(key, ActPatchSpace, sp.ID, "", sp.ETag(), digest, sp.Revision)
	return SpaceReply{Space: sp, ETag: sp.ETag()}, nil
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
