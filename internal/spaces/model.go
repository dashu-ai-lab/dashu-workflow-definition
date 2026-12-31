// Package spaces 承载设计态空间、成员、迁入归档与统一生命周期门禁的纯规则。
// 本包不连接数据库、不发网络请求，也不从请求体采信租户或员工身份。
// 外部事实一律经注入式窄端口核对；权威不可用失败关闭并保留原意图。
// 错误语义沿用 domain.Err* 具名哨兵，六位码由传输层已登记表映射。
// 空间修订、草稿修订与封存快照各自独立，设计态不写任务终态或运行态。
package spaces

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 空间类别与状态：个人空间不可加成员、转让或自行归档；共享空间可归档但默认隐藏。
const (
	KindPersonal   = "PERSONAL"
	KindShared     = "SHARED"
	StatusActive   = "ACTIVE"
	StatusArchived = "ARCHIVED"
)

// 角色只是空间关系模板，不授予资源使用、调试、发布或审批权。
const (
	RoleAdmin  = "ADMIN"
	RoleEditor = "EDITOR"
	RoleRunner = "RUNNER"
)

// 动作由服务端路由确定；域外动作用于验证职责边界与角色模板不越权。
const (
	ActEnsurePersonal  = "ensurePersonalWorkflowSpace"
	ActListSpaces      = "listWorkflowSpaces"
	ActGetSpace        = "getWorkflowSpace"
	ActViewArchived    = "viewArchivedSpace"
	ActCreateShared    = "createWorkflowSpace"
	ActPatchSpace      = "updateWorkflowSpace"
	ActListMembers     = "listWorkflowSpaceMembers"
	ActAddMember       = "addWorkflowSpaceMember"
	ActPatchMember     = "updateWorkflowSpaceMemberRole"
	ActRemoveMember    = "removeWorkflowSpaceMember"
	ActDepart          = "leaveWorkflowSpace"
	ActReceipt         = "readDepartureReceipt"
	ActCreateDraft     = "createWorkflowDefinition"
	ActReadDraft       = "readWorkflowDraft"
	ActSaveDraft       = "saveWorkflowDraft"
	ActSeal            = "sealWorkflowVersion"
	ActSwitchView      = "selectWorkflowSpaceView"
	ActTransfer        = "transferWorkflowToSharedSpace"
	ActArchiveSpace    = "archiveWorkflowSpace"
	ActArchiveWorkflow = "archiveWorkflowDefinition"
	ActTransferSource  = "transferPersonalSource"
	ActAcceptSpace     = "acceptSharedSpace"
	ActUseResource     = "useResource"
	ActDebug           = "debugAdmission"
	ActPublish         = "publicationHandoff"
	ActApprove         = "approvalDecision"
)

// 生命周期门禁持久阻断的四类新准入；只做一次「当前无任务」查询不算阻断。
const (
	BlockDefinition = "NEW_DEFINITION"
	BlockTransfer   = "TRANSFER"
	BlockDebug      = "DEBUG_ADMISSION"
	BlockPublish    = "PUBLICATION_HANDOFF"
	PhaseOpen       = "OPEN"
	PhaseClosed     = "CLOSED"
)

// 关闭门禁只认可权威终态或永久拒绝；超时、查无记录与未知一律保留阻断。
const (
	EvidenceTerminal = "AUTHORITY_TERMINAL"
	EvidenceReject   = "PERMANENT_REJECTION"
	EvidenceTimeout  = "TIMEOUT"
	EvidenceNoRecord = "NO_RECORD"
	EvidenceUnknown  = "UNKNOWN"
)

// 生命周期操作与在途意图类型；两者共用同一串行边界，互相排斥。
const (
	OpTransfer        = "TRANSFER"
	OpArchiveSpace    = "ARCHIVE_SPACE"
	OpArchiveWorkflow = "ARCHIVE_WORKFLOW"
	IntentDebug       = "DEBUG_ADMISSION"
	IntentPublish     = "PUBLICATION_EFFECT"
)

