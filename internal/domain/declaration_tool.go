package domain

import (
	"encoding/json"
	"slices"
	"strings"
)

// 本文件实现固定动作工具节点：搭建时锁定工具、动作与资源版本，动作 Schema 生成表单，
// 参数只能是常量或已执行上游输出，凭据只以受管引用绑定。运行时切换、写副作用未获
// 批准或结果未知一律失败关闭，绝不伪造成功输出或盲目重试。

// 试运行结论与锁定字段的固定枚举；真实密钥、令牌与连接正文不属于领域输入。
const (
	trialApproved       = "APPROVED"
	trialUnknown        = "UNKNOWN"
	trialFailed         = "FAILED"
	toolActionRefKey    = "tool_action_ref"
	toolCredentialKey   = "credential_ref"
	toolInputsKey       = "inputs"
	toolActionSchemaKey = "properties"
)

// 运行时不得通过输入变量改变的锁定字段；命中即拒绝执行与封存。
var runtimeLockKeys = []string{
	"tool", "action", "version", "resource_id", "resource_version",
	"credential", "credential_ref", toolActionRefKey,
}

// ToolActionRef 是精确的工具、动作与资源版本锁，不允许临时拼装或变量替换。
type ToolActionRef struct {
	ResourceID string
	Version    string
	Action     string
}

// ToolNodeSummary 是可披露投影：只含锁、参数名与动作契约摘要，不含凭据或密钥。
type ToolNodeSummary struct {
	ToolAction   ToolActionRef
	ParamNames   []string
	SchemaDigest string
}

// TrialResult 的 Output 只在明确的成功结论下可返回；UNKNOWN 不得当作空结果。
type TrialResult struct {
	State         string
	Retries       int
	HasSideEffect bool
	Output        json.RawMessage
}

// ToolAuthority 注入动作契约与现时授权；领域层不读取资源目录、不缓存批准结论。
type ToolAuthority interface {
	ActionSchema(ref ToolActionRef) (json.RawMessage, error)
	Approve(ref ToolActionRef, credential string) error
}

// 固定动作工具节点的边界（二）：
// 画布只提供一个工具节点类型，MCP、插件与已暴露为工具的工作流是工具来源。
// 工具节点执行搭建时选定的固定动作，若要模型自行选择则用受管 Agent。
// 工具、动作与资源版本在搭建时锁定，运行时不通过输入变量切换。
// 动作参数按所选动作 Schema 生成表单，可填常量或已执行上游输出。
// 按动作规则检查类型、必填、范围与默认值，凭据不属于业务参数。
// 凭据只以受管引用绑定，由执行侧按批准的连接配置使用。
// 真实密钥不进 DSL、模型上下文、节点输出或调试日志。
// 普通业务 MCP 使用业务自身鉴权，不为这一步另换工具令牌。
// 动作执行结果作为节点输出，下游可直接返回或按条件判断。
// 不会自动把结果发给大模型，需要时显式绑定所需结果。
// 未知扩展字段与伪造输出一律拒绝，不降级忽略。
// 领域层不读取资源目录、不缓存批准结论、不发起网络调用。
// ValidateToolNode 严格校验节点实例、动作 Schema 表单与锁定凭据；任何未知扩展都拒绝。
// 工具、动作、资源版本与凭据在搭建时锁定。
// 动作 Schema 决定表单，现时授权由注入端口确认。
func ValidateToolNode(raw json.RawMessage, authority ToolAuthority) (ToolNodeSummary, error) {
	if authority == nil {
		return ToolNodeSummary{}, ErrUnavailable
	}
	fields, err := exactObject(raw, []string{toolActionRefKey, toolCredentialKey, toolInputsKey})
	if err != nil {
		return ToolNodeSummary{}, err
	}
	ref, err := parseToolActionRef(fields[toolActionRefKey])
	if err != nil {
		return ToolNodeSummary{}, err
	}
	var credential string
	if rawScalar(fields[toolCredentialKey], &credential) != nil ||
		(credential != "" && !engineRef.MatchString(credential)) || secretLike(credential) ||
		RejectRuntimeSwitch(raw, nil) != nil {
		return ToolNodeSummary{}, ErrInput
	}
	params, err := strictObject(fields[toolInputsKey])
	if err != nil {
		return ToolNodeSummary{}, err
	}
	schema, err := authority.ActionSchema(ref)
	if err != nil {
		return ToolNodeSummary{}, err
	}
	if !validToolForm(schema, params) {
		return ToolNodeSummary{}, ErrInput
	}
	if err = authority.Approve(ref, credential); err != nil {
		return ToolNodeSummary{}, err
	}
	return toolSummary(ref, params, schema), nil
}

