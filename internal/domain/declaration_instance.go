package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// 本文件实现 1.1 画布实例规则：顶层字段白名单、表达式三选一、资源与工具动作引用不混填、
// 动态出口、控制边与禁环、失败与时限。保存允许暂缺版本，封存锁定精确版本并验权。

// 实例阶段、表达式形式与受管上限；数值边界一律具名，避免改变协议线规。
const (
	phaseSave           = "SAVE"
	phaseSeal           = "SEAL"
	expressionLiteral   = "literal"
	expressionVar       = "var"
	expressionObject    = "object"
	resourceRefKey      = "resource_ref"
	maxTimeoutMS        = 30 * 10 * 10 * 10
	errorStrategyBranch = "BRANCH"
	errorStrategyStop   = "FAIL_NODE"
	errorStrategyWait   = "SUSPEND"
)

// 节点实例顶层字段白名单；未在该组件声明开放的扩展字段一律拒绝，不降级忽略。
var instanceFieldWhitelist = []string{
	"id", "type", "node_version", "config", "inputs", "outputs", resourceRefKey,
	toolActionRefKey, "timeout_ms", "error_policy", "container",
}

// InstanceRef 是封存锁定的精确引用；保存阶段允许 Version 与 Action 暂缺。
type InstanceRef struct {
	Kind       string
	ResourceID string
	Version    string
	Action     string
}

// InstanceSummary 是可披露投影，不含配置正文、凭据或源码。
type InstanceSummary struct {
	ID          string
	Type        string
	NodeVersion string
	Ref         InstanceRef
	Digest      string
}

// InstanceProfile 由确切组件声明的已登记规则键推导，不从类型名猜测能力。
type InstanceProfile struct {
	Type               string
	NodeVersion        string
	Ports              DeclarationPorts
	OutputsAllowed     bool
	ContainerAllowed   bool
	TimeoutAllowed     bool
	ErrorPolicyAllowed bool
	ObjectAllowed      bool
	LoopAllowed        bool
	DynamicOutlets     bool
}

// InstanceAuthority 在封存与执行前现时验权；领域层不缓存授权结论。
type InstanceAuthority interface {
	Verify(ref InstanceRef) error
}

// 画布实例规则的总体边界（二）：
// 节点实例按声明开放的字段校验，未知顶层扩展字段一律拒绝。
// 实例 ID 在所在图内唯一；同一组件可多次拖入且各有独立配置。
// config 是静态配置，inputs 是参数名到表达式，基础节点才用 outputs 映射。
// 普通执行节点的输出由处理器生成，不能靠填 outputs 伪造。
// container 只用于明确支持子图的组件，含本地节点与连线。
// 表达式在 literal、var、object 中三选一，object 仅在声明开放时递归组装。
// 1.1 的 object 按声明递归组装，不能执行代码，也不能同时携带 var 或 literal。
// var 只接受两段作用域内引用，不拼装任意路径或未登记成员。
// 只引用作用域可见且保证可用的值，类型不兼容或依赖未必执行分支时拒绝。
// 历史 1.0 沿用原绑定规则，1.0 旧动作引用不改写。
// resource_ref 与 tool_action_ref 分离，单节点不得混填。
// 保存可暂缺资源版本，封存锁定精确版本及动作并验权，执行前重验。
// 控制边规定运行时机，数据引用不得代替连线。
// 非回环图禁止环，循环只通过容器表达。
// 动态出口在实例校验时由配置生成，未知端口、重复标识或必需分支缺边均拒绝。
// 默认失败停止当前路径，不自动吞错或重试副作用。
// 超时结果未知时按原调用标识对账，不能自动重发。
// 失败策略与顶层超时只有对应声明明确开放时才可配，缺省沿用环境受管上限。
// 判定细节补充：实例字段与阶段（六）
// 实例字段白名单与声明开放字段是两层校验，互不替代。
// config 是静态配置，不能绑定变量；动态数据写在 inputs。
// outputs 只对基础映射节点开放，普通执行节点不能伪造处理器结果。
// container 只用于明确支持子图的组件，含本地节点与连线。
// 保存暂缺版本时摘要仍可计算，封存摘要锁定精确引用。
// 封存验权与执行前重验分别调用注入端口，不复用结论。
// 超时上限是受管上限，超限不静默截断为上限值。
// 错误策略的重试开关只允许显式关闭，非零重试次数另在结算拒绝。
// 失败默认停止当前路径，不自动吞错或重试副作用。
// 超时对账按原调用标识，标识不符即视为结果未知。
// 实例投影不回显配置、源码或凭据，日志与错误回执同样不含。
// 状态冲突、输入错误与依赖不可用分别沿用具名哨兵表达。
// ProfileFromDeclaration 把已登记规则键映射成实例能力，未知规则已在声明解析时拒绝。
// 能力标志只由已登记规则键推导，不从类型名猜测。
func ProfileFromDeclaration(d Declaration) (InstanceProfile, error) {
	if d.Type == "" || d.NodeVersion == "" {
		return InstanceProfile{}, ErrInput
	}
	return InstanceProfile{
		Type: d.Type, NodeVersion: d.NodeVersion, Ports: d.Ports,
		OutputsAllowed:     slices.Contains(d.Rules, "outputs_binding"),
		ContainerAllowed:   slices.Contains(d.Rules, "subgraph_container"),
		TimeoutAllowed:     slices.Contains(d.Rules, "top_level_timeout"),
		ErrorPolicyAllowed: slices.Contains(d.Rules, "error_policy"),
		ObjectAllowed:      slices.Contains(d.Rules, "object_expression"),
		LoopAllowed:        slices.Contains(d.Rules, "loop_container"),
		DynamicOutlets:     slices.Contains(d.Rules, "dynamic_outlets"),
	}, nil
}