// 跨域职责越界能力：Definition 无对应能力且不代权威裁决。
const (
	CapTaskTerminal  = "WRITE_TASK_TERMINAL_STATE"
	CapObjectAuth    = "MAINTAIN_OBJECT_AUTHORIZATION_TABLE"
	CapActiveBinding = "CREATE_ACTIVE_PUBLICATION_BINDING"
	CapApproval      = "MAKE_APPROVAL_DECISION"
)

// 可披露阻塞类别只含类别名，绝不透出无权任务、人员或资源标识。
const (
	CategoryActivePublication = "ACTIVE_PUBLICATION"
	CategoryInFlight          = "IN_FLIGHT_OPERATION"
	CategoryUnarchived        = "UNARCHIVED_DEFINITION"
	CategoryNotAuthorizable   = "TARGET_SPACE_NOT_AUTHORIZABLE"
	CategoryStateConflict     = "LIFECYCLE_STATE_CONFLICT"
)

// 修订与稳定键的具名常量：避免裸数字与跨阶段共用同一个键。
const (
	revisionSeed int64 = 1
	revisionStep int64 = 1
	tagSpace           = "space"
	tagDraft           = "draft"
	keyBlock           = "block"
	keySettle          = "settle"
	keyIntent          = "intent"
)

// Principal 来自可信上下文：原员工委托加代理服务稳定主体，禁止请求体自报租户。
// 作用域每次存取都带齐租户与环境，不能由项目上下文或路径参数推断。
type Principal struct {
	Tenant      string
	Environment string
	Employee    string
	Enterprise  string
	Delegation  string
	Agent       string
}

// Scope 复用既有的领域作用域类型，不另建第二套身份框架。
// 复用既有领域作用域类型，不另建身份框架。
// 每次存取带齐租户与环境。
// 不由项目上下文或路径参数推断作用域。
func (p Principal) Scope() domain.Scope {
	return domain.Scope{Tenant: p.Tenant, Environment: p.Environment}
}

// KeyDomain 固定幂等键域；令牌与追踪头都不参与，换令牌或重启不改键域。
// 幂等键域固定为租户、环境、原员工委托与代理服务主体。
// 令牌与追踪头不参与。
// 换令牌或重启不改键域。
func (p Principal) KeyDomain() string {
	return fmt.Sprintf("%s|%s|%s+%s|%s", p.Tenant, p.Environment, p.Employee, p.Agent, p.Delegation)
}

// Space 只持有归属、成员修订与可见状态；空间修订不替代草稿修订。
type Space struct {
	ID          string
	Owner       string
	Enterprise  string
	Name        string
	Description string
	Kind        string
	Status      string
	Revision    int64
	Updated     int64
	Epoch       int64
}

// ETag 绑定资源类型、对象 ID 与当前修订，空间标签不能当草稿标签使用。
// 空间强标签绑定资源类型、对象 ID、当前修订与内容摘要。
// 空间标签不能当草稿标签使用。
// 跨类型复用一律条件失败。
func (s Space) ETag() string {
	return fmt.Sprintf("\"%s:%s:%d:%s\"", tagSpace, s.ID, s.Revision,
		domain.Digest([]any{s.ID, s.Revision, s.Kind, s.Status, s.Name, s.Description, s.Owner}))
}

// Advance 只在成员或空间元数据变更时推进空间修订，并刷新排序刻度。
// 只由空间元数据或成员变更推进。
// 同步刷新排序刻度，不修改草稿修订。
// 不复制历史封存快照。
func (s *Space) Advance(now int64) {
	s.Revision += revisionStep
	s.Updated = now
}

// Draft 是每工作流唯一的可变设计快照；不存在 task／attempt 运行态字段。
type Draft struct {
	WorkflowID string
	SpaceID    string
	Owner      string
	Revision   int64
	DSL        string
	Layout     string
	Digest     string
}

