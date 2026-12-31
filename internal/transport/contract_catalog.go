package transport

// 32 项目录以 API 主分册 §0 为唯一事实来源，路径带 /internal/v1 前缀。
// 设计评审与目标联调分开登记：评审通过不等于接线、联调或生产放行。
// 候选开关只描述默认关闭状态，未接线操作不因生成 OpenAPI 成功而提级。
// 目录不是路由表：注册与否由装配门禁与首期禁用约束决定。
type contractEntry struct {
	method, path, operationID string
	design, target, candidate string
	w1                        bool
}

// 路径常量与两份 OpenAPI 的路径逐字对齐，不建缩写别名或双轨入口。
// defs/def/vers/ver 对应 §2.1–2.11，spaces 系列对应 §2B.2 空间与成员。
// comps/comp 对应 §2B.1 组件声明，ops 对应 §2.11 操作查询。
const (
	internalPath = "/internal/v1"
	defs         = internalPath + "/workflow-definitions"
	def          = defs + "/{workflow_id}"
	vers         = def + "/versions"
	ver          = vers + "/{version_id}"
	spaces       = internalPath + "/workflow-spaces"
	space        = spaces + "/{space_id}"
	members      = space + "/members"
	member       = members + "/{member_ref}"
	comps        = internalPath + "/workflow-components"
	comp         = comps + "/{type}/versions/{node_version}"
	ops          = internalPath + "/workflow-definition-operations"
)

// 状态取值受控：目标联调只能待验收或首期不适用，绝不出现「通过」。
// 首期禁用项设计评审标为后续目标契约，但仍计在 32 项目录内。
// 设计评审两种取值都属通过，后续目标契约不等于首期开放。
// 候选开关三种取值分别覆盖 W1 现行、目标增量与在线下架。
const (
	designApproved      = "通过"
	designLater         = "通过（后续目标契约）"
	targetPending       = "待验收"
	targetNotApplicable = "首期不适用"
	candidateW1         = "无候选开关"
	candidateIncrement  = "候选默认关闭／未接线"
	candidateFirstPhase = "x-workflow-first-phase-enabled: false"
)

// 公开 §42A 白名单与三项受管适配单列，绝不用来推导内部 32 项状态。
// 公开创建标识 createDefinition 与内部 createWorkflowDefinition 不同名。
var contractPublicW1 = []string{
	"createDefinition", "listWorkflowDefinitions", "getWorkflowDefinition",
	"getWorkflowDraft", "replaceWorkflowDraft", "validateWorkflowDraft",
	"createWorkflowVersion", "listWorkflowVersions", "getWorkflowVersion",
	"submitWorkflowPublication", "getWorkflowDefinitionOperation",
}

// 受管适配只覆盖定义列表、草稿读取与条件保存，其余八项待接线验收。
// 适配配置是控制面事实，不能把内部目录的目标联调状态改成「通过」。
var contractManagedAdapters = []string{
	"listWorkflowDefinitions", "getWorkflowDraft", "replaceWorkflowDraft",
}

// 首期禁用入口只保留目录条目，开关保持 false，不注册、不授权、不留旁路。
// 开关声明行必须与目标 OpenAPI 中在线下架操作下的取值一致。
const (
	firstPhaseFlagKey   = "x-workflow-first-phase-enabled"
	firstPhaseFlagOff   = "x-workflow-first-phase-enabled: false"
	firstPhaseOperation = "deprecateWorkflowComponentVersion"
	firstPhaseSuffix    = "/deprecations"
)

