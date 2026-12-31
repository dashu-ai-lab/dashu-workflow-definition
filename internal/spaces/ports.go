// 本文件定义按调用方划分的注入式窄端口与命令／回执形状。
// 端口只描述纯规则需要的事实，不暴露 SQL、连接、令牌或传输层细节。
// 权威类端口返回 domain.ErrAuthUnavailable／domain.ErrUnavailable 时，
// 调用方必须失败关闭：不返回列表、对象、旧回执，也不兜底假数据。
// Fake 实现只存在于测试文件，生产装配点由组合根注入。
package spaces

import "github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

// Authority 是统一权限服务的在线判权入口；动作与目标由服务端路由确定。
// 不采信请求体身份字段、代理裸身份头或缓存许可。
type Authority interface {
	Judge(p Principal, action, target string) (Decision, error)
}

// SpaceLedger 承担个人空间原子唯一初始化与共享空间加首位管理员的同事务写入。
type SpaceLedger interface {
	PersonalOf(enterprise, employee string) (Space, bool)
	AtomicPersonal(s Space) (Space, bool)
	AtomicShared(s Space, admin Member)
	Space(id string) (Space, bool)
	Spaces() []Space
	PutSpace(s Space)
}

// MemberLedger 每人一条关系；成员变更与空间修订由服务层统一推进。
type MemberLedger interface {
	Member(space, ref string) (Member, bool)
	Members(space string) []Member
	PutMember(m Member)
	DeleteMember(space, ref string)
}

// DraftLedger 保证每工作流仅一份可变草稿，封存快照只追加不改写。
type DraftLedger interface {
	Draft(workflow string) (Draft, bool)
	Drafts(space string) []Draft
	PutDraft(d Draft)
	Snapshots(workflow string) []Snapshot
	AppendSnapshot(s Snapshot)
}

// ReceiptLedger 按原幂等键保存回执，摘要用于区分同键同参与同键异参。
type ReceiptLedger interface {
	Receipt(key string) (Receipt, bool)
	PutReceipt(r Receipt)
}

// AuditLog 只追加迁入审计与职责归属冲突登记。
type AuditLog interface {
	Append(a Audit)
	Entries() []Audit
}

// GateLedger 保存持久阻断、在途意图与关闭记录。
// Release 只清空本键阻断，不级联释放他键；已关闭意图保留供重开检查。
type GateLedger interface {
	Gate(key string) (Gate, bool)
	Gates() []Gate
	PutGate(g Gate)
	Release(key string)
	Intent(key string) (IntentFact, bool)
	PutIntent(f IntentFact)
	InFlight() []IntentFact
}

// PublicationAuthority 逐工作流回答生效、在途与停用事实，不用汇总布尔值代替。
type PublicationAuthority interface {
	SpaceFacts(space string) (SpaceFacts, error)
	WorkflowFacts(workflow string) (WorkflowFacts, error)
}

// DependencyAuthority 核对当前草稿绑定依赖在目标空间是否可授权；契约待联签。
type DependencyAuthority interface {
	CheckTarget(space string, d Draft) (DependencyVerdict, error)
}

// Clock 提供单调递增刻度，用于列表排序与更新时刻，不引入真实时间依赖。
type Clock interface{ Now() int64 }

// Forwarder 是 BFF 转发的窄端口；Definition 不承担 BFF 业务表。
type Forwarder interface {
	Forward(req ForwardRequest) (ForwardReply, error)
}

// Ports 是纯规则所需的全部外部事实；测试以 Fake 逐端口替换。
type Ports struct {
	Spaces       SpaceLedger
	Members      MemberLedger
	Drafts       DraftLedger
	Receipts     ReceiptLedger
	Audits       AuditLog
	Gates        GateLedger
	Authority    Authority
	Publications PublicationAuthority
	Dependencies DependencyAuthority
	Clock        Clock
	Forward      Forwarder
}

// SpaceCursor 绑定 (updated_at, space_id) 排序位置、空间修订与当前授权主体。
type SpaceCursor struct {
	Updated   int64
	ID        string
	Revision  int64
	Principal string
}

// Check 校验游标未漂移：修订变化或换主体后须从第一页重读。
// 游标绑定空间修订与当前授权主体。
// 零值游标从第一页读。
// 修订变化或换主体按条件失败，不回放他人回执。
func (c SpaceCursor) Check(revision int64, p Principal) error {
	if c.Updated == 0 && c.ID == "" {
		return nil
	}
	if c.Revision != revision || c.Principal != p.KeyDomain() {
		return domain.ErrCondition
	}
	return nil
}

// SpaceQuery 默认只列 ACTIVE；归档空间默认隐藏。
type SpaceQuery struct {
	Status string
	Limit  int
	Cursor SpaceCursor
}

// MemberQuery 的游标绑定空间修订与当前授权主体。
type MemberQuery struct {
	Limit  int
	Cursor string
}

// SpacePage 与列表游标配套，不回显无权对象标识。
type SpacePage struct {
	Items []Space
	Next  SpaceCursor
}

// MemberPage 按 member_ref ASC 返回关系，不返回草稿正文。
type MemberPage struct {
	Items    []Member
	Next     string
	Revision int64
}

// CreateSpaceInput 只收空间元数据；企业身份来自可信上下文。
type CreateSpaceInput struct {
	Name        string
	Description string
}

// PatchSpaceInput 至少一项；显式空串表示清空说明。
type PatchSpaceInput struct {
	Name        *string
	Description *string
}

// MemberInput 只接纳同企业有效员工，重复关系为状态冲突。
type MemberInput struct {
	Ref        string
	Enterprise string
	Role       string
	Valid      bool
}

// CreateDraftInput 的工作流 ID 由内部调用确定，不接受空间参数覆盖归属。
type CreateDraftInput struct {
	WorkflowID string
	DSL        string
	Layout     string
}

// TransferInput 仅个人到共享；不得附带改绑、快照改写或授权迁移开关。
type TransferInput struct {
	TargetSpaceID string
}

// SpaceReply 给空间实体与其强 ETag；重放不产生第二空间。
type SpaceReply struct {
	Space    Space
	ETag     string
	Replayed bool
}

// MemberReply 给成员关系与推进后的空间 ETag。
type MemberReply struct {
	Member Member
	ETag   string
}

// DraftReply 给唯一可变草稿与其草稿 ETag，不与空间标签混用。
type DraftReply struct {
	Draft Draft
	ETag  string
}

// DepartReply 只回原 {space_id}，不回传已失权的空间详情。
type DepartReply struct {
	SpaceID  string
	Replayed bool
}

// View 是切换视图的只读投影；只含引用，不复制草稿或历史封存。
type View struct {
	SpaceID string
	Drafts  []Draft
}

// TransferReply 明示未迁移资源授权、未改写封存快照。
type TransferReply struct {
	Draft                  Draft
	ETag                   string
	Audit                  Audit
	ResourceGrantsMigrated bool
	SnapshotsRewritten     bool
	Replayed               bool
}

// ArchiveReply 给原回执、新强 ETag 与可披露阻塞类别；成功只释放本操作门禁。
type ArchiveReply struct {
	Receipt    Receipt
	ETag       string
	Categories []string
	Gate       Gate
	Replayed   bool
}

// ForwardRequest 是 BFF 零业务表转发信封；不含任何业务表字段。
type ForwardRequest struct {
	Operation string
	Path      string
	Body      string
	Principal Principal
}

// ForwardReply 只回传下游信封，不解释或拼接业务表字段。
type ForwardReply struct {
	Data string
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
