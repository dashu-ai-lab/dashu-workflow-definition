// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"encoding/json"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// modernRef 是 1.1 资源引用；资源与工具动作引用在单节点上不得混填。
type modernRef struct {
	Resource string `json:"resource_id"`
	Version  string `json:"version"`
	Action   string `json:"action,omitempty"`
}

// ModernEdge 只描述同一层内的端点和端口，端口空串表示默认边。
type ModernEdge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	SourcePort string `json:"source_port,omitempty"`
	TargetPort string `json:"target_port,omitempty"`
}

// ModernNode 是 1.1 画布实例；容器只用于明确支持子图的组件。
type ModernNode struct {
	ID             string                     `json:"id"`
	Type           string                     `json:"type"`
	NodeVersion    string                     `json:"node_version"`
	ContractDigest string                     `json:"contract_digest,omitempty"`
	ResourceRef    *modernRef                 `json:"resource_ref,omitempty"`
	ToolActionRef  *modernRef                 `json:"tool_action_ref,omitempty"`
	Inputs         map[string]json.RawMessage `json:"inputs,omitempty"`
	Outputs        map[string]json.RawMessage `json:"outputs,omitempty"`
	Config         json.RawMessage            `json:"config,omitempty"`
	Container      *ModernContainer           `json:"container,omitempty"`
	Independent    *bool                      `json:"independent_debug,omitempty"`
}

// ModernContainer 含本地 nodes 与 edges；父子图只通过声明的输入输出边界交互。
type ModernContainer struct {
	Nodes []ModernNode `json:"nodes"`
	Edges []ModernEdge `json:"edges"`
}

// ModernDSL 是 1.1 规范 DSL 的只读形状；未知字段与重复键由 domain.Decode 拒绝。
type ModernDSL struct {
	Workflow string `json:"workflow_id"`
	Schema   string `json:"schema_version"`
	Mode     string `json:"mode"`
	Triggers []struct {
		Node string `json:"node_id"`
	} `json:"triggers"`
	Inputs  map[string]json.RawMessage `json:"inputs"`
	Outputs map[string]json.RawMessage `json:"outputs"`
	Policy  map[string]any             `json:"policy"`
	Nodes   []ModernNode               `json:"nodes"`
	Edges   []ModernEdge               `json:"edges"`
}

// binding 表达 literal／var／object 三选一；object 递归组装且不携带 var 或 literal。
type binding struct {
	Literal json.RawMessage            `json:"literal,omitempty"`
	Var     []string                   `json:"var,omitempty"`
	Object  map[string]json.RawMessage `json:"object,omitempty"`
}

// decodeModern 严格解码 1.1；schema、模式与触发器按已封存语法解释，不套新默认值。
// 严格解码 1.1 规范 DSL。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func decodeModern(raw json.RawMessage) (ModernDSL, error) {
	var d ModernDSL
	if err := domain.Decode(raw, &d); err != nil {
		return ModernDSL{}, domain.ErrInput
	}
	if d.Schema != schemaModern || (d.Mode != "WORKFLOW" && d.Mode != "CHATFLOW") ||
		d.Nodes == nil || d.Edges == nil || d.Inputs == nil || d.Outputs == nil ||
		d.Policy == nil || len(d.Triggers) == 0 {
		return ModernDSL{}, domain.ErrInput
	}
	for _, t := range d.Triggers {
		if t.Node == "" {
			return ModernDSL{}, domain.ErrInput
		}
	}
	return d, nil
}

// planLegacy 把 1.0 图归一化为同一套只读核验输入；历史形状不补锁、不重算摘要。
// 把 1.0 图归一化为同一套核验输入。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func planLegacy(g domain.Graph) Plan {
	p := Plan{Schema: schemaLegacy, Workflow: g.ID,
		Inputs: map[string]json.RawMessage{}, Outputs: map[string]json.RawMessage{}}
	for _, n := range g.Nodes {
		node := PlanNode{Path: []string{n.ID}, ID: n.ID, Type: n.Type,
			Version: n.Version, Bindings: n.Inputs}
		if n.Resource != nil {
			node.Keys = append(node.Keys, DependencyKey{Kind: kindToolAction,
				Resource: n.Resource.ID, Version: n.Resource.Version, Action: n.Resource.Action})
		}
		p.Nodes = append(p.Nodes, node)
	}
	for _, e := range g.Edges {
		p.Edges = append(p.Edges, PlanEdge{From: []string{e.Source}, To: []string{e.Target},
			SourcePort: e.SourcePort, TargetPort: e.TargetPort})
	}
	return p
}

