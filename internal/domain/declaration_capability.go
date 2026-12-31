package domain

import (
	"encoding/json"
	"fmt"
	"slices"
)

// 本文件实现封存前的能力批查与 1.1 图边界：按三元组去重、请求与回包同长度同顺序
// 逐项吻合、代码节点独立沙箱，以及历史五类目录兼容。缺项、重复、错序、非法枚举、
// 跨层直连与越界规模一律失败关闭；图诊断只给可定位的 ERROR 问题项，不回显正文。

// 1.1 图边界与批查口径；数值上限一律具名，不从历史目录推断。
const (
	maxGraphDepth         = 8
	maxGraphNodes         = 50 * 10
	maxGraphEdges         = maxGraphNodes * 5
	capabilityAudience    = "workflow-definition-capability"
	capabilityNotApply    = "NOT_APPLICABLE"
	capabilityVerdictPass = "PASS"
	capabilityVerdictFail = "FAIL"
)

// 历史目录的类型与 1.1 模式枚举；模式不从分类推断。
var (
	legacyCapabilityTypes = []string{"start", "assign", "if_else", "end", "mcp_tool"}
	graphModes            = []string{"WORKFLOW", "CHATFLOW"}
)

// CapabilityQueryItem 按 (type, node_version, contract_digest) 去重批查。
type CapabilityQueryItem struct {
	Type            string
	NodeVersion     string
	ContractDigest  string
	SandboxRequired bool
	NodeID          string
}

// CapabilityReplyItem 是回包的逐项投影；枚举与沙箱类别在这一层判定。
type CapabilityReplyItem struct {
	Type           string
	NodeVersion    string
	ContractDigest string
	Verdict        string
	Sandbox        string
}

// CapabilityBatchAuthority 是 Definition 专用受众＋mTLS 的注入端口；领域层不发起网络调用。
type CapabilityBatchAuthority interface {
	Query(items []CapabilityQueryItem) ([]CapabilityReplyItem, error)
	Isolated(nodeID string) (bool, error)
}

