package domain

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"
)

// Field 是当前已登记的基本值类型；复合值的节点专用结构交给批准的能力核验端。
type Field struct {
	Type     string `json:"type"`
	Required *bool  `json:"required,omitempty"`
	Nullable *bool  `json:"nullable,omitempty"`
}

// Node 保存受管引用及节点配置，不解析或执行节点实现。
type Node struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Version  string `json:"node_version"`
	Resource *struct {
		ID      string `json:"resource_id"`
		Version string `json:"version"`
		Action  string `json:"action"`
	} `json:"resource_ref,omitempty"`
	Inputs      map[string]json.RawMessage `json:"inputs,omitempty"`
	Outputs     map[string]json.RawMessage `json:"outputs,omitempty"`
	Config      json.RawMessage            `json:"config,omitempty"`
	Timeout     *int64                     `json:"timeout_ms,omitempty"`
	ErrorPolicy json.RawMessage            `json:"error_policy,omitempty"`
	Container   json.RawMessage            `json:"container,omitempty"`
}

// Edge 包含可由批准的节点能力核验的端口，图遍历只使用两端节点。
type Edge struct {
	Source     string `json:"source"`
	Target     string `json:"target"`
	SourcePort string `json:"source_port,omitempty"`
	TargetPort string `json:"target_port,omitempty"`
}

// Graph 表达执行语义，不混入 UI 字段。
type Graph struct {
	Schema  string           `json:"schema_version"`
	ID      string           `json:"workflow_id,omitempty"`
	Inputs  map[string]Field `json:"inputs"`
	Outputs map[string]Field `json:"outputs"`
	Policy  map[string]any   `json:"policy"`
	Nodes   []Node           `json:"nodes"`
	Edges   []Edge           `json:"edges"`
}

// layout 与 DSL 分开结构校验，设计字段不会进入执行摘要。
type layout struct {
	Nodes map[string]struct {
		X         *float64 `json:"x"`
		Y         *float64 `json:"y"`
		Width     *float64 `json:"width,omitempty"`
		Height    *float64 `json:"height,omitempty"`
		Collapsed *bool    `json:"collapsed,omitempty"`
	} `json:"nodes,omitempty"`
	Viewport *struct {
		X    *float64 `json:"x"`
		Y    *float64 `json:"y"`
		Zoom *float64 `json:"zoom"`
	} `json:"viewport,omitempty"`
}