// contractEntries 前 11 项为 W1 基线，后 21 项为目标增量，对齐主分册 §0 表。
// 每项注释只写设计边界与失败语义，不把设计定稿写成已联调或已启用。
var contractEntries = []contractEntry{
	// W1 11 项也存在于 W1 OpenAPI，但目标联调仍全部待验收。
	// createWorkflowDefinition：原子建草稿与回执；请求体身份字段一律拒绝。
	{"POST", defs, "createWorkflowDefinition", designApproved, targetPending, candidateW1, true},
	// listWorkflowDefinitions：只列元数据，不接受未列出的查询参数。
	{"GET", defs, "listWorkflowDefinitions", designApproved, targetPending, candidateW1, true},
	// getWorkflowDefinition：元数据响应不带草稿强标签。
	{"GET", def, "getWorkflowDefinition", designApproved, targetPending, candidateW1, true},
	// getWorkflowDraft：成功读取后才附加当前草稿 ETag。
	{"GET", def + "/draft", "getWorkflowDraft", designApproved, targetPending, candidateW1, true},
	// replaceWorkflowDraft：条件保存，缺 If-Match 用 400002。
	{"PUT", def + "/draft", "replaceWorkflowDraft", designApproved, targetPending, candidateW1, true},
	// validateWorkflowDraft：只读诊断，不写版本也不作封存凭据。
	{"POST", def + "/validations", "validateWorkflowDraft",
		designApproved, targetPending, candidateW1, true},
	// createWorkflowVersion：封存须独立复核与强标签匹配。
	{"POST", vers, "createWorkflowVersion", designApproved, targetPending, candidateW1, true},
	// listWorkflowVersions：只按确切父流程与用途筛选。
	{"GET", vers, "listWorkflowVersions", designApproved, targetPending, candidateW1, true},
	// getWorkflowVersion：精确版本读取，跨域受众单独验权。
	{"GET", ver, "getWorkflowVersion", designApproved, targetPending, candidateW1, true},
	// submitWorkflowPublication：只登记发布意图，不代替审批或生效。
	{"POST", ver + "/publications", "submitWorkflowPublication",
		designApproved, targetPending, candidateW1, true},
	// getWorkflowDefinitionOperation：查当前回执，不回放初始受理。
	{"GET", ops + "/{operation_id}", "getWorkflowDefinitionOperation",
		designApproved, targetPending, candidateW1, true},
	// 目标增量 21 项：候选默认关闭，缺窄端口或授权链时不注册可用路由。
	// listWorkflowComponents：目录分页绑定修订，漂移须从第一页重读。
	{"GET", comps, "listWorkflowComponents",
		designApproved, targetPending, candidateIncrement, false},
	// getWorkflowComponentVersion：按 type 与 node_version 精确读取。
	{"GET", comp, "getWorkflowComponentVersion",
		designApproved, targetPending, candidateIncrement, false},
	// registerWorkflowComponentVersion：登记即发布，只接受专用维护身份。
	{"PUT", comp, "registerWorkflowComponentVersion",
		designApproved, targetPending, candidateIncrement, false},
	// getWorkflowComponentAvailability：可用性四项结果逐项吻合。
	{"GET", comp + "/availability", "getWorkflowComponentAvailability",
		designApproved, targetPending, candidateIncrement, false},
	// deprecateWorkflowComponentVersion：首期禁用，不注册、不授权。
	{"POST", comp + firstPhaseSuffix, firstPhaseOperation,
		designLater, targetNotApplicable, candidateFirstPhase, false},
	// ensurePersonalWorkflowSpace：同键重放不产生第二空间。
	{"PUT", spaces + "/personal", "ensurePersonalWorkflowSpace",
		designApproved, targetPending, candidateIncrement, false},
	// listWorkflowSpaces：按修订排序并逐页判权。
	{"GET", spaces, "listWorkflowSpaces",
		designApproved, targetPending, candidateIncrement, false},
	// createWorkflowSpace：共享空间与成员变更用空间标签。
	{"POST", spaces, "createWorkflowSpace",
		designApproved, targetPending, candidateIncrement, false},
	// getWorkflowSpace：对象不可见时隐藏，不回显权威错误。
	{"GET", space, "getWorkflowSpace", designApproved, targetPending, candidateIncrement, false},
	// updateWorkflowSpace：强标签绑定空间对象与当前修订。
	{"PATCH", space, "updateWorkflowSpace",
		designApproved, targetPending, candidateIncrement, false},
	// archiveWorkflowSpace：持久阻断下按工作流 ID 升序核对。
	{"POST", space + "/archives", "archiveWorkflowSpace",
		designApproved, targetPending, candidateIncrement, false},
	// listWorkflowSpaceMembers：游标绑定成员修订，不接受截断清单。
	{"GET", members, "listWorkflowSpaceMembers",
		designApproved, targetPending, candidateIncrement, false},
	// addWorkflowSpaceMember：个人空间加成员被拒，角色模板受限。
	{"POST", members, "addWorkflowSpaceMember",
		designApproved, targetPending, candidateIncrement, false},
	// updateWorkflowSpaceMemberRole：成员强 ETag 写并推进空间修订。
	{"PATCH", member, "updateWorkflowSpaceMemberRole",
		designApproved, targetPending, candidateIncrement, false},
	// removeWorkflowSpaceMember：最后管理员保护，撤销需在线验权。
	{"DELETE", member, "removeWorkflowSpaceMember",
		designApproved, targetPending, candidateIncrement, false},
	// leaveWorkflowSpace：退出后重放仅在仍有权时返回原结果。
	{"POST", space + "/departures", "leaveWorkflowSpace",
		designApproved, targetPending, candidateIncrement, false},
	// transferWorkflowToSharedSpace：迁入按原 ID 改归属，不复制草稿。
	{"POST", def + "/space-transfers", "transferWorkflowToSharedSpace",
		designApproved, targetPending, candidateIncrement, false},
	// archiveWorkflowDefinition：由发布域停用生效绑定后返回原回执。
	{"POST", def + "/archives", "archiveWorkflowDefinition",
		designApproved, targetPending, candidateIncrement, false},
	// projectWorkflowDebugScope：调试投影只接受任务中心专用身份。
	{"POST", ver + "/debug-projections", "projectWorkflowDebugScope",
		designApproved, targetPending, candidateIncrement, false},
	// updateWorkflowDebugAdmission：OPEN/CLOSED 按同准入 ID 核对证据。
	{"PUT", def + "/debug-admissions/{admission_id}", "updateWorkflowDebugAdmission",
		designApproved, targetPending, candidateIncrement, false},
	// updateWorkflowPublicationAdmission：门禁坐标约束，不合成成功状态。
	{"PUT", def + "/publication-admissions/{admission_id}", "updateWorkflowPublicationAdmission",
		designApproved, targetPending, candidateIncrement, false},
}

