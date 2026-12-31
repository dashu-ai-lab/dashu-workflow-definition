package domain

import (
	"encoding/json"
	"slices"
)

// 本文件实现 code 节点的首期对齐：config 保存 code_language、源码与具名输出声明，
// DSL inputs 绑定同名参数。未完成草稿可保存但校验被拒；源码与语言参与摘要。
// 投影、日志与错误回执都不含源码，领域层只返回具名哨兵与固定诊断。

// 语言与配置键的固定口径；新节点源码为空，默认语言为 Python3。
const (
	codeLanguagePython     = "python3"
	codeLanguageJavaScript = "javascript"
	codeConfigLanguage     = "code_language"
	codeConfigSource       = "code"
	codeConfigOutputs      = "outputs"
)

// CodeConfig 的源码只在本结构内短暂存在，不进入任何对外投影或错误描述。
type CodeConfig struct {
	Language string
	Source   string
	Outputs  map[string]Field
}

// CodeNodeSummary 是可披露投影：只有语言、输出名与摘要，没有源码或输入正文。
type CodeNodeSummary struct {
	Language    string
	OutputNames []string
	Digest      string
}

// CodeAvailability 把双语言当成同一可用性；仅单语言就绪保持 DISABLED。
type CodeAvailability struct {
	Availability    string
	SandboxRequired bool
	Reason          string
}

// CodeAuthority 注入目标环境运行时就绪、隔离配置与按节点独立沙箱的事实。
type CodeAuthority interface {
	Known() bool
	PythonReady() bool
	JavaScriptReady() bool
	Isolation(nodeID string) (bool, error)
}

// 代码节点首期对齐的边界（二）：
// 创作台只提供一个 code 节点，画布内编辑源码，无需先登记代码制品。
// config 恰含 code_language、code 与具名输出声明 outputs。
// 默认 Python3，可切换 JavaScript；两语言共用一个组件版本与可用性。
// 新节点源码为空、输入列表与输出声明为空，允许保存未完成草稿。
// 保存只校验可保存形状，不要求源码、绑定或输出声明已完备。
// 校验路径拒绝空源码、未命名或未绑定输入及缺失的输出声明。
// 输出名必须满足运行时标识约束，类型必须在 V1 基本类型集合内。
// DSL inputs 绑定同名参数，表达式在 literal、var、object 中三选一。
// object 只在声明明确开放时递归组装，不能执行代码。
// 下游按声明输出名引用，不强制包裹 result，也不能伪造额外输出。
// 源码与语言参与定义摘要，修改源码后须重新封存。
// 单节点调试与整图执行使用相同的语言、输入输出校验与隔离策略。
// 未达标不显示为可运行，不允许通过直接提交 DSL 绕过。
// 超时、取消、沙箱未就绪与回执不明按原尝试查证，不重复执行。
// SaveCodeNode 只校验可保存形状，允许源码、输入绑定与输出声明暂缺。
// 只校验可保存形状，源码、绑定与输出声明可暂缺。
func SaveCodeNode(config json.RawMessage) (CodeNodeSummary, error) {
	code, err := parseCodeConfig(config)
	if err != nil {
		return CodeNodeSummary{}, err
	}
	return codeSummary(code), nil
}

// ValidateCodeNode 在草稿可保存的基础上拒绝空源码、缺输出声明、未绑定输入与类型错误。
// 拒绝空源码、缺输出声明、未命名或未绑定输入与类型错误。
func ValidateCodeNode(config json.RawMessage, inputs map[string]json.RawMessage,
	downstream []string) (CodeNodeSummary, error) {
	code, err := parseCodeConfig(config)
	if err != nil {
		return CodeNodeSummary{}, err
	}
	if code.Source == "" || len(code.Outputs) == 0 ||
		!validFields(code.Outputs) || !validCodeOutputs(code.Outputs) {
		return CodeNodeSummary{}, ErrInput
	}
	summary := codeSummary(code)
	if !validCodeInputs(inputs) || !validDownstream(downstream, summary.OutputNames) {
		return CodeNodeSummary{}, ErrInput
	}
	return summary, nil
}

// parseCodeConfig 严格读取三个配置键；空语言按 Python3 缺省，未知扩展字段不降级忽略。
// 恰含语言、源码与输出声明三键，空语言按缺省 Python3。
// 未知扩展字段不降级忽略。
func parseCodeConfig(raw json.RawMessage) (CodeConfig, error) {
	fields, err := exactObject(raw, []string{codeConfigLanguage, codeConfigSource, codeConfigOutputs})
	if err != nil {
		return CodeConfig{}, err
	}
	var code CodeConfig
	if rawScalar(fields[codeConfigLanguage], &code.Language) != nil ||
		rawScalar(fields[codeConfigSource], &code.Source) != nil ||
		Decode(fields[codeConfigOutputs], &code.Outputs) != nil || code.Outputs == nil {
		return CodeConfig{}, ErrInput
	}
	if code.Language == "" {
		code.Language = codeLanguagePython
	}
	if code.Language != codeLanguagePython && code.Language != codeLanguageJavaScript {
		return CodeConfig{}, ErrInput
	}
	return code, nil
}

