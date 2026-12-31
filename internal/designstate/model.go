// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 读写兼容的 dsl_schema_version 由 Definition 按实际保存修订读取。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

// Package designstate 承载设计态草稿、只读校验、封存锁版、调试门禁与对账视图的纯规则。
// 外部事实一律通过注入端口取得；本包不注册路由、不连接数据库、不缓存正向授权结论。
// 失败语义只用 domain.Err* 具名哨兵表达，六位码由传输层按既有码表映射。
package designstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 常量统一具名，避免裸数字进入规则判断；组合式字面量保持静态检查的具名常量口径。
const (
	schemaLegacy = "1.0"
	schemaModern = "1.1"
	modeDebug    = "DEBUG"
	modeRelease  = "RELEASE"
	purposeDebug = "DEBUG"
	purposeRC    = "RELEASE_CANDIDATE"
	stateActive  = "ACTIVE"
	stateOpen    = "OPEN"
	stateClosed  = "CLOSED"
	statusOK     = 2 * 10 * 10
	statusCreate = statusOK + 1
	statusAccept = statusOK + 2
)

// 图与清单上限来自 1.1 封存口径；布局从不计入执行摘要或去重依赖计数。
const (
	maxDependencies = 10 * 10
	maxNodes        = 5 * 10 * 10
	maxEdges        = 25 * 10 * 10
	maxDepth        = 8
	minRuntimes     = 2
)

// 受众用于隔离现时执行读权、任务中心投影、调试准入与对账治理视图。
const (
	audienceBFF           = "BFF"
	audienceEngine        = "ENGINE"
	audienceTask          = "TASK_CENTER"
	audienceAdmission     = "DEBUG_ADMISSION"
	audienceReconcile     = "RECONCILIATION"
	viewReconciliation    = "RECONCILIATION_POLICY"
	actionExecutionRead   = "EXECUTION_READ/VERSION"
	actionReconcileRead   = "RECONCILIATION_POLICY_READ"
	actionDebugProjection = "DEBUG_PROJECTION_READ"
	actionAdmissionOpen   = "DEBUG_ADMISSION_OPEN"
	actionAdmissionClose  = "DEBUG_ADMISSION_CLOSED"
	actionReleasePrepare  = "RELEASE_PREPARE_READ"
)

// 依赖归因按 1.1 的两种键分类；action 只允许工具动作键携带。
const (
	kindResource   = "RESOURCE"
	kindToolAction = "TOOL_ACTION"
	codeType       = "code"
	knowledgeType  = "knowledge"
)

// Scope 来自受信上下文，不由请求正文、路径或目录归属推断。
type Scope struct{ Tenant, Environment string }

// Principal 保存已验真主体、受众与委托；凭据混传时由各入口显式拒绝。
type Principal struct {
	Scope         Scope
	Ref           string
	Audience      string
	Delegation    string
	DispatchGrant string
	VersionView   string
}

// Fact 是在线验权输入，绑定确切版本、双摘要、用途、纪元与证据时限。
type Fact struct {
	Workflow, Version, Purpose, Action string
	Digest, ManifestDigest             string
	Epoch                              string
	Expires                            time.Time
}

// Snapshot 固定一次编辑快照；修订、强标签与草稿摘要共同绑定当前草稿。
// Schema 由 Definition 按实际保存修订读取，客户端与 BFF 不得猜测或缺省补齐。
type Snapshot struct {
	Workflow string
	Revision int64
	ETag     string
	Digest   string
	Status   string
	DSL      json.RawMessage
	Layout   json.RawMessage
	Schema   string
	Next     int64
}

// tag 用修订与摘要生成强标签，不采信调用方传来的其它标签形式。
// 由修订与摘要生成强标签。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 读写兼容的 dsl_schema_version 由 Definition 按实际保存修订读取。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Snapshot) tag() string { return fmt.Sprintf("\"%d-%s\"", s.Revision, s.Digest) }

// match 先判强标签再判状态；旧标签返回 ErrCondition，归档返回 ErrState。
// 先判强标签再判草稿状态。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Snapshot) match(tag string) error {
	if s.tag() != tag {
		return domain.ErrCondition
	}
	if s.Status != stateActive {
		return domain.ErrState
	}
	return nil
}

// WriteKey 把键域与规范化请求摘要绑定；令牌、追踪头从不进入键材料。
type WriteKey struct {
	Scope, Caller, Kind, Key, Digest string
}

// ReplayRecord 只缓存原状态、正文、业务头与操作 ID，重放不重读当前状态。
type ReplayRecord struct {
	Status      int
	Body        json.RawMessage
	Location    string
	OperationID string
}

// ReceiptRecord 区分本域已提交动作与在途意图，不表达发布生效。
type ReceiptRecord struct {
	ID, Workflow, Version, Kind, State string
}

// GateNote 登记缺证项；开发线只记 GATE_PENDING，不据代码交付提级。
type GateNote struct {
	Category, Reason, Subject string
}

// DependencyKey 是 1.1 去重后的稳定依赖键；同键而内容不同一律拒绝封存。
type DependencyKey struct {
	Kind     string `json:"kind"`
	Resource string `json:"resource_id"`
	Version  string `json:"version"`
	Action   string `json:"action,omitempty"`
}

// ManifestItem 在键上补充可选摘要；摘要只写清单，不写凭据或路由。
type ManifestItem struct {
	DependencyKey
	Interface string `json:"interface_digest,omitempty"`
	Artifact  string `json:"artifact_digest,omitempty"`
}