// Decode 拒绝重复键、尾随 JSON 和超深嵌套，再按调用处结构拒绝未知字段。
func Decode(raw []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := scan(d, 0); err != nil {
		return ErrInput
	}
	if _, err := d.Token(); err != io.EOF {
		return ErrInput
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	if d.Decode(target) != nil {
		return ErrInput
	}
	return nil
}

// scan 提前检测重复键，避免不同组件对同一输入作不同解释。
func scan(d *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrInput
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	sep, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	keys := map[string]bool{}
	for d.More() {
		if sep == '{' {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok || keys[strings.ToLower(key)] {
				return ErrInput
			}
			keys[strings.ToLower(key)] = true
		}
		if err := scan(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

// Prepare 检查草稿结构并将服务分配的 ID 注入；不要求草稿此时可执行。
func Prepare(dsl, visual json.RawMessage, workflow string, create bool) (json.RawMessage, json.RawMessage, error) {
	var g Graph
	var l *layout
	if Decode(dsl, &g) != nil || Decode(visual, &l) != nil || l == nil || !g.structural() {
		return nil, nil, ErrInput
	}
	var original map[string]any
	if Decode(dsl, &original) != nil {
		return nil, nil, ErrInput
	}
	_, supplied := original["workflow_id"]
	if (create && (supplied || g.ID != "")) || (!create && g.ID != workflow) {
		return nil, nil, ErrInput
	}
	for _, n := range l.Nodes {
		if n.X == nil || n.Y == nil || (n.Width != nil && *n.Width <= 0) ||
			(n.Height != nil && *n.Height <= 0) {
			return nil, nil, ErrInput
		}
	}
	if v := l.Viewport; v != nil && (v.X == nil || v.Y == nil || v.Zoom == nil || *v.Zoom <= 0) {
		return nil, nil, ErrInput
	}
	original["workflow_id"] = workflow
	// 按对象键及十进制值规范化；给执行侧的 DSL 与摘要使用同一序列。
	encoded, err := json.Marshal(original)
	if err != nil {
		return nil, nil, ErrInput
	}
	a, err := Canonical(encoded)
	if err != nil {
		return nil, nil, err
	}
	b, err := Canonical(visual)
	return a, b, err
}

// structural 拒绝无法作为草稿描述的结构；图闭合由校验路径单独判断。
func (g Graph) structural() bool {
	if g.Schema != "1.0" || g.Policy == nil || g.Inputs == nil ||
		g.Outputs == nil || g.Nodes == nil || g.Edges == nil {
		return false
	}
	if len(g.Nodes) > 500 || len(g.Edges) > 2500 || !validFields(g.Inputs) || !validFields(g.Outputs) {
		return false
	}
	for _, n := range g.Nodes {
		if n.ID == "" || n.Type == "" || n.Version == "" || (n.Timeout != nil && *n.Timeout <= 0) {
			return false
		}
		if !validBindings(n.Inputs) || !validBindings(n.Outputs) {
			return false
		}
		// 草稿可以含后续版本支持的配置，但必须是结构化对象，不能隐式吞掉 null 或字符串。
		for _, raw := range []json.RawMessage{n.Config, n.ErrorPolicy, n.Container} {
			if len(raw) == 0 {
				continue
			}
			var object map[string]any
			if Decode(raw, &object) != nil || object == nil {
				return false
			}
		}
		if r := n.Resource; r != nil && (r.ID == "" || r.Version == "" || r.Action == "") {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.Source == "" || e.Target == "" {
			return false
		}
	}
	return true
}

// validBindings 只接受单一字面量或双段变量引用。是否实际可达、类型是否满足由语义校验检查。
func validBindings(bindings map[string]json.RawMessage) bool {
	for key, raw := range bindings {
		var terms map[string]json.RawMessage
		if strings.TrimSpace(key) == "" || Decode(raw, &terms) != nil || len(terms) != 1 {
			return false
		}
		if _, ok := terms["literal"]; ok {
			continue
		}
		var path []string
		if Decode(terms["var"], &path) != nil || len(path) != 2 || path[0] == "" || path[1] == "" {
			return false
		}
	}
	return true
}

// validFields 将可保存的字段类型限定在 V1 基本集合。
func validFields(fields map[string]Field) bool {
	for key, field := range fields {
		if strings.TrimSpace(key) == "" {
			return false
		}
		switch field.Type {
		case "string", "integer", "number", "boolean", "object", "array":
		default:
			return false
		}
	}
	return true
}

// Issue 是面向创作台的非敏感图诊断，不是 HTTP 业务错误码。
type Issue struct {
	Severity string  `json:"severity"`
	Path     string  `json:"path"`
	Node     *string `json:"node_id"`
	Message  string  `json:"message"`
}

// GraphIssues 检查全局拓扑；专用节点端口及其配置不由通用拓扑假定。
func GraphIssues(g Graph) []Issue {
	if !dag(g) {
		return []Issue{{Severity: "ERROR", Path: "/nodes",
			Message: "流程须有唯一开始节点，且所有分支可达结束节点"}}
	}
	return []Issue{}
}

// dag 在一次正向拓扑扫描和一次反向标记中检查循环、可达性及孤岛。
func dag(g Graph) bool {
	start := ""
	types, incoming := map[string]string{}, map[string]int{}
	next, prev := map[string][]string{}, map[string][]string{}
	for _, n := range g.Nodes {
		if types[n.ID] != "" {
			return false
		}
		types[n.ID] = n.Type
		if n.Type == "start" {
			if start != "" {
				return false
			}
			start = n.ID
		}
	}
	for _, e := range g.Edges {
		if types[e.Source] == "" || types[e.Target] == "" || types[e.Source] == "end" || e.Target == start {
			return false
		}
		incoming[e.Target]++
		next[e.Source] = append(next[e.Source], e.Target)
		prev[e.Target] = append(prev[e.Target], e.Source)
	}
	if start == "" {
		return false
	}
	queue := []string{start}
	var ends []string
	for i := 0; i < len(queue); i++ {
		n := queue[i]
		if types[n] == "end" {
			ends = append(ends, n)
		}
		for _, to := range next[n] {
			incoming[to]--
			if incoming[to] == 0 {
				queue = append(queue, to)
			}
		}
	}
	if len(queue) != len(types) || len(ends) == 0 {
		return false
	}
	seen := map[string]bool{}
	for i := 0; i < len(ends); i++ {
		n := ends[i]
		if seen[n] {
			continue
		}
		seen[n] = true
		ends = append(ends, prev[n]...)
	}
	return len(seen) == len(types)
}

// ManifestOrder 保证同一依赖集合的序列顺序稳定。
func ManifestOrder(items []Dependency) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Resource != b.Resource {
			return a.Resource < b.Resource
		}
		if a.Version != b.Version {
			return a.Version < b.Version
		}
		return a.Action < b.Action
	})
}