// validCodeOutputs 用运行时标识约束具名输出，防止下游引用无法寻址的键。
// 具名输出必须满足运行时标识约束与 V1 类型集合。
func validCodeOutputs(outputs map[string]Field) bool {
	for key := range outputs {
		if !engineRef.MatchString(key) {
			return false
		}
	}
	return true
}

// validCodeInputs 要求每个输入都有单一表达式；未命名或未绑定输入一律拒绝。
// 每个输入都有单一表达式，未命名或未绑定输入一律拒绝。
func validCodeInputs(inputs map[string]json.RawMessage) bool {
	for key, raw := range inputs {
		if !engineRef.MatchString(key) || CheckExpression(raw, true) != nil {
			return false
		}
	}
	return true
}

// validDownstream 要求下游只按声明输出名引用，不强制包裹 result，也不伪造输出。
// 下游只按声明输出名引用，不强制包裹 result。
func validDownstream(downstream []string, outputNames []string) bool {
	for _, key := range downstream {
		if !slices.Contains(outputNames, key) {
			return false
		}
	}
	return true
}

// codeSummary 让源码与语言参与摘要，同时保证投影中没有源码、凭据或输入正文。
// 源码与语言参与摘要，投影不含源码、凭据或输入正文。
func codeSummary(code CodeConfig) CodeNodeSummary {
	encoded, err := json.Marshal(code.Outputs)
	if err != nil {
		return CodeNodeSummary{}
	}
	canonical, err := Canonical(encoded)
	if err != nil {
		return CodeNodeSummary{}
	}
	names := []string{}
	for key := range code.Outputs {
		names = append(names, key)
	}
	slices.Sort(names)
	return CodeNodeSummary{
		Language: code.Language, OutputNames: names,
		Digest: Digest([]any{code.Language, code.Source, canonical}),
	}
}

// 双语言准入与源码披露的失败语义（三）：
// 目标环境的 Python3 与 JavaScript 均通过运行时及隔离验收后才可用。
// 仅单语言就绪保持 DISABLED，事实未知收敛为授权依赖哨兵。
// 按节点尝试独立沙箱，任一实例支持不代替目标环境能力。
// 沙箱结果不可判定时沿用注入端口的具名哨兵，不猜测为通过。
// 投影只含语言、输出名与摘要，没有源码、凭据或输入正文。
// 源码仅对有权读取定义的主体可见，不进日志、追踪属性或错误回执。
// 所有失败只返回具名哨兵与固定诊断，不拼接源码片段。
// 摘要覆盖语言、源码与规范化输出声明，保证改动可复验。
// 规范化保证键顺序不影响摘要，跨服务读回不漂移。
// 历史五类目录不混入 code，旧实例不接收新类型。
// 新图仅路由到支持对应 DSL、组件版本与契约摘要的实例。
// 不能确认契约摘要时拒绝，不忽略未知字段或降级。
// 判定细节补充：语言与摘要（四）
// 两种语言分别留证，未通过不得标为已对齐。
// 未完成草稿可保存，校验路径与保存路径互不替代。
// 单节点调试使用已封存 DEBUG 版本及纯值输入。
// 不能向调试接口临时传入另一段代码。
// 下游按输出名引用，不强制包裹 result。
// 输出声明为空或类型不在基本集合内都按输入错误拒绝。
// 源码与语言参与摘要，规范化输出声明保证顺序无关。
// 投影不含源码，错误回执与追踪属性也不含源码。
// CodeEnvironmentAvailability 按目标环境实际就绪情况给出同一可用性；事实未知失败关闭。
// 双语言共用同一可用性，仅单语言就绪保持 DISABLED。
// 事实未知收敛为依赖哨兵，按节点尝试独立沙箱。
func CodeEnvironmentAvailability(nodeID string, authority CodeAuthority) (CodeAvailability, error) {
	if authority == nil || !authority.Known() {
		return CodeAvailability{}, ErrAuthUnavailable
	}
	result := CodeAvailability{Availability: availabilityDisabled, SandboxRequired: true}
	ready, err := authority.Isolation(nodeID)
	if err != nil {
		return CodeAvailability{}, err
	}
	if !ready || !authority.PythonReady() || !authority.JavaScriptReady() {
		result.Reason = "双语言运行时或隔离验收未通过"
		return result, nil
	}
	result.Availability = availabilityEnabled
	return result, nil
}