// 以下查询函数只读目录，不触发路由注册、授权链装配或目标客户端生成。
// contractCatalog 返回目录副本，避免调用方改写状态标注或候选开关。
func contractCatalog() []contractEntry {
	return append([]contractEntry(nil), contractEntries...)
}

// contractEntryByID 精确查操作标识；重复或缺失标识由目录断言检出。
func contractEntryByID(id string) (contractEntry, bool) {
	for _, e := range contractEntries {
		if e.operationID == id {
			return e, true
		}
	}
	return contractEntry{}, false
}

// contractW1 判定是否属于 W1 基线；公开白名单标识不参与本判定。
func contractW1(id string) bool {
	e, ok := contractEntryByID(id)
	return ok && e.w1
}

// contractTargetOnly 判定目标增量；用于拒绝把 W1 线规套到目标入口。
func contractTargetOnly(id string) bool {
	e, ok := contractEntryByID(id)
	return ok && !e.w1
}

// contractFirstPhaseDisabled 只认目录中的在线下架一项，不按路径片段猜测。
func contractFirstPhaseDisabled(id string) bool {
	e, ok := contractEntryByID(id)
	return ok && e.candidate == candidateFirstPhase && e.target == targetNotApplicable
}

// contractManagedAdapter 仅说明控制面受管适配覆盖，不是内部接线状态。
func contractManagedAdapter(id string) bool {
	for _, adapter := range contractManagedAdapters {
		if adapter == id {
			return true
		}
	}
	return false
}

// contractPublicOperation 判定控制面 §42A 的公开白名单标识。
func contractPublicOperation(id string) bool {
	for _, public := range contractPublicW1 {
		if public == id {
			return true
		}
	}
	return false
}