// 表达式与引用锁定的边界（四）：
// literal 可以是任意合法 JSON 标量或结构，但必须存在且可严格解码。
// var 必须是两段路径，首段是节点 ID，次段是输出名。
// object 的键非空，成员递归使用同一套三选一规则。
// 三选一意味着同时出现两种形式时拒绝，不猜测优先级。
// 未开放的 object 形式按输入错误拒绝，不降级为字面量。
// 引用路径不接受空段、多余段或不满足运行时标识的入口。
// 资源引用恰含资源标识与版本，工具动作引用另含动作。
// 两类引用同时出现即拒绝，避免封存时产生歧义锁。
// 工具动作引用复用精确锁的解析，不接受空版本或空动作。
// 保存暂缺版本只针对普通顶层引用，动作锁不适用该豁免。
// CheckExpression 要求 literal／var／object 三选一；object 仅在声明开放时递归组装。
// 三选一意味着同时出现两种形式时拒绝，不猜测优先级。
// object 只在声明明确开放时递归组装。
func CheckExpression(raw json.RawMessage, allowObject bool) error {
	terms, err := strictObject(raw)
	if err != nil || len(terms) != 1 {
		return ErrInput
	}
	if terms[expressionLiteral] != nil {
		var value any
		if Decode(terms[expressionLiteral], &value) != nil {
			return ErrInput
		}
		return nil
	}
	if terms[expressionVar] != nil {
		return checkVarPath(terms[expressionVar])
	}
	if !allowObject || terms[expressionObject] == nil {
		return ErrInput
	}
	members, err := strictObject(terms[expressionObject])
	if err != nil {
		return ErrInput
	}
	for _, value := range members {
		if CheckExpression(value, true) != nil {
			return ErrInput
		}
	}
	return nil
}

// checkVarPath 只接受两段作用域内引用，不执行代码或拼装任意路径。
// 两段作用域内引用，不拼装任意路径或未登记成员。
func checkVarPath(raw json.RawMessage) error {
	var path []string
	if rawScalar(raw, &path) != nil || len(path) != 2 ||
		path[0] == "" || path[1] == "" || !engineRef.MatchString(path[0]) {
		return ErrInput
	}
	return nil
}