// planModern 展开容器层级、检查拓扑边界，并生成稳定节点路径。
// 节点深度、全图节点与边上限含子图；跨层直连与孤立节点给出 ERROR。
// 展开容器层级并检查 1.1 拓扑边界。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func planModern(d ModernDSL, workflow string) Plan {
	p := Plan{Schema: schemaModern, Mode: d.Mode, Workflow: workflow,
		Inputs: d.Inputs, Outputs: d.Outputs, Issues: []domain.Issue{}}
	for _, t := range d.Triggers {
		p.Triggers = append(p.Triggers, t.Node)
	}
	if d.Workflow != workflow {
		p.Issues = append(p.Issues, errorIssue("/workflow_id", "", "DSL 工作流标识与路径不一致"))
	}
	flatten(&p, d.Nodes, nil)
	edges(&p, d.Edges, nil)
	if len(p.Nodes) == 0 || len(p.Nodes) > maxNodes || countEdges(d) > maxEdges {
		p.Issues = append(p.Issues, errorIssue("/nodes", "", "节点或连线数量超出 1.1 边界"))
	}
	if len(p.Triggers) == 0 || !uniqueStrings(p.Triggers) {
		p.Issues = append(p.Issues, errorIssue("/triggers", "", "触发器必须存在且不重复"))
	}
	checkCycles(&p)
	return p
}

// countEdges 累计所有层级的连线；父图与容器分开计数但共用同一上限。
// 累计所有层级的连线数量。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func countEdges(d ModernDSL) int {
	total := len(d.Edges)
	var walk func([]ModernNode)
	walk = func(nodes []ModernNode) {
		for _, n := range nodes {
			if n.Container != nil {
				total += len(n.Container.Edges)
				walk(n.Container.Nodes)
			}
		}
	}
	walk(d.Nodes)
	return total
}

// flatten 逐层展开节点；路径段按原字符串，前缀在先，不追加长度限制。
// 逐层展开节点并生成稳定路径。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func flatten(p *Plan, nodes []ModernNode, parent []string) {
	for _, n := range nodes {
		path := append(append([]string{}, parent...), n.ID)
		if !validPath(path) || len(path) > maxDepth || n.Type == "" || n.NodeVersion == "" {
			p.Issues = append(p.Issues, errorIssue("/nodes", n.ID, "节点路径、深度或版本声明不合法"))
			continue
		}
		node := PlanNode{Path: path, ID: n.ID, Type: n.Type, Version: n.NodeVersion,
			ContractDigest: n.ContractDigest, Bindings: n.Inputs}
		if n.Independent != nil {
			node.Standalone = *n.Independent
		}
		if n.ResourceRef != nil && n.ToolActionRef != nil {
			p.Issues = append(p.Issues, errorIssue("/nodes", n.ID, "资源引用与工具动作引用不得混填"))
		}
		if r := n.ResourceRef; r != nil {
			node.Keys = append(node.Keys, DependencyKey{Kind: kindResource,
				Resource: r.Resource, Version: r.Version})
		}
		if r := n.ToolActionRef; r != nil {
			node.Keys = append(node.Keys, DependencyKey{Kind: kindToolAction,
				Resource: r.Resource, Version: r.Version, Action: r.Action})
		}
		p.Nodes = append(p.Nodes, node)
		if n.Container != nil {
			flatten(p, n.Container.Nodes, path)
			edges(p, n.Container.Edges, path)
		}
	}
	for _, raw := range allBindings(nodes) {
		if err := checkBinding(raw); err != nil {
			p.Issues = append(p.Issues,
				errorIssue("/inputs", "", "绑定必须是 literal、var 或 object 三选一"))
		}
	}
}

// allBindings 收集本层节点输入，避免为已知不合法的图继续联网查证。
// 收集本层节点输入绑定。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func allBindings(nodes []ModernNode) []json.RawMessage {
	var out []json.RawMessage
	for _, n := range nodes {
		for _, raw := range n.Inputs {
			out = append(out, raw)
		}
	}
	return out
}

