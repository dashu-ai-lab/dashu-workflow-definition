package transport

import "github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

// 写操作顺序固定为「当前验权 → 原键核对 → 新写当前强 ETag」。
// 原键重放在验权通过后先返回原回执，不因他人推进标签改写为 412001。
// 顺序不受请求头、正文或调用方自报主体影响，未知结果只按原键查证。
const (
	orderAuthorize = "当前验权"
	orderReplay    = "原键核对"
	orderETag      = "新写当前强 ETag"
)

var contractWriteOrder = []string{orderAuthorize, orderReplay, orderETag}

// 幂等键域由租户、环境、稳定业务调用方与操作类型构成；员工代办取
// 原员工稳定主体与代理服务稳定主体的组合，不同员工同键也隔离。
// 令牌、追踪头、短期委托、会话和实例标识一律不进入键域。
// 摘要覆盖目标路径、条件与规范化请求，不含变化的令牌和追踪头。
// 键保留须覆盖最长重试与追账窗口，未决发布与未核对键不得按 TTL 清除。
// 同键同摘要返回原状态、正文及业务响应头，同键异参返回 409002。
// 提交结果未知时不换键重做、不重复推进修订、不伪造成功。
const (
	keyKindCreate  = "CREATE"
	keyKindSave    = "SAVE"
	keyKindSeal    = "SEAL"
	keyKindPublish = "PUBLISH"
)

// 标签资源类型分用：保存／封存／迁入／工作流归档用草稿标签，
// 空间与成员变更、空间归档用空间标签，不跨类型或对象 ID 复用。
const (
	tagKindDraft = "DRAFT"
	tagKindSpace = "SPACE"
)

// 草稿标签清单与空间标签清单互斥，测试逐项核对不出现重叠。
// 未列入清单的操作不得凭格式正确的强标签跨类型写入。
var contractDraftTagOperations = []string{
	"replaceWorkflowDraft", "createWorkflowVersion",
	"transferWorkflowToSharedSpace", "archiveWorkflowDefinition",
}

var contractSpaceTagOperations = []string{
	"updateWorkflowSpace", "archiveWorkflowSpace", "addWorkflowSpaceMember",
	"updateWorkflowSpaceMemberRole", "removeWorkflowSpaceMember", "leaveWorkflowSpace",
}

// contractKeyDomain 用受控事实求键域摘要，换令牌或重启同一代理服务不改键域。
// 摘要不持久化令牌，也不把请求头里的自报主体当作稳定业务调用方。
func contractKeyDomain(scope domain.Scope, employee, service, kind string) string {
	return domain.Digest([]string{scope.Tenant, scope.Environment, employee, service, kind})
}

// contractRequestDigest 只覆盖路径、条件与规范化正文，供同键同参／异参对照。
func contractRequestDigest(path, condition string, body any) string {
	return domain.Digest([]any{path, condition, body})
}

// contractTagBinding 绑定服务端确定的资源类型、对象 ID 与当前修订。
// 只比较修订号不够：类型或对象 ID 变化必须产生不同绑定。
func contractTagBinding(kind, objectID, revision string) string {
	return domain.Digest([]string{kind, objectID, revision})
}

// contractTagKind 判定操作适用的标签种类；未登记操作返回空串，不默认草稿标签。
func contractTagKind(operationID string) string {
	for _, id := range contractDraftTagOperations {
		if id == operationID {
			return tagKindDraft
		}
	}
	for _, id := range contractSpaceTagOperations {
		if id == operationID {
			return tagKindSpace
		}
	}
	return ""
}

// 弱标签、通配符、标签列表在条件头解析阶段即按 400003 拒绝。
// 缺失条件头按 400002 分档，二者都不得进入业务写入。
// contractTagAllowed 阻止草稿标签与空间标签互相复用；格式正确但不匹配才 412001。
func contractTagAllowed(kind, operationID string) bool {
	return kind != "" && kind == contractTagKind(operationID)
}