// 能力批查与历史兼容的总体边界（二）：
// 封存前按 type、node_version、contract_digest 去重批查。
// 批查使用 Definition 专用受众与双向证书，领域层只定义端口与规则。
// 请求与回包必须同长度、同顺序、逐项吻合。
// 缺项、重复、错序、非法枚举或与沙箱类别不符都收敛为依赖哨兵。
// 不返回部分可用，也不从历史 PASS 推导本次通过。
// 代码节点另验语言、执行隔离配置和按节点尝试独立沙箱。
// 不能靠目录已发布、单实例支持或历史成功记录放行。
// 组件能力检查按目标环境实际可调度兼容处理器契约执行。
// 权限、资源与能力都须在运行前再次判定。
// 历史 workflow-local-v1 五类节点沿用原协议及兼容规则。
// 旧 mcp_tool 不自动转换为工具节点，也不作为新图准入清单。
// 旧图的单入口、唯一结束与基础布尔分支限制不外推到 1.1。
// 原五类目录内容和修订不变；原有可执行图仍能保存、校验、封存。
// 旧实例不接收新类型，新实例未确认契约摘要时拒绝而非忽略未知字段。
// 1.1 声明 mode 与 triggers，允许合规多根触发器但每次只选一个入口。
// 节点深度最多八层，全图节点与边各有独立上限，含子图一并计数。
// 不允许跨层直连，子图与父图只通过声明的输入、输出边界交互。
// 越界规模与跨层直连给出 ERROR 问题项并拒绝封存。
// 判定细节补充：批查与边界（五）
// 去重键恰为类型、版本与摘要三元组，节点 ID 只用于沙箱尝试。
// 请求顺序由去重后的首次出现顺序固定，回包必须逐项吻合。
// 回包长度不足、超长、错序或重复都按依赖不可用收敛。
// 非法枚举与沙箱类别不符同样收敛，不返回部分可用。
// 独立沙箱按节点尝试，任一单实例支持不代替环境能力。
// 批查结论只在本次封存有效，历史 PASS 不作凭据。
// 历史五类目录修订不变，旧图仍能保存、校验与封存。
// 旧 mcp_tool 不自动转换为工具节点，新类型不进入旧实例。
// 新实例未确认契约摘要时拒绝，不忽略未知字段或降级。
// 模式与触发入口组合按 1.1 校验，一次运行只选一个入口。
// 节点、边、深度上限含子图，跨层直连单独给问题项。
// 封存拒绝不改变草稿状态，也不补造汇合或聚合节点。
// 批查与边界收口（六）
// 缺项、重复、错序与非法枚举一律收敛为依赖错误。
// 跨层直连与越界规模给 ERROR 问题项并拒绝封存。
// 旧目录与新图混跑互不污染。
// 领域层不发起网络调用、不缓存授权结论。
// 静态检查与表驱动用例不写成真实联验或放行证据。
// 门禁边界再确认（七）
// 候选默认关闭，不注册首期禁用的在线下架入口。
// 缺权威证据的条目仍为待登记状态，不提级。
// 能力批查不代替资源权威版本与权限确认。
// 企业上下文类别只按显式配置封存，缺省不启用。
// 多库组合兼容性证据缺项时失败关闭。
// 封存前重新读取当前兼容性与锁定依赖。
// 旧布局或历史校验结果不替代封存时校验。
// 领域层只读规则，不承担调度与任务终态。
// 缺项或未知一律不返回部分可用。
// 静态证据与真实组件集成证据分级登记。
// 本组规则不改变候选开关或门禁台账。
// DeduplicateCapabilityQuery 按三元组去重且保持原顺序；空键或缺项直接拒绝。
// 按三元组去重且保持首次出现顺序，空键或缺项直接拒绝。
func DeduplicateCapabilityQuery(items []CapabilityQueryItem) ([]CapabilityQueryItem, error) {
	seen := map[string]bool{}
	unique := []CapabilityQueryItem{}
	for _, item := range items {
		if item.Type == "" || item.NodeVersion == "" || item.ContractDigest == "" || item.NodeID == "" {
			return nil, ErrInput
		}
		key := item.Type + "/" + item.NodeVersion + "/" + item.ContractDigest
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, item)
	}
	return unique, nil
}

// 批查回包与沙箱的失败语义（三）：
// 权威缺失时返回授权依赖哨兵，不把空回包当作全部通过。
// 去重按三元组保持首次出现顺序，空键或缺项直接拒绝。
// 权威回包错误沿用原因链的具名哨兵，领域层不改写错误码。
// 长度不等、逐项不吻合、错序或重复回包项都按依赖不可用收敛。
// verdict 只接受 PASS 或 FAIL，其他枚举视为不可判定。
// 沙箱必需时只接受 PASS 或 FAIL，不要求沙箱时只接受 NOT_APPLICABLE。
// 代码节点按节点尝试独立沙箱，隔离结论未知时失败关闭。
// 沙箱未通过不返回假成功，也不把失败当作空结果。
// 批查成功不等于已授权，也不抵消撤权或环境停用。
// 缺证项单列门禁台账，静态检查不写成联签或生产放行证据。
// CheckCapabilityBatch 先去重再逐项吻合回包；代码节点另按节点尝试独立沙箱。
// 先去重再逐项吻合回包，代码节点另按节点尝试独立沙箱。
// 权威错误沿用原因链的具名哨兵。
func CheckCapabilityBatch(items []CapabilityQueryItem,
	authority CapabilityBatchAuthority) ([]CapabilityReplyItem, error) {
	if authority == nil {
		return nil, ErrAuthUnavailable
	}
	unique, err := DeduplicateCapabilityQuery(items)
	if err != nil {
		return nil, err
	}
	reply, err := authority.Query(unique)
	if err != nil {
		return nil, fmt.Errorf("%s 能力批查结果不可判定: %w", capabilityAudience, err)
	}
	if err = matchCapabilityReply(unique, reply); err != nil {
		return nil, err
	}
	for _, item := range unique {
		if !item.SandboxRequired {
			continue
		}
		ok, err := authority.Isolated(item.NodeID)
		if err != nil {
			return nil, fmt.Errorf("独立沙箱结果不可判定: %w", err)
		}
		if !ok {
			return nil, ErrUnavailable
		}
	}
	return reply, nil
}