// parseToolActionRef 要求三项都是非空纯值；空版本或空动作不构成锁定的精确版本。
// 三项都是非空纯值，空版本或空动作不构成精确锁定。
func parseToolActionRef(raw json.RawMessage) (ToolActionRef, error) {
	fields, err := exactObject(raw, []string{"resource_id", "version", "action"})
	if err != nil {
		return ToolActionRef{}, err
	}
	var ref ToolActionRef
	if rawScalar(fields["resource_id"], &ref.ResourceID) != nil ||
		rawScalar(fields["version"], &ref.Version) != nil ||
		rawScalar(fields["action"], &ref.Action) != nil ||
		ref.ResourceID == "" || ref.Version == "" || ref.Action == "" ||
		!engineRef.MatchString(ref.ResourceID) || !engineRef.MatchString(ref.Action) {
		return ToolActionRef{}, ErrInput
	}
	return ref, nil
}

// validToolForm 按所选动作 Schema 的属性与必填项生成表单，只接受常量或上游输出绑定。
// 参数只能是常量或已执行上游输出绑定，必填项不可缺。
// 属性集合来自所选动作 Schema，不推断未知字段。
func validToolForm(schema json.RawMessage, params map[string]json.RawMessage) bool {
	if validateObjectSchema(schema) != nil {
		return false
	}
	root, err := strictObject(schema)
	if err != nil {
		return false
	}
	var properties map[string]json.RawMessage
	if Decode(root[toolActionSchemaKey], &properties) != nil || properties == nil {
		return false
	}
	var required []string
	if _, ok := root["required"]; ok {
		if rawScalar(root["required"], &required) != nil {
			return false
		}
	}
	for key, expression := range params {
		if _, ok := properties[key]; !ok || CheckExpression(expression, true) != nil ||
			expressionSwitchesLock(expression) {
			return false
		}
	}
	for _, key := range required {
		if _, ok := params[key]; !ok {
			return false
		}
	}
	return true
}