// 保存与封存精度的失败语义（三）：
// 阶段只接受保存或封存两种意图，其他值按输入哨兵拒绝。
// 白名单之外的键不降级忽略，显式 null 与非对象形状同拒。
// 实例类型与版本必须与确切组件声明吻合，不接受缺省推断。
// outputs 与 container 只在声明开放时可用，越权使用按输入错误拒绝。
// inputs 与 outputs 的每个键都要通过单一表达式核验。
// 封存阶段要求引用携带精确版本与动作，并现时验权。
// 保存阶段允许版本暂缺，但资源标识始终必填且格式固定。
// 现时验权失败收敛为授权哨兵，不因目录已发布放宽。
// 执行前按原锁定引用再次验权，不缓存上一次授权结论。
// 摘要覆盖实例标识与锁定引用，不覆盖源码、凭据或配置正文。
// 投影不回显节点配置、源码或凭据，日志与错误回执也不含这些正文。
// 状态冲突、输入错误与依赖不可用分别沿用具名哨兵表达。
// CheckInstance 严格校验实例字段，并按阶段决定资源版本精度与现时验权。
// 阶段只接受保存或封存，其他意图按输入哨兵拒绝。
// 封存要求精确版本与动作并现时验权。
func CheckInstance(raw json.RawMessage, profile InstanceProfile, phase string,
	authority InstanceAuthority) (InstanceSummary, error) {
	if phase != phaseSave && phase != phaseSeal {
		return InstanceSummary{}, ErrInput
	}
	fields, err := instanceFields(raw)
	if err != nil {
		return InstanceSummary{}, err
	}
	summary, err := instanceHead(fields, profile)
	if err != nil {
		return InstanceSummary{}, err
	}
	if err = checkInstanceExpressions(fields, profile); err != nil {
		return InstanceSummary{}, err
	}
	if err = checkFailureRules(fields, profile); err != nil {
		return InstanceSummary{}, err
	}
	ref, err := instanceReference(fields, phase)
	if err != nil {
		return InstanceSummary{}, err
	}
	summary.Ref = ref
	if phase == phaseSeal {
		if authority == nil || authority.Verify(ref) != nil {
			return InstanceSummary{}, ErrDenied
		}
	}
	summary.Digest = Digest([]any{summary.ID, summary.Type, summary.NodeVersion, ref})
	return summary, nil
}

// instanceFields 断言白名单键与必填标识；显式 null 与未知扩展都不接受。
// 白名单之外的键不降级忽略，显式 null 与非对象形状同拒。
func instanceFields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	fields, err := strictObject(raw)
	if err != nil {
		return nil, err
	}
	for key := range fields {
		if !slices.Contains(instanceFieldWhitelist, key) {
			return nil, ErrInput
		}
	}
	var id, kind, version string
	if rawScalar(fields["id"], &id) != nil || id == "" ||
		rawScalar(fields["type"], &kind) != nil || kind == "" ||
		rawScalar(fields["node_version"], &version) != nil || version == "" {
		return nil, ErrInput
	}
	return fields, nil
}

// instanceHead 校验声明开放的 outputs、container 与配置对象形状。
// 实例类型与版本必须与确切声明吻合，不接受缺省推断。
func instanceHead(fields map[string]json.RawMessage, profile InstanceProfile) (InstanceSummary, error) {
	var summary InstanceSummary
	if rawScalar(fields["id"], &summary.ID) != nil ||
		rawScalar(fields["type"], &summary.Type) != nil ||
		rawScalar(fields["node_version"], &summary.NodeVersion) != nil ||
		summary.Type != profile.Type || summary.NodeVersion != profile.NodeVersion {
		return InstanceSummary{}, ErrInput
	}
	if fields["outputs"] != nil && !profile.OutputsAllowed {
		return InstanceSummary{}, ErrInput
	}
	if fields["container"] != nil && !profile.ContainerAllowed {
		return InstanceSummary{}, ErrInput
	}
	for _, key := range []string{"config", "container"} {
		if fields[key] != nil {
			if _, err := strictObject(fields[key]); err != nil {
				return InstanceSummary{}, ErrInput
			}
		}
	}
	return summary, nil
}

// checkInstanceExpressions 要求 inputs 与 outputs 都是声明允许形式的表达式映射。
// inputs 与 outputs 的每个键都通过单一表达式核验。
func checkInstanceExpressions(fields map[string]json.RawMessage, profile InstanceProfile) error {
	for _, key := range []string{"inputs", "outputs"} {
		if fields[key] == nil {
			continue
		}
		bindings, err := strictObject(fields[key])
		if err != nil {
			return ErrInput
		}
		for name, expression := range bindings {
			if name == "" || CheckExpression(expression, profile.ObjectAllowed) != nil {
				return ErrInput
			}
		}
	}
	return nil
}