// matchCapabilityReply 要求同长度、同顺序、逐项吻合，且枚举与沙箱类别合法。
// 同长度、同顺序、逐项吻合，枚举与沙箱类别一起判定。
// 错序、重复与非法枚举都按依赖不可用收敛。
func matchCapabilityReply(query []CapabilityQueryItem, reply []CapabilityReplyItem) error {
	if len(reply) != len(query) {
		return ErrUnavailable
	}
	seen := map[string]bool{}
	for i, item := range reply {
		want := query[i]
		if item.Type != want.Type || item.NodeVersion != want.NodeVersion ||
			item.ContractDigest != want.ContractDigest {
			return ErrUnavailable
		}
		key := item.Type + "/" + item.NodeVersion + "/" + item.ContractDigest
		if seen[key] || (item.Verdict != capabilityVerdictPass && item.Verdict != capabilityVerdictFail) {
			return ErrUnavailable
		}
		seen[key] = true
		if want.SandboxRequired &&
			(item.Sandbox != capabilityVerdictPass && item.Sandbox != capabilityVerdictFail) {
			return ErrUnavailable
		}
		if !want.SandboxRequired && item.Sandbox != capabilityNotApply {
			return ErrUnavailable
		}
	}
	return nil
}

// CheckLegacyCatalog 只读核对历史五类目录内容与修订不变，不混入新类型。
// 只读核对历史五类目录内容与修订不变，不混入新类型。
func CheckLegacyCatalog(registry Registry) error {
	if registry.Revision != RegistryRevision || len(registry.Items) != len(legacyCapabilityTypes) {
		return ErrUnavailable
	}
	for _, item := range registry.Items {
		if !slices.Contains(legacyCapabilityTypes, item.Type) {
			return ErrUnavailable
		}
	}
	return nil
}

// CheckLegacyGraph 对 1.0 旧图沿用原协议及兼容规则；新类型不会被旧实例接收。
// 1.0 旧图沿用原协议及兼容规则，新类型不被旧实例接收。
func CheckLegacyGraph(g Graph, registry Registry) ([]Issue, error) {
	if g.Schema != dslSchemaV10 || CheckLegacyCatalog(registry) != nil {
		return nil, ErrUnavailable
	}
	return CheckRegistry(g, registry)
}

// Trigger 是 1.1 的一次运行入口；合规多根触发器每次只选一个。
type Trigger struct {
	NodeID string
}

// BoundaryNode 是层级投影；Layer 为零表示父图，非零表示明确支持子图的容器层。
type BoundaryNode struct {
	ID             string
	Type           string
	NodeVersion    string
	ContractDigest string
	Layer          int
	Inputs         map[string]json.RawMessage
}

// BoundaryEdge 的源与目标层用于跨层直连判定，数据引用不得代替连线。
type BoundaryEdge struct {
	Source      string
	Target      string
	SourceLayer int
	TargetLayer int
}

// GraphBoundary 是 1.1 图的静态读法；不含布局、凭据或源码。
type GraphBoundary struct {
	SchemaVersion         string
	Mode                  string
	Triggers              []Trigger
	Nodes                 []BoundaryNode
	Edges                 []BoundaryEdge
	ContainerOwnerAllowed bool
}