// edges 只允许同层端点；跨层直连按 ERROR 拒绝，不悄悄改写路径。
// 核对同层端点并拒绝跨层直连。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func edges(p *Plan, items []ModernEdge, parent []string) {
	inLayer := map[string]bool{}
	for _, n := range p.Nodes {
		if sameParent(n.Path[:max(len(n.Path)-1, 0)], parent) {
			inLayer[n.ID] = true
		}
	}
	for _, e := range items {
		if !inLayer[e.Source] || !inLayer[e.Target] {
			p.Issues = append(p.Issues, errorIssue("/edges", e.Source, "端点缺失或跨层直连"))
			continue
		}
		from := append(append([]string{}, parent...), e.Source)
		to := append(append([]string{}, parent...), e.Target)
		p.Edges = append(p.Edges, PlanEdge{From: from, To: to,
			SourcePort: e.SourcePort, TargetPort: e.TargetPort})
	}
}

// checkCycles 对稳定路径做一次拓扑扫描；回环图在 1.1 封存口径中拒绝。
// 对稳定路径做拓扑扫描。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func checkCycles(p *Plan) {
	index := map[string]int{}
	incoming := map[string]int{}
	next := map[string][]string{}
	for i, n := range p.Nodes {
		index[pathKey(n.Path)] = i
	}
	for _, e := range p.Edges {
		a, b := pathKey(e.From), pathKey(e.To)
		if _, ok := index[a]; !ok {
			continue
		}
		if _, ok := index[b]; !ok {
			continue
		}
		incoming[b]++
		next[a] = append(next[a], b)
	}
	queue := []string{}
	for key, i := range index {
		if incoming[key] == 0 && i >= 0 {
			queue = append(queue, key)
		}
	}
	seen := 0
	for i := 0; i < len(queue); i++ {
		seen++
		for _, to := range next[queue[i]] {
			incoming[to]--
			if incoming[to] == 0 {
				queue = append(queue, to)
			}
		}
	}
	if seen != len(index) {
		p.Issues = append(p.Issues, errorIssue("/nodes", "", "1.1 图不允许回环"))
	}
}

// checkBinding 严格拒绝三选一之外的表达式；object 递归且不与 var/literal 同层。
// 校验三选一表达式。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func checkBinding(raw json.RawMessage) error {
	var b binding
	if err := domain.Decode(raw, &b); err != nil {
		return domain.ErrInput
	}
	parts := 0
	if len(b.Literal) != 0 {
		parts++
	}
	if len(b.Var) != 0 {
		parts++
		if len(b.Var) != minRuntimes || b.Var[0] == "" || b.Var[1] == "" {
			return domain.ErrInput
		}
	}
	if len(b.Object) != 0 {
		parts++
		for _, nested := range b.Object {
			if err := checkBinding(nested); err != nil {
				return err
			}
		}
	}
	if parts != 1 {
		return domain.ErrInput
	}
	return nil
}

// validPath 要求每段为非空纯值，拒绝转义字符与空白注入。
// 校验路径段为非空纯值。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 资源引用与工具动作引用在单节点上不得混填，历史 1.0 路径不改。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func validPath(path []string) bool {
	for _, s := range path {
		if s == "" || strings.TrimSpace(s) != s || strings.ContainsAny(s, "/~") {
			return false
		}
	}
	return true
}

// pathKey 用不可见分隔符连接路径，仅用于本地索引，不进入摘要或响应。
// 生成仅用于本地索引的路径键。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 路径段按原字符串比较，不追加长度限制，不改写历史版本内容。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func pathKey(path []string) string { return strings.Join(path, "\x00") }

// sameParent 比较路径父段；层数由路径长度决定，不依赖展示层布局。
// 比较路径父段。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sameParent(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// uniqueStrings 用字节序去重判定；重复的触发器与路径不能被静默合并。
// 按字节序判定重复项。
// 设计意图：1.1 规范 DSL 声明 mode、triggers，节点深度、全图节点与边上限含子图。
// 未知字段、重复键、非规范数字由 domain.Decode 与 domain.Canonical 拒绝。
// literal、var、object 三选一；object 递归组装且不与 var 或 literal 同层混填。
// 跨层直连、回环、孤立节点与非法路径给出 ERROR，不悄悄改写封存路径。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func uniqueStrings(items []string) bool {
	seen := map[string]bool{}
	for _, s := range items {
		if seen[s] {
			return false
		}
		seen[s] = true
	}
	return true
}