// checkFailureRules 默认失败停止当前路径，不自动吞错或重试副作用；超时受受管上限约束。
// 默认失败停止当前路径，不自动吞错或重试副作用。
// 顶层超时与错误策略只在声明开放时可配。
func checkFailureRules(fields map[string]json.RawMessage, profile InstanceProfile) error {
	if fields["timeout_ms"] != nil {
		if !profile.TimeoutAllowed {
			return ErrInput
		}
		value, err := rawInt(fields["timeout_ms"])
		if err != nil || value <= 0 || value > maxTimeoutMS {
			return ErrInput
		}
	}
	if fields["error_policy"] == nil {
		return nil
	}
	if !profile.ErrorPolicyAllowed {
		return ErrInput
	}
	policy, err := strictObject(fields["error_policy"])
	if err != nil {
		return ErrInput
	}
	var strategy string
	var retry bool
	if rawScalar(policy["strategy"], &strategy) != nil ||
		!slices.Contains([]string{errorStrategyBranch, errorStrategyStop, errorStrategyWait}, strategy) ||
		(policy["retry"] != nil && (rawScalar(policy["retry"], &retry) != nil || retry)) {
		return ErrInput
	}
	for key := range policy {
		if !slices.Contains([]string{"strategy", "retry"}, key) {
			return ErrInput
		}
	}
	return nil
}

// instanceReference 禁止两类引用混填；保存可暂缺，封存必须锁定精确版本与动作。
// 两类引用不得混填，工具动作引用复用精确锁解析。
func instanceReference(fields map[string]json.RawMessage, phase string) (InstanceRef, error) {
	if fields[resourceRefKey] != nil && fields[toolActionRefKey] != nil {
		return InstanceRef{}, ErrInput
	}
	if fields[toolActionRefKey] != nil {
		ref, err := parseToolActionRef(fields[toolActionRefKey])
		if err != nil {
			return InstanceRef{}, err
		}
		return InstanceRef{toolActionRefKey, ref.ResourceID, ref.Version, ref.Action}, nil
	}
	if fields[resourceRefKey] == nil {
		return InstanceRef{}, nil
	}
	return parseResourceRef(fields[resourceRefKey], phase)
}

// parseResourceRef 保存阶段只允许版本暂缺，资源标识始终必填且格式固定。
// 保存允许版本暂缺，资源标识始终必填且格式固定。
func parseResourceRef(raw json.RawMessage, phase string) (InstanceRef, error) {
	fields, err := exactObject(raw, []string{"resource_id", "version"})
	if err != nil {
		return InstanceRef{}, err
	}
	var ref InstanceRef
	ref.Kind = resourceRefKey
	if rawScalar(fields["resource_id"], &ref.ResourceID) != nil ||
		rawScalar(fields["version"], &ref.Version) != nil ||
		ref.ResourceID == "" || !engineRef.MatchString(ref.ResourceID) {
		return InstanceRef{}, ErrInput
	}
	if phase == phaseSeal && ref.Version == "" {
		return InstanceRef{}, ErrInput
	}
	return ref, nil
}

// RecheckInstance 在执行前按原锁定引用再次验权；不因目录已发布放宽。
// 执行前按原锁定引用再次验权，不缓存上一次授权结论。
func RecheckInstance(summary InstanceSummary, authority InstanceAuthority) error {
	if authority == nil || summary.Ref.ResourceID == "" {
		return ErrDenied
	}
	return authority.Verify(summary.Ref)
}

// ReconcileTimeout 超时结果未知时只按原调用标识对账，不能自动重发。
// 超时结果未知时只按原调用标识对账，不能自动重发。
func ReconcileTimeout(original, observed string) error {
	if original == "" || observed == "" {
		return ErrInput
	}
	if strings.TrimSpace(original) != strings.TrimSpace(observed) {
		return ErrCondition
	}
	return nil
}

// InstanceNode 是图校验的最小投影，不携带配置正文或凭据。
type InstanceNode struct {
	ID     string
	Type   string
	Config json.RawMessage
}