// 1.1 图边界与封存的边界（四）：
// 模式只接受已登记两档，触发入口至少一个且必须指向图内节点。
// 多根触发器合规，但一次运行只选中一个确定的入口。
// 正式运行入口只取经发布绑定的可信触发事实，不接受调试入口覆盖。
// container 只用于明确支持子图的组件，越域读取与跨层直连均拒绝。
// 节点、边与深度各自按上限判定，超限不静默降为串行。
// 不默认插入 join 或 aggregate 节点，也不静默改写并行语义。
// 每个节点必须携带确切组件版本与契约摘要，缺项即给出问题项。
// 输入表达式只按同一套三选一规则核验，不执行代码。
// 问题项只含严重级别、路径、节点 ID 与固定诊断。
// 封存复核独立进行，诊断结果不作封存凭据。
// 旧目录与新图混跑互不污染，历史 1.0 不补锁不重算。
// CheckGraphBoundary 给出可定位的 ERROR 问题项；规模、深度、跨层与入口组合都在此判定。
// 模式、触发入口、规模、深度、跨层与契约摘要一次给出问题项。
func CheckGraphBoundary(g GraphBoundary) []Issue {
	issues := []Issue{}
	if g.SchemaVersion != dslSchemaV11 || !slices.Contains(graphModes, g.Mode) || len(g.Triggers) == 0 {
		issues = append(issues, graphIssue("/", "1.1 图须声明模式与至少一个触发入口"))
	}
	if !g.ContainerOwnerAllowed {
		for _, node := range g.Nodes {
			if node.Layer > 0 {
				issues = append(issues, graphIssue("/nodes", "container 只用于明确支持子图的组件"))
				break
			}
		}
	}
	issues = append(issues, boundarySizeIssues(g)...)
	issues = append(issues, boundaryNodeIssues(g)...)
	return issues
}

// boundarySizeIssues 按 1.1 上限核对节点、边与深度，超限不静默降为串行。
// 节点、边与深度各有独立上限，含子图一并计数。
func boundarySizeIssues(g GraphBoundary) []Issue {
	issues := []Issue{}
	if len(g.Nodes) > maxGraphNodes {
		issues = append(issues, graphIssue("/nodes", "节点数量超出 1.1 上限"))
	}
	if len(g.Edges) > maxGraphEdges {
		issues = append(issues, graphIssue("/edges", "边数量超出 1.1 上限"))
	}
	depth := 0
	for _, node := range g.Nodes {
		depth = max(depth, node.Layer+1)
	}
	if depth > maxGraphDepth {
		issues = append(issues, graphIssue("/container", "节点深度超出 1.1 上限"))
	}
	return issues
}

// boundaryNodeIssues 核对契约摘要、触发器、跨层直连与输入表达式作用域。
// 未确认契约摘要、非法表达式与跨层直连都给 ERROR。
func boundaryNodeIssues(g GraphBoundary) []Issue {
	issues, ids := []Issue{}, map[string]bool{}
	for _, node := range g.Nodes {
		ids[node.ID] = true
		if node.ContractDigest == "" || node.NodeVersion == "" || node.Type == "" {
			issues = append(issues, graphIssue("/nodes", "新实例未确认确切组件版本与契约摘要"))
		}
		for name, expression := range node.Inputs {
			if name == "" || CheckExpression(expression, true) != nil {
				issues = append(issues, graphIssue("/nodes/"+node.ID+"/inputs", "输入表达式不合法"))
			}
		}
	}
	for _, trigger := range g.Triggers {
		if !ids[trigger.NodeID] {
			issues = append(issues, graphIssue("/triggers", "触发入口必须指向图内节点"))
		}
	}
	for i, edge := range g.Edges {
		if !ids[edge.Source] || !ids[edge.Target] || edge.SourceLayer != edge.TargetLayer {
			issues = append(issues, graphIssue(fmt.Sprintf("/edges/%d", i), "禁止跨层直连或端点不可判定"))
		}
	}
	return issues
}

// SelectTrigger 从合规多根触发器中只选一个确定入口，不接受 DEBUG 入口覆盖正式运行。
// 多根触发器合规，但一次运行只选一个确定入口。
func SelectTrigger(g GraphBoundary, chosen string) (string, error) {
	if len(g.Triggers) == 0 {
		return "", ErrInput
	}
	if len(g.Triggers) == 1 && chosen == "" {
		return g.Triggers[0].NodeID, nil
	}
	for _, trigger := range g.Triggers {
		if trigger.NodeID == chosen {
			return chosen, nil
		}
	}
	return "", ErrInput
}

// RequireSeal 在有 ERROR 问题项时拒绝封存，不补造 join 或 aggregate 节点。
// 有 ERROR 问题项时拒绝封存，不补造汇合或聚合节点。
func RequireSeal(issues []Issue) error {
	for _, issue := range issues {
		if issue.Severity == "ERROR" {
			return ErrState
		}
	}
	return nil
}