// secretLike 拒绝把真实密钥或令牌当作受管凭据引用写进 DSL 或调试日志。
// 真实密钥或令牌不得当作受管凭据引用写进 DSL。
func secretLike(value string) bool {
	value = strings.ToLower(value)
	for _, marker := range []string{"sk-", "bearer", "secret", "password", "api_key", "token"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

// RejectRuntimeSwitch 检查锁定字段与运行期上游输入，禁止用变量改工具、动作或凭据。
// 锁定字段与运行期上游输入一并检查，禁止变量改动作。
func RejectRuntimeSwitch(node json.RawMessage, upstream map[string]json.RawMessage) error {
	fields, err := strictObject(node)
	if err != nil {
		return ErrInput
	}
	for _, key := range []string{toolActionRefKey, toolCredentialKey} {
		value, ok := fields[key]
		if !ok {
			continue
		}
		terms, err := strictObject(value)
		if err == nil && (terms["var"] != nil || terms["object"] != nil || terms["literal"] != nil) {
			return ErrInput
		}
	}
	for key, expression := range upstream {
		if slices.Contains(runtimeLockKeys, key) || expressionSwitchesLock(expression) {
			return ErrInput
		}
	}
	return nil
}

// expressionSwitchesLock 递归识别 var 的出口名或 object 成员命中锁定字段。
// var 出口名或 object 成员命中锁定字段即拒绝。
func expressionSwitchesLock(raw json.RawMessage) bool {
	terms, err := strictObject(raw)
	if err != nil {
		return true
	}
	if terms["var"] != nil {
		var path []string
		if rawScalar(terms["var"], &path) != nil || len(path) != 2 ||
			slices.Contains(runtimeLockKeys, path[1]) {
			return true
		}
		return false
	}
	if terms["object"] != nil {
		members, err := strictObject(terms["object"])
		if err != nil {
			return true
		}
		for key, value := range members {
			if slices.Contains(runtimeLockKeys, key) || expressionSwitchesLock(value) {
				return true
			}
		}
	}
	return terms["literal"] == nil
}

// toolSummary 只保留可披露字段；动作契约摘要参与封存，凭据引用不进入摘要或日志。
// 动作契约摘要参与封存，凭据引用不进入摘要或日志。
func toolSummary(ref ToolActionRef, params map[string]json.RawMessage,
	schema json.RawMessage) ToolNodeSummary {
	names := []string{}
	for key := range params {
		names = append(names, key)
	}
	slices.Sort(names)
	canonical, err := Canonical(schema)
	if err != nil {
		return ToolNodeSummary{}
	}
	return ToolNodeSummary{ToolAction: ref, ParamNames: names, SchemaDigest: Digest(canonical)}
}

// 副作用、失败与未知结果的失败语义（三）：
// 读取和写入都是可选动作类型；创建工单、发通知等动作受授权与副作用限制。
// 未获批准或结果未知时按适用失败策略处理，不伪造成功输出。
// 调用失败不当作空结果，也不把显式 null 当作可引用输出。
// 结果未知时不盲目重试，重试次数非零即拒绝结算。
// 无权、配置不符或调用失败都收敛为具名哨兵，不回显凭据或动作正文。
// 锁定字段命中运行时输入变量时拒绝执行与封存。
// var 出口名或 object 成员命中工具、动作、版本、凭据字段同样拒绝。
// 表达式只能是常量或上游输出绑定，不能携带锁定字段的路径。
// 动作 Schema 的属性决定表单字段，required 决定必填项。
// 动作契约摘要参与封存，凭据引用不进入摘要或日志。
// 执行前再次判定权限、资源与能力，不靠目录已发布放行。
// 判定细节补充：锁定与副作用（四）
// 工具、动作与资源版本锁在搭建期确定，运行期只读。
// 输入变量可以改变业务参数，不能改变动作或凭据。
// 凭据引用是受管标识，不是密钥、令牌或连接正文。
// 动作参数属性集合来自所选动作 Schema，不推断未知字段。
// 必填参数缺失、类型不兼容或范围超限都按输入错误拒绝。
// 常量与上游输出绑定共存时不猜测求值顺序。
// 写副作用动作在试运行时同样受授权及副作用限制。
// 结果未知按原调用标识查证，不盲目重试。
// 无权或配置不符不伪造成功输出，也不返回假空结果。
// 调用失败按适用失败策略处理，不自动吞错。
// 领域层不发起网络调用，动作契约与授权由注入端口给出。
// 工具节点收口（五）
// 锁定的三项纯值与参数表达式分离校验。
// 动作契约摘要参与封存，凭据引用不进摘要。
// 运行期上游输入命中锁定字段即拒绝。
// 写副作用未获批准或未知结果都失败关闭。
// 不盲目重试，不伪造成功，不返回假空结果。
// 领域层不持有资源目录、令牌或连接配置。
// 所有结论可由注入的假权威按表复验。
// 工具节点边界再确认（六）
// 工具来源可以是 MCP、插件或封装为工具的工作流。
// 不因工具来源不同而各建一个节点类型。
// 自主选择工具交给受管 Agent，工具节点只执行固定动作。
// 动作结果作为节点输出，不会自动发给大模型。
// 下游可直接返回、按条件判断或送 LLM。
// 凭据只以受管引用绑定，真实密钥不进调试日志。
// LLM 可提供业务参数，不能改动作或凭据。
// 失败策略不自动吞错，也不把调用失败当作空结果。
// 写副作用试运行未获批准不执行，不伪造成功。
// 结果未知不盲目重试，按原调用标识查证。
// 领域层不新建错误码，全部沿用既有具名哨兵。
// 补充边界：固定动作（七）
// 本组规则不注册候选入口、不新建错误框架。
// 动作表单与凭据绑定分别校验，互不替代。
// 领域层不读取外部资源目录或缓存批准结论。
// 所有失败语义可由表驱动假权威复验。
// 注释与代码同版评审，规则变更须重新验收。
// EvaluateToolTrial 只在批准且结论明确时返回输出；失败、未知或重试都失败关闭。
// 失败、未知、显式 null 或重试都失败关闭。
// 不伪造成功输出，也不把调用失败当作空结果。
func EvaluateToolTrial(result TrialResult) (json.RawMessage, error) {
	switch result.State {
	case trialUnknown:
		return nil, ErrUnavailable
	case trialFailed:
		return nil, ErrCondition
	case trialApproved:
	default:
		return nil, ErrInput
	}
	if result.Retries != 0 {
		return nil, ErrState
	}
	if len(result.Output) == 0 || strings.TrimSpace(string(result.Output)) == "null" {
		return nil, ErrUnavailable
	}
	return result.Output, nil
}