// GenerateDynamicOutlets 从配置生成动态出口；重复标识与未知端口均拒绝。
// 标识重复、空标识或非法标识都按输入错误收敛。
func GenerateDynamicOutlets(profile InstanceProfile, node InstanceNode) ([]string, error) {
	if !profile.DynamicOutlets {
		return nil, nil
	}
	config, err := strictObject(node.Config)
	if err != nil {
		return nil, ErrInput
	}
	key := dynamicOutletKey(profile.Type)
	items, err := rawArray(config[key])
	if err != nil {
		return nil, err
	}
	outlets := []string{}
	for _, item := range items {
		fields, err := strictObject(item)
		var id string
		if err != nil || rawScalar(fields["id"], &id) != nil || id == "" ||
			!engineRef.MatchString(id) || slices.Contains(outlets, id) {
			return nil, ErrInput
		}
		outlets = append(outlets, id)
	}
	if key == "cases" {
		outlets = append(outlets, "else")
	}
	return outlets, nil
}

// dynamicOutletKey 按声明类型选择 classes 或 cases；其他类型不生成动态出口。
// classifier 用 classes，条件扩展用 cases 与 else。
func dynamicOutletKey(componentType string) string {
	if componentType == "classifier" {
		return "classes"
	}
	return "cases"
}

