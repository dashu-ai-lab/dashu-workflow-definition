package domain

import (
	"fmt"
	"slices"
)

// basicGraph 持有本次设计态核验的临时索引，不保存运行计划，也不承担执行调度。
// 节点和连线仍由 Definition DSL 所有；引擎将在运行时独立重新编译。
type basicGraph struct {
	graph    Graph
	nodes    map[string]Node
	index    map[string]int
	incoming map[string][]Edge
	outgoing map[string][]Edge
	start    string
}

// checkBasicGraph 只封存当前注册表中已证实可用的基础图。不借助本地目录推断资源授权。
func checkBasicGraph(g Graph, catalog map[string]Capability) ([]Issue, error) {
	p := basicGraph{graph: g, nodes: map[string]Node{}, index: map[string]int{},
		incoming: map[string][]Edge{}, outgoing: map[string][]Edge{}}
	ends := 0
	issues := []Issue{}
	for i, n := range g.Nodes {
		p.nodes[n.ID], p.index[n.ID] = n, i
		if n.Type == "start" {
			p.start = n.ID
		}
		if n.Type == "end" {
			ends++
		}
		cap, ok := catalog[n.Type]
		if !ok || cap.Version != n.Version || cap.Availability != "AVAILABLE" {
			issues = append(issues, nodeIssue(i, n.ID, "节点类型、版本或当前可见能力不可用"))
			continue
		}
		if !basicNode(n) {
			issues = append(issues, nodeIssue(i, n.ID, "节点使用了当前契约不支持的字段或配置"))
		}
	}
	if ends != 1 {
		issues = append(issues, graphIssue("/nodes", "当前引擎要求唯一结束节点"))
	}
	if len(issues) > 0 {
		return issues, nil
	}
	if issues = p.checkPorts(catalog); len(issues) > 0 {
		return issues, nil
	}
	// 本阶段没有批准的资源核验端。即使 MCP 目录后来启用，也不能把目录可用理解成获准调用。
	for _, n := range g.Nodes {
		if n.Resource != nil || n.Type == "mcp_tool" {
			return nil, ErrUnavailable
		}
	}
	return p.checkValues(), nil
}

// basicNode 对可保存但引擎尚未实现的扩展配置失败关闭。资源型节点的后续核验独立进行，
// 不允许在当前切片里通过自定义策略、配置或超时字段获得额外能力。
func basicNode(n Node) bool {
	if !engineRef.MatchString(n.ID) || len(n.Config) != 0 || len(n.ErrorPolicy) != 0 || len(n.Container) != 0 {
		return false
	}
	if n.Type != "mcp_tool" && (n.Resource != nil || n.Timeout != nil) {
		return false
	}
	switch n.Type {
	case "start":
		return len(n.Inputs)+len(n.Outputs) == 0
	case "end", "assign":
		return len(n.Inputs) == 0
	case "if_else":
		_, ok := n.Inputs["condition"]
		return ok && len(n.Inputs) == 1 && len(n.Outputs) == 0
	case "mcp_tool":
		return n.Resource != nil && len(n.Outputs) == 0
	default:
		return false
	}
}

// checkPorts 按注册表核对每条边。全部边用值键去重，避免重复边影响分支或汇合计算。
func (p *basicGraph) checkPorts(catalog map[string]Capability) []Issue {
	issues := []Issue{}
	seen := map[Edge]bool{}
	for i, e := range p.graph.Edges {
		from, to := catalog[p.nodes[e.Source].Type], catalog[p.nodes[e.Target].Type]
		if seen[e] || !slices.Contains(from.Outputs, e.SourcePort) ||
			!slices.Contains(to.Inputs, e.TargetPort) {
			issues = append(issues, graphIssue(fmt.Sprintf("/edges/%d", i), "端口不受支持或连线重复"))
			continue
		}
		seen[e] = true
		p.outgoing[e.Source] = append(p.outgoing[e.Source], e)
		p.incoming[e.Target] = append(p.incoming[e.Target], e)
	}
	for i, n := range p.graph.Nodes {
		if n.Type != "if_else" {
			continue
		}
		var yes, no bool
		for _, e := range p.outgoing[n.ID] {
			yes = yes || e.SourcePort == "true"
			no = no || e.SourcePort == "false"
		}
		if !yes || !no {
			issues = append(issues, nodeIssue(i, n.ID, "条件节点必须连接 true 和 false 两个分支"))
		}
	}
	return issues
}

// order 使用已验证 DAG 的入度生成拓扑序；若中途出现图不闭合，调用处不得将部分结果当作成功。
func (p *basicGraph) order() []string {
	in := map[string]int{}
	for _, n := range p.graph.Nodes {
		in[n.ID] = len(p.incoming[n.ID])
	}
	queue := []string{p.start}
	for i := 0; i < len(queue); i++ {
		for _, e := range p.outgoing[queue[i]] {
			in[e.Target]--
			if in[e.Target] == 0 {
				queue = append(queue, e.Target)
			}
		}
	}
	return queue
}