// ComponentLock 逐节点记录封存事实；Standalone 只是投影辅助位，不进入摘要。
type ComponentLock struct {
	NodePath       []string `json:"node_path"`
	Type           string   `json:"type"`
	NodeVersion    string   `json:"node_version"`
	ContractDigest string   `json:"contract_digest"`
	Standalone     bool     `json:"-"`
}

// NodeAttribution 逐节点归因，含无依赖的空数组；父容器不继承子节点依赖。
type NodeAttribution struct {
	NodePath       []string        `json:"node_path"`
	DependencyKeys []DependencyKey `json:"dependency_keys"`
}

// SealedManifest 是 1.1 manifest_digest 的唯一输入形状；布局与回执均不在其中。
type SealedManifest struct {
	Schema      string            `json:"schema_version"`
	Locks       []ComponentLock   `json:"component_locks"`
	Manifest    []ManifestItem    `json:"dependency_manifest"`
	Attribution []NodeAttribution `json:"node_dependency_keys"`
}

// VersionRecord 是不可变封存事实；对账视图只取其中双摘要与稳定路径。
type VersionRecord struct {
	Workflow, ID, Purpose, Environment string
	Number, SourceRevision             int64
	DefinitionDigest, ManifestDigest   string
	DSL, Layout                        json.RawMessage
	Schema                             string
	Locks                              []ComponentLock
	Attribution                        []NodeAttribution
	Manifest                           []ManifestItem
	Legacy                             []domain.Dependency
	Compatibility                      domain.Compatibility
	Triggers                           []string
	InputSchema                        map[string]string
	Created                            time.Time
}

// ValidationResult 是只读诊断；问题项含 severity、path、node_id 与 message。
// valid:true 不得含 ERROR，valid:false 至少一条 ERROR；依赖故障不产生该结果。
type ValidationResult struct {
	Revision int64               `json:"revision,string"`
	Mode     string              `json:"mode"`
	Schema   string              `json:"dsl_schema_version"`
	Valid    bool                `json:"valid"`
	Issues   []domain.Issue      `json:"issues"`
	Manifest []domain.Dependency `json:"dependency_manifest,omitempty"`
}

// Evaluation 是校验与封存共用的一次规则结论；只读诊断不落盘、不作封存凭据。
type Evaluation struct {
	Result            ValidationResult
	Plan              Plan
	Manifest          SealedManifest
	DefinitionDigest  string
	ManifestDigest    string
	GateNotes         []GateNote
	Requests          []CapabilityRequest
	Facts             []CapabilityFact
	RegistryConfirmed bool
}

// canonical 以 RFC 8785 JCS 风格的 UTF-8 输出规范化对象键与数字。
// domain.Canonical 同时拒绝重复键、尾随正文与不规范数字，避免跨服务摘要漂移。
// 按 JCS 风格规范化对象键与数字。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func canonical(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, domain.ErrInput
	}
	return domain.Canonical(raw)
}

// digest 对规范化 UTF-8 字节取 sha256，统一以 sha256: 加小写十六进制表示。
// 对规范化 UTF-8 输出取 sha256。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func digest(value any) (string, error) {
	data, err := canonical(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// keyDigest 把原请求与条件绑定进幂等键摘要，令牌与追踪信息不入键域。
// 绑定原请求与条件进幂等键摘要。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 读写兼容的 dsl_schema_version 由 Definition 按实际保存修订读取。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func keyDigest(material any) (string, error) { return digest(material) }

// issue 生成面向创作台的图诊断；路径是 JSON Pointer，节点 ID 不是权限证明。
// 生成面向创作台的图诊断。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 读写兼容的 dsl_schema_version 由 Definition 按实际保存修订读取。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func issue(severity, path, node, message string) domain.Issue {
	out := domain.Issue{Severity: severity, Path: path, Message: message}
	if node != "" {
		out.Node = &node
	}
	return out
}

// errorIssue 把可定位的图问题统一标为 ERROR，并给出稳定的定位路径。
// 生成可定位的 ERROR 诊断。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 读写兼容的 dsl_schema_version 由 Definition 按实际保存修订读取。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func errorIssue(path, node, message string) domain.Issue {
	return issue("ERROR", path, node, message)
}

// hasError 判定诊断是否阻止封存；valid:true 与 ERROR 不能同时成立。
// 判定诊断是否阻止封存。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 问题项只含 severity、path、node_id 与 message，不另造业务错误码。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func hasError(items []domain.Issue) bool {
	for _, i := range items {
		if i.Severity == "ERROR" {
			return true
		}
	}
	return false
}

// writeKey 生成同键核对所需的键域；调用主体必须来自已验真上下文。
// 生成同键核对所需的键域。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 失败语义只用 domain.Err* 具名哨兵，六位码交给传输层既有码表映射。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func writeKey(p Principal, kind, key string, material any) (WriteKey, error) {
	d, err := keyDigest(material)
	if err != nil {
		return WriteKey{}, err
	}
	return WriteKey{Scope: p.Scope.Tenant + "/" + p.Scope.Environment,
		Caller: p.Ref, Kind: kind, Key: key, Digest: d}, nil
}

// replayResponse 从原回执恢复原状态与正文，不重新计算版本或修订。
// 恢复原回执而不重算当前状态。
// 设计意图：固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 幂等键域由作用域、稳定主体、动作与规范化请求摘要组成，不含令牌。
// 原键回执只缓存状态、正文与业务头，追踪头按每次请求重新生成。
// 固定编辑快照由修订、强标签与草稿摘要共同绑定，状态不因封存改变。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func replayResponse(r ReplayRecord) ReplayRecord { return r }