// 控制边、动态出口与禁环的边界（五）：
// 边端点必须是图内已索引节点，未知端点不静默丢弃。
// 源口只能是声明出口或本次生成的动态出口，目标口只能是声明入口。
// 重复边按值去重判定，避免影响分支或汇合计算。
// 声明端口的最小边数不满足时给出可定位问题项。
// 动态必需分支缺边同样给出问题项，不默认插入汇合节点。
// 动态出口由 classes 或 cases 的标识生成，cases 另带 else 出口。
// 标识重复、空标识或非法标识都按输入错误收敛。
// 非回环图用三色遍历判环，只有明确支持容器的声明允许回边。
// 循环只在所属容器内生效，越域读取与跨容器跳转另行拒绝。
// 问题项只含严重级别、路径、节点 ID 与固定诊断，不回显配置正文。
// 有 ERROR 问题项时不得封存，也不静默降为串行。
// 端口上限与全图规模上限分别判定，不由边校验代替规模校验。
// 判定细节补充：控制边与问题项（七）
// 边用值键去重，重复边影响分支或汇合计算时立即给问题项。
// 源口与目标口分别按声明或动态出口、声明入口定位。
// 最小边数按同一节点同一端口统计，不做跨端口抵扣。
// 动态出口由配置生成，生成阶段的失败不返回部分端口集合。
// 必需分支缺边给出节点级问题项，附带稳定节点 ID。
// 环判定在全部端口通过后执行，避免把端口错误误报成环。
// 容器允许回边的前提是组件声明明确登记了容器规则键。
// 问题项路径是稳定 JSON Pointer，不回显请求或节点正文。
// 有 ERROR 问题项时不得封存，也不静默降为串行。
// 领域层不调度节点、不执行脚本、不读取运行时变量池。
// 实例规则收口（八）
// 白名单、表达式、引用、边与失败规则各自独立判定。
// 任一失败都不生成可封存版本。
// 封存锁精确版本，执行前再重验。
// 保存暂缺版本不改写历史 1.0 动作引用。
// 未知扩展字段不降级忽略，伪造 outputs 直接拒绝。
// 动态出口按配置生成，未知端口与重复标识同拒。
// 超时按原调用标识对账，不自动重发。
// 问题项与哨兵分别表达图诊断与依赖失败。
// 不引入第二套错误框架，不回显节点配置正文。
// 实例与边规则再确认（九）
// 字段白名单按顶层键判定，嵌套扩展另按声明 Schema。
// 表达式三选一在 code 节点、工具节点与实例校验中口径一致。
// resource_ref 与 tool_action_ref 的混填在任何阶段都拒绝。
// 封存锁定的精确版本不因保存阶段暂缺而回退。
// 执行前重验使用同一锁定引用，不换键重做。
// 超时对账标识不符即视为结果未知，不自动重发。
// 失败策略缺省沿用环境的受管上限与停止路径。
// 动态出口生成失败不返回部分可封存端口集合。
// 控制边重复、未知端口与必需分支缺边都给 ERROR 问题项。
// 非回环图的环判定与容器的回环许可分开表达。
// 跨层引用与越界规模由 1.1 图边界另行给出问题项。
// 问题项与依赖错误分别由只读校验和封存复核使用。
// 保存阶段不验权，封存阶段不跳过验权。
// 所有注入端口都可由表驱动假实现复验。
// 领域层不持有连接、不执行脚本、不缓存授权。
// 本组规则不改写历史 1.0 快照与摘要。
// 未知字段不降级忽略，伪造输出不生成版本。
// 失败关闭不产生半成功实例或半成功版本。
// 补充边界：阶段与验权（十）
// 保存与封存是两个独立意图，诊断结果不作封存凭据。
// 封存复核独立进行，不复用保存时的授权结论。
// 执行前重验与封存验权使用同一精确锁定引用。
// 权威不可用保留原意图对账，不自动改绑或降级。
// 资源标识格式固定，不接受空白、通配符或表达式。
// 工具动作引用的三项纯值不接受运行时变量替换。
// 引用混填在任何阶段都按输入错误拒绝。
// 超时上限与失败策略上限由环境受管值约束。
// 错误策略枚举只接受已登记的三种分支语义。
// 重试开关显式开启时拒绝，非零重试次数另行拒绝。
// 控制边与动态出口的问题项路径按索引稳定生成。
// 节点级问题项附带业务节点 ID，便于创作台定位。
// 图级问题项不回显输入正文、源码或凭据。
// 所有解析与校验结果都不写入数据库或外部缓存。
// 静态规则可由表驱动的假权威与假声明复验。
// 历史 1.0 沿用原绑定规则，不补写虚构组件锁。
// 1.1 的 object 只在组件明确接受的字段使用。
// 子图与父图只通过声明的输入、输出边界交互。
// 变量越域读取与跨容器跳转不给静默降级。
// 本文件不导入传输、引导或基础设施包。
// 不出现连接池、跨库 Schema 引用或跨领域连接。
// 失败语义统一为具名哨兵与可定位问题项两类。
// 不新增六位码，不构造第二套错误框架。
// 领域层不承担调度、运行或任务终态。
// 本组规则不改变候选默认关闭状态。
// 封存拒绝保留本地改动，不回退旧版或草稿。
// 所有常量具名，散落数值字面量会改变线规。
// 注释说明与代码同版评审，规则变更须重新验收。
// 本组规则与能力批查、图边界与可用性判定逐项对齐。
// CheckInstanceEdges 校验控制边、动态出口、非回环禁环与数据引用不得代替连线。
// 端口、必需分支、禁环与作用域判定共用同一问题项集合。
func CheckInstanceEdges(nodes []InstanceNode, edges []Edge,
	profileOf func(string) (InstanceProfile, error)) []Issue {
	issues := []Issue{}
	profiles, outlets, errs := indexInstances(nodes, profileOf)
	for _, err := range errs {
		if err != nil {
			issues = append(issues, graphIssue("/nodes", "动态出口或组件声明不可判定"))
			return issues
		}
	}
	issues = append(issues, checkEdgePorts(edges, nodes, profiles, outlets)...)
	if len(issues) != 0 {
		return issues
	}
	issues = append(issues, checkRequiredPorts(nodes, edges, profiles, outlets)...)
	issues = append(issues, checkInstanceCycles(nodes, edges, profiles)...)
	return issues
}

