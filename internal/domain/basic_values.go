package domain

import (
	"encoding/json"
	"strings"
)

// valueShape 是基础图的保守静态类型推断结果，仅表达当前 DSL 支持的基本类型和可空性。
// 不执行函数、脚本、表达式或节点，不读取运行时变量池。
type valueShape struct {
	kind     string
	nullable bool
}
type nodeValues map[string]valueShape

// checkValues 验证每个节点只读取所有可能前驱路径中必经的节点输出。
// 分支合流处使用交集而不是并集，防止未执行分支上的变量在设计态被误判为存在。
func (p *basicGraph) checkValues() []Issue {
	order := p.order()
	if len(order) != len(p.nodes) {
		return []Issue{graphIssue("/edges", "无法建立完整拓扑顺序")}
	}
	guaranteed := map[string]map[string]bool{}
	values := map[string]nodeValues{}
	issues := []Issue{}
	for _, id := range order {
		n := p.nodes[id]
		ancestors := commonAncestors(p.incoming[id], guaranteed)
		out, valid := p.infer(n, ancestors, values)
		if !valid {
			issues = append(issues, nodeIssue(p.index[id], id, "变量不是必经输出，或输入输出类型不匹配"))
		}
		// 失败节点不发布推断输出，因此下游不能借错误节点推断可用值。
		if valid {
			values[id] = out
		}
		ancestors[id] = true
		guaranteed[id] = ancestors
	}
	return issues
}

// commonAncestors 复制首个前驱集合，再就地求交集；不改变其他节点的祖先记录。
func commonAncestors(edges []Edge, known map[string]map[string]bool) map[string]bool {
	result := map[string]bool{}
	if len(edges) == 0 {
		return result
	}
	for k := range known[edges[0].Source] {
		result[k] = true
	}
	for _, e := range edges[1:] {
		for k := range result {
			if !known[e.Source][k] {
				delete(result, k)
			}
		}
	}
	return result
}

// infer 按基础节点的实际输出约定推断类型。可缺省的开始输入不属于必定出现的变量；
// 当前切片没有默认值、空值回退或路径合并表达式，因此保守拒绝对其直接引用。
func (p *basicGraph) infer(n Node, ancestors map[string]bool, values map[string]nodeValues) (nodeValues, bool) {
	switch n.Type {
	case "start":
		out := nodeValues{}
		for k, f := range p.graph.Inputs {
			if enabled(f.Required) {
				out[k] = valueShape{f.Type, enabled(f.Nullable)}
			}
		}
		return out, true
	case "assign", "end":
		out, ok := inferBindings(n.Outputs, ancestors, values)
		if !ok || n.Type == "end" && !validOutput(p.graph.Outputs, out) {
			return nil, false
		}
		return out, true
	case "if_else":
		shape, ok := inferBinding(n.Inputs["condition"], ancestors, values)
		return nil, ok && shape.kind == "boolean" && !shape.nullable
	default:
		return nil, false
	}
}

// inferBindings 将每个输出映射为基本类型；只接受合法标识及明确的字面量/变量形式。
func inferBindings(bindings map[string]json.RawMessage, ancestors map[string]bool,
	values map[string]nodeValues) (nodeValues, bool) {
	out := nodeValues{}
	for key, raw := range bindings {
		shape, ok := inferBinding(raw, ancestors, values)
		if !ok || !engineRef.MatchString(key) {
			return nil, false
		}
		out[key] = shape
	}
	return out, true
}

// inferBinding 不猜测对象成员或未登记路径；当前定义服务支持确切的两段变量引用。
func inferBinding(raw json.RawMessage, ancestors map[string]bool, values map[string]nodeValues) (valueShape, bool) {
	var terms map[string]json.RawMessage
	if Decode(raw, &terms) != nil || len(terms) != 1 {
		return valueShape{}, false
	}
	if literal, ok := terms["literal"]; ok {
		return literalShape(literal)
	}
	var path []string
	if Decode(terms["var"], &path) != nil || len(path) != 2 || !ancestors[path[0]] {
		return valueShape{}, false
	}
	shape, ok := values[path[0]][path[1]]
	return shape, ok
}

// literalShape 保持精确 JSON 数字表示，不使用 float64 判断整数类型；null 只能进入允许可空输出。
func literalShape(raw json.RawMessage) (valueShape, bool) {
	var v any
	if Decode(raw, &v) != nil {
		return valueShape{}, false
	}
	switch value := v.(type) {
	case nil:
		return valueShape{"", true}, true
	case bool:
		return valueShape{kind: "boolean"}, true
	case string:
		return valueShape{kind: "string"}, true
	case json.Number:
		kind := "integer"
		if strings.ContainsAny(value.String(), ".eE") {
			kind = "number"
		}
		return valueShape{kind: kind}, true
	case []any:
		return valueShape{kind: "array"}, true
	case map[string]any:
		return valueShape{kind: "object"}, true
	default:
		return valueShape{}, false
	}
}

// validOutput 校验必填输出、额外键和基本类型。整数可写入 number，反向不允许隐式转换。
func validOutput(schema map[string]Field, actual nodeValues) bool {
	for k, f := range schema {
		shape, ok := actual[k]
		if !ok {
			if enabled(f.Required) {
				return false
			}
			continue
		}
		if shape.nullable && !enabled(f.Nullable) {
			return false
		}
		if shape.kind != "" && shape.kind != f.Type && !(shape.kind == "integer" && f.Type == "number") {
			return false
		}
	}
	for k := range actual {
		if _, ok := schema[k]; !ok {
			return false
		}
	}
	return true
}

// enabled 对省略的布尔约束采用协议默认 false，避免把未声明字段理解成已保证存在。
func enabled(flag *bool) bool { return flag != nil && *flag }