// ETag 与空间标签前缀分离，旧标签重放一律保留本地改动。
// 草稿标签与空间标签前缀分离。
// 绑定工作流 ID、修订与摘要。
// 旧标签按条件失败并保留本地改动。
func (d Draft) ETag() string {
	return fmt.Sprintf("\"%s:%s:%d:%s\"", tagDraft, d.WorkflowID, d.Revision, d.Digest)
}

// Advance 递增草稿修订并刷新摘要；迁入只改归属，不复制 DSL 或布局。
// 递增草稿修订并刷新摘要。
// 迁入只改归属，不复制 DSL 或布局。
// 不改写封存快照或依赖清单。
func (d *Draft) Advance() {
	d.Revision += revisionStep
	d.Digest = domain.Digest([]any{d.DSL, d.Layout, d.SpaceID, d.Owner, d.Revision})
}

// Member 是同企业有效员工与空间的单条关系；Valid 为假不参与有效管理员计数。
type Member struct {
	SpaceID    string
	Ref        string
	Enterprise string
	Role       string
	Valid      bool
	Updated    int64
}

// Snapshot 为不可变封存历史；迁入与归档都不改写摘要、正文或依赖。
type Snapshot struct {
	WorkflowID   string
	VersionID    string
	Digest       string
	Body         string
	Dependencies []string
}

// Receipt 只记本域操作回执；同键异参由摘要比对收敛为幂等冲突。
type Receipt struct {
	Key         string
	OperationID string
	Kind        string
	SpaceID     string
	WorkflowID  string
	Digest      string
	ETag        string
	Revision    int64
}

// Audit 记录迁入与边界冲突；不记录密钥、源码或敏感原文。
type Audit struct {
	Operation  string
	Actor      string
	SpaceID    string
	WorkflowID string
	Outcome    string
}

// Decision 区分对象隐藏与权限不足：隐藏一律按对象不可见处理。
type Decision struct {
	Visible bool
	Allow   bool
}

// Gate 是一次生命周期操作的持久阻断登记；两阶段各用独立稳定键。
type Gate struct {
	Intent    string
	Operation string
	Epoch     int64
	Phase     string
	Key       string
	Targets   []string
	Permits   map[string]bool
	Blocks    map[string]bool
	Rejection string
	ClosedBy  string
	Released  bool
}

// IntentFact 表示调试受理或发布生效按原意图登记的 OPEN 事实。
type IntentFact struct {
	Key        string
	Kind       string
	WorkflowID string
	Phase      string
	Epoch      int64
	ClosedBy   string
}

// Evidence 关闭门禁的证据；坐标、纪元或意图不吻合时保留阻断。
type Evidence struct {
	Kind   string
	Epoch  int64
	Intent string
}

// SpaceFacts 是发布域对空间归档前置事实的权威回答，不拼装缓存布尔值。
type SpaceFacts struct {
	UnarchivedApps       int
	ActivePublications   int
	InFlightTrials       int
	InFlightPublications int
}

// WorkflowFacts 是逐工作流权威事实；停用生效绑定须由发布域完成。
type WorkflowFacts struct {
	Published       bool
	InFlight        bool
	ActiveBindings  bool
	BindingsStopped bool
}

// DependencyVerdict 表示目标空间对当前草稿绑定依赖的可授权性判定。
type DependencyVerdict struct {
	Authorizable bool
}

// CheckTag 是强标签纯规则：资源类型、对象 ID 或修订任一不符即条件失败。
// 强标签纯规则：资源类型、对象 ID 或修订任一不符即失败。
// 空标签不接受。
// 重放检查之后才检查当前值。
func CheckTag(want, got string) error {
	if got == "" || want != got {
		return domain.ErrCondition
	}
	return nil
}

