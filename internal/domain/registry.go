package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

// RegistryRevision 是本次开发已核对的引擎能力契约修订。新修订必须重新评审兼容规则，
// 不能因为目录中同名节点可用，就假定其行为、输出和资源要求不变。
const RegistryRevision = "workflow-local-v1"

// Capability 是执行域提供的只读能力描述。它不是资源授权，也不是运行时调度许可。
// Config 保存上游 Schema，而非作者传入的配置；端口空串表示当前协议的默认边。
type Capability struct {
	Type          string          `json:"type"`
	Version       string          `json:"node_version"`
	Config        json.RawMessage `json:"config_schema"`
	Inputs        []string        `json:"input_ports"`
	Outputs       []string        `json:"output_ports"`
	ResourceKinds []string        `json:"supported_resource_kinds"`
	Availability  string          `json:"availability"`
}

// Registry 绑定一次完整的、按当前调用身份过滤的节点目录。
// 即使目录为空也可能是合法授权结果，不能改为读取全局缓存或放宽权限。
type Registry struct {
	Revision string
	Items    []Capability
}

var engineRef = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,128}$`)

// CheckRegistry 首先验证已知能力契约，再校验基础图。遇到权威目录漂移返回依赖故障，
// 对作者能够修复的图问题则返回结构化诊断。两种失败均不得封存。
func CheckRegistry(g Graph, registry Registry) ([]Issue, error) {
	if registry.Revision != RegistryRevision {
		return nil, ErrUnavailable
	}
	catalog, err := indexCapabilities(registry.Items)
	if err != nil {
		return nil, err
	}
	if issues := GraphIssues(g); len(issues) != 0 {
		return issues, nil
	}
	if len(g.Nodes) > 128 || len(g.Edges) > 512 || len(g.Policy) != 0 {
		return []Issue{graphIssue("/policy", "当前引擎仅支持默认策略、最多 128 节点和 512 连线")}, nil
	}
	if !validEngineFields(g.Inputs) || !validEngineFields(g.Outputs) {
		return []Issue{graphIssue("/inputs", "输入输出字段必须符合当前引擎标识约束")}, nil
	}
	return checkBasicGraph(g, catalog)
}

// indexCapabilities 只接受本版已知的能力语义。若服务在同一 revision 下改变 Schema 或端口，
// 不能继续将已批准的本地校验规则应用到新语义；这属于契约失配而非作者图错误。
func indexCapabilities(items []Capability) (map[string]Capability, error) {
	out := make(map[string]Capability, len(items))
	for _, c := range items {
		if _, exists := out[c.Type]; exists || !matchesProfile(c) {
			return nil, ErrUnavailable
		}
		out[c.Type] = c
	}
	return out, nil
}

// matchesProfile 对当前公开能力目录的已评审 Schema 和端口进行精确值比较。
// 仅识别实现过的节点种类，不把未知 Schema 当作校验通过，也不调用外部代码执行 Schema。
func matchesProfile(c Capability) bool {
	if c.Version != "1" || c.Inputs == nil || c.Outputs == nil || c.ResourceKinds == nil ||
		(c.Availability != "AVAILABLE" && c.Availability != "DISABLED") {
		return false
	}
	const closed = `"type":"object","additionalProperties":false`
	var schema string
	in, out, kinds := []string{""}, []string{""}, []string{}
	switch c.Type {
	case "start":
		in = []string{}
		schema = `{` + closed + `}`
	case "assign", "end":
		schema = `{` + closed + `,"properties":{"outputs":{"type":"object"}}}`
		if c.Type == "end" {
			out = []string{}
		}
	case "if_else":
		out = []string{"true", "false"}
		schema = `{` + closed + `,"required":["inputs"],"properties":{"inputs":{` + closed +
			`,"properties":{"condition":{"type":"object"}},"required":["condition"]}}}`
	case "mcp_tool":
		kinds = []string{"MCP"}
		schema = `{` + closed + `,"required":["resource_ref"],"properties":{"resource_ref":{"type":"object"},` +
			`"inputs":{"type":"object"},"timeout_ms":{"type":"integer","minimum":0,"maximum":30000}}}`
	default:
		return false
	}
	actual, err := Canonical(c.Config)
	expected, wantErr := Canonical([]byte(schema))
	return err == nil && wantErr == nil && string(actual) == string(expected) && slices.Equal(c.Inputs, in) &&
		slices.Equal(c.Outputs, out) && slices.Equal(c.ResourceKinds, kinds)
}

// validEngineFields 限制运行时字段标识，避免设计态接受执行端无法寻址的键。
func validEngineFields(fields map[string]Field) bool {
	for k := range fields {
		if !engineRef.MatchString(k) {
			return false
		}
	}
	return validFields(fields)
}

// graphIssue 不回显外部响应或输入正文，只返回创作台可定位的 JSON Pointer 和固定诊断。
func graphIssue(path, message string) Issue {
	return Issue{Severity: "ERROR", Path: path, Message: message}
}

// nodeIssue 用索引建立稳定路径；ID 是业务节点定位字段，不是权限证明。
func nodeIssue(index int, id, message string) Issue {
	i := graphIssue(fmt.Sprintf("/nodes/%d", index), message)
	i.Node = &id
	return i
}