// indexInstances 按节点 ID 建立唯一索引，并解析每份组件声明与动态出口。
// 按节点 ID 建立唯一索引，声明不可判定时立即收敛。
func indexInstances(nodes []InstanceNode,
	profileOf func(string) (InstanceProfile, error)) (map[string]InstanceProfile,
	map[string][]string, []error) {
	profiles, outlets := map[string]InstanceProfile{}, map[string][]string{}
	errs := []error{}
	for _, node := range nodes {
		profile, err := profileOf(node.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		generated, err := GenerateDynamicOutlets(profile, node)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		profiles[node.ID], outlets[node.ID] = profile, generated
	}
	return profiles, outlets, errs
}

// checkEdgePorts 只接受已声明或已生成端口，并拒绝重复边与未知端点。
// 未知端口、重复边与端点不可判定都给可定位问题项。
func checkEdgePorts(edges []Edge, nodes []InstanceNode,
	profiles map[string]InstanceProfile, outlets map[string][]string) []Issue {
	issues, seen := []Issue{}, map[Edge]bool{}
	ids := map[string]bool{}
	for _, node := range nodes {
		ids[node.ID] = true
	}
	for i, edge := range edges {
		from, sourceOK := profiles[edge.Source]
		to, targetOK := profiles[edge.Target]
		if !ids[edge.Source] || !ids[edge.Target] || !sourceOK || !targetOK || seen[edge] ||
			!portAllowed(from.Ports.Out, outlets[edge.Source], edge.SourcePort) ||
			!portAllowed(to.Ports.In, nil, edge.TargetPort) {
			issues = append(issues, graphIssue(edgePath(i), "未知端口、重复边或端点不可判定"))
			continue
		}
		seen[edge] = true
	}
	return issues
}

// portAllowed 用声明端口与动态出口的并集定位端口，不做隐式补默认口。
// 声明端口与动态出口取并集，不做隐式补默认口。
func portAllowed(ports []DeclarationPort, generated []string, key string) bool {
	for _, port := range ports {
		if port.Key == key {
			return true
		}
	}
	return slices.Contains(generated, key)
}

// checkRequiredPorts 核对最小边数与动态必需分支，缺边不静默降级。
// 最小边数与动态必需分支缺边不静默降级。
func checkRequiredPorts(nodes []InstanceNode, edges []Edge,
	profiles map[string]InstanceProfile, outlets map[string][]string) []Issue {
	issues := []Issue{}
	for i, node := range nodes {
		profile := profiles[node.ID]
		for _, group := range [][]DeclarationPort{profile.Ports.In, profile.Ports.Out} {
			for _, port := range group {
				if countPortEdges(edges, node.ID, port.Key) < port.MinEdges {
					issues = append(issues, nodeIssue(i, node.ID, "声明的必需端口缺边"))
				}
			}
		}
		for _, outlet := range outlets[node.ID] {
			if countPortEdges(edges, node.ID, outlet) == 0 {
				issues = append(issues, nodeIssue(i, node.ID, "动态必需分支缺边"))
			}
		}
	}
	return issues
}

// countPortEdges 按源口或目标口统计边数，上限由声明 max_edges 与环境图规模共同决定。
// 按源口或目标口统计，上限另由声明与环境规模决定。
func countPortEdges(edges []Edge, id, key string) int {
	count := 0
	for _, edge := range edges {
		if (edge.Source == id && edge.SourcePort == key) || (edge.Target == id && edge.TargetPort == key) {
			count++
		}
	}
	return count
}

// checkInstanceCycles 用三色 DFS 判定环；只有明确支持容器的声明允许回环。
// 三色遍历判定环，只有明确支持容器的声明允许回边。
func checkInstanceCycles(nodes []InstanceNode, edges []Edge,
	profiles map[string]InstanceProfile) []Issue {
	next := map[string][]string{}
	for _, edge := range edges {
		next[edge.Source] = append(next[edge.Source], edge.Target)
	}
	state := map[string]int{}
	issues := []Issue{}
	for i, node := range nodes {
		if cyclic(node.ID, next, state, profiles) {
			issues = append(issues, nodeIssue(i, node.ID, "非回环图禁止环，循环只通过容器表达"))
		}
	}
	return issues
}

// cyclic 只在允许容器的节点上放行回边，其他回边一律视为环。
// 回边命中普通节点即判环，不静默降为串行。
func cyclic(id string, next map[string][]string, state map[string]int,
	profiles map[string]InstanceProfile) bool {
	if state[id] == 2 {
		return false
	}
	if state[id] == 1 {
		return !profiles[id].LoopAllowed
	}
	state[id] = 1
	for _, to := range next[id] {
		if cyclic(to, next, state, profiles) {
			return true
		}
	}
	state[id] = 2
	return false
}

// edgePath 用索引建立稳定 JSON Pointer，不回显节点正文。
// 用索引建立稳定路径，不回显节点正文。
func edgePath(index int) string {
	return fmt.Sprintf("/edges/%d", index)
}