// RoleAllows 只回答角色模板能做什么；域外动作恒为假，须在线判权。
// 角色模板只回答空间关系能做什么。
// 域外动作恒为假，须由统一权限在线判权。
// 仅有运行权的成员不读草稿。
func RoleAllows(role, action string) bool {
	switch action {
	case ActUseResource, ActDebug, ActPublish, ActApprove:
		return false
	case ActReadDraft, ActSaveDraft:
		return role == RoleAdmin || role == RoleEditor
	case ActAddMember, ActPatchMember, ActRemoveMember, ActListMembers, ActPatchSpace:
		return role == RoleAdmin
	case ActListSpaces, ActGetSpace, ActSwitchView:
		return role == RoleAdmin || role == RoleEditor || role == RoleRunner
	default:
		return false
	}
}

// SortSpaces 固定按 (updated_at, space_id) DESC，与列表游标口径一致。
// 固定按 updated_at 与 space_id 降序。
// 与列表游标口径一致，避免分页漂移。
// 稳定顺序便于逐页复验。
func SortSpaces(items []Space) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Updated != items[j].Updated {
			return items[i].Updated > items[j].Updated
		}
		return items[i].ID > items[j].ID
	})
}

// SortMembers 固定按 member_ref ASC，游标同时绑定空间修订与当前授权。
// 固定按 member_ref 升序，与成员游标配套。
// 不返回无权关系详情。
// 空间修订漂移则游标失效。
func SortMembers(items []Member) {
	sort.Slice(items, func(i, j int) bool { return items[i].Ref < items[j].Ref })
}

// SortedTargets 让多目标按工作流 ID 升序取得许可，避免部分提交。
// 多目标按工作流 ID 升序，副本排序不改原输入。
// 未获齐许可不得部分提交。
// 门禁许可按此顺序取得。
func SortedTargets(ids []string) []string {
	out := append([]string(nil), ids...)
	sort.Strings(out)
	return out
}

// DesignState 断言设计态类型不承载 task／attempt 运行态字段。
// 反射断言设计态类型不承载 task／attempt 字段。
// 失败即视为职责越界。
// 不读取运行变量池或任务终态。
func DesignState(v any) bool {
	t := reflect.TypeOf(v)
	for t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return false
	}
	for i := 0; i < t.NumField(); i++ {
		name := strings.ToLower(t.Field(i).Name)
		if strings.Contains(name, "task") || strings.Contains(name, "attempt") {
			return false
		}
	}
	return true
}

// BusinessTableFields 统计业务表字段；BFF 转发信封必须为零业务表。
// 统计业务表字段，BFF 转发信封必须为零。
// 禁止 BFF 拼装空间、草稿或成员事实。
// 不把业务表读权下放到网关。
func BusinessTableFields(v any) int {
	t := reflect.TypeOf(v)
	for t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return 0
	}
	names := []string{"space", "draft", "member", "gate", "receipt", "audit", "snapshot"}
	count := 0
	for i := 0; i < t.NumField(); i++ {
		name := strings.ToLower(t.Field(i).Name)
		for _, n := range names {
			if strings.Contains(name, n) {
				count++
				break
			}
		}
	}
	return count
}

// CapabilityAllowed 表达职责边界：本域不写任务终态、对象授权表、
// 活动发布绑定或批准决定，任何此类能力都不存在。
// 职责边界断言：本域不存在跨域写入能力。
// 不写任务终态、对象授权表或活动发布绑定。
// 不代审批域作出批准决定。
func CapabilityAllowed(string) bool { return false }

// DisclosableCategories 只输出类别名，不透出无权任务、人员或资源标识。
// 只输出可披露阻塞类别名。
// 不透出无权任务、人员或资源标识。
// 权威未知不产出类别结论。
func DisclosableCategories(f SpaceFacts) []string {
	out := []string{}
	if f.UnarchivedApps > 0 {
		out = append(out, CategoryUnarchived)
	}
	if f.ActivePublications > 0 {
		out = append(out, CategoryActivePublication)
	}
	if f.InFlightTrials > 0 || f.InFlightPublications > 0 {
		out = append(out, CategoryInFlight)
	}
	return out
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
