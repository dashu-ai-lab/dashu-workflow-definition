package domain

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 本文件只实现组件声明语法 V1 的静态读法：14 个必填顶层键、Schema 方言与本地引用。
// 受审执行键、规则键与资源种类由注入的只读权威给出，领域层不内置名单、不推断语义。
// 四个版本字段分层解释；description 由目录独立列提供，既必填也不进入执行摘要。

// 声明语法 V1 的设计意图与边界（一）：
// 组件是类型，画布节点是一次配置，执行器负责运行；声明只描述契约，不承载代码。
// 顶层键恰为 14 个，缺项与多项都按同一输入错误拒绝，不宽松解码、不忽略未知字段。
// definition_version 只标记声明对象语法版本，node_version 只标记组件业务语义版本。
// 流程 DSL 的 schema_version 只标记流程图语法版本，registry_revision 只标记整个目录修订。
// 四类版本各自由其权威来源读出，禁止由一个版本推断或覆盖另一个版本。
// 用途说明 description 由目录独立列提供，去首尾空白后校验，展示于列表与属性面板。
// 执行摘要只覆盖不含 description 的规范声明，目录修订、当前指针与环境状态不参与。
// 已发布执行契约不可原地改写；升级必须新增 node_version，历史画布按原版精确回读。
// 三类 Schema 是 JSON Schema 2020-12 对象 Schema，根默认关闭额外属性。
// 只有明确的数据字典才允许以对象 Schema 形式开放任意键，不能靠省略绕过。
// $ref 只允许指向同一声明内可解析的本地片段，例如 #/$defs 下的数据字典。
// 外部文件、网络地址、$id 与不可解析片段一律拒绝，避免登记期引入外部依赖。
// behavior.executor 是受审注册键，不是 URL、脚本或类名；rules 是已注册规则键数组。
// 受审键与资源种类由注入的只读权威给出，领域层不内置名单、不猜测未知键。
// ports 用空串表示默认口，命名口使用引擎标识；max_edges 为空表示继承环境图上限。
// bindings 只声明可选企业资源所在的 JSON Pointer 与资源种类，不接受连接正文。
// ui 的 visible_when 只控制显示，不替代 Schema 校验；控件枚举由本语法冻结。
// 失败语义：语法与格式问题返回输入哨兵，权威缺失返回依赖哨兵，均不推进目录修订。
// 领域层只用具名哨兵与 %w 包装，不回显声明正文、源码或凭据，也不构造第二套错误码。
// 严格解码拒绝重复键、尾随正文、显式 null 与非对象，跨组件解释因此保持一致。
// 本文件不读数据库、不发起网络调用、不缓存授权或可用性结论，也不执行 Schema。
// 参数名、标识与枚举一律具名常量；散落的数值字面量会悄悄改变协议边界。
// 登记时校验声明、Schema、示例、执行键与规则键，登记即发布，无独立发布后台。
// 声明内不得插入代码；默认动作 Schema 表单与代码节点是另一层的实例规则。
// 适用模式按目录契约声明，不从 category 推断语义；执行权限由执行端现时验证。
// 组件作者不能靠填写 effect 的读枚举降低实际读写权限，也不能靠规则键扩权。
// 每个辅助函数只做一次判定，失败立即收敛为输入哨兵，避免部分成功状态。
// 摘要使用规范化 JSON 与既有 Digest，保证键顺序与数字表示不影响跨服务摘要。
// 本组规则与历史五类目录兼容线并行：旧目录不混入新类型，新图不忽略未知字段。
//
// 声明语法的常量口径：字面量一律具名，避免散落的魔幻数值改变协议边界。
const (
	declarationSyntaxV1 = "1"
	dslSchemaV10        = "1.0"
	dslSchemaV11        = "1.1"
	schemaDraft2020     = "https://json-schema.org/draft/2020-12/schema"
	declarationKeyCount = 14
	minDescriptionChars = 1
	maxDescriptionChars = 50 * 10
	maxSchemaDepth      = 64
	maxTypeChars        = 64
)

// 声明的顶层键恰好是这 14 个；顺序即语法顺序，未知键与缺项同样拒绝。
var declarationTopKeys = []string{
	"definition_version", "type", "node_version", "title", "category", "description", "behavior",
	"ports", "config_schema", "input_schema", "output_schema", "bindings", "ui", "rules",
}

// 分类、行为与控件枚举来自已冻结的声明语法，不从分类推断适用模式或执行权限。
var (
	declarationCategories = []string{
		"trigger", "output", "ai", "knowledge", "tool", "control", "data", "human", "composition",
	}
	behaviorEffects  = []string{"NONE", "READ", "CONDITIONAL", "WRITE"}
	behaviorFailures = []string{"FAIL_NODE", "BRANCH", "SUSPEND"}
	uiWidgets        = []string{
		"text", "number", "toggle", "select", "textarea", "resource", "variable", "schema", "mapping", "graph",
	}
	typeKeyRef = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	refPathRef = regexp.MustCompile(`^/[^/\s]*(?:/[^/\s]*)*$`)
)

// DeclarationAuthority 是登记时受审键的只读来源；缺失或不可判定一律失败关闭。
type DeclarationAuthority interface {
	Executor(key string) bool
	Rule(key string) bool
	ResourceKind(kind string) bool
	SandboxExecutor(key string) bool
}

// DeclarationPort 的 MaxEdges 为空表示继承环境的图规模上限，而不是无限。
type DeclarationPort struct {
	Key      string
	MinEdges int
	MaxEdges *int
}

// DeclarationPorts 分别保存入口与出口，空串键是协议默认口。
type DeclarationPorts struct {
	In  []DeclarationPort
	Out []DeclarationPort
}

// DeclarationBinding 只声明可选企业资源所在的 JSON Pointer 与资源种类，不含连接正文。
type DeclarationBinding struct {
	Path           string
	Kinds          []string
	Many           bool
	ActionRequired bool
}

// DeclarationControl 按顺序渲染控件；显示联动不替代 Schema 校验。
type DeclarationControl struct {
	Path   string
	Label  string
	Widget string
}

// Declaration 是不可变声明的领域投影；Digest 是执行契约摘要，不含用途说明。
type Declaration struct {
	DefinitionVersion string
	Type              string
	NodeVersion       string
	Title             string
	Category          string
	Description       string
	Executor          string
	Effect            string
	Failure           string
	Ports             DeclarationPorts
	ConfigSchema      json.RawMessage
	InputSchema       json.RawMessage
	OutputSchema      json.RawMessage
	Bindings          []DeclarationBinding
	UI                []DeclarationControl
	Rules             []string
	SandboxRequired   bool
	Digest            string
}

// VersionContext 把四层版本各自从权威来源读出，禁止互相覆盖或推断。
// definition_version 是声明语法版本，node_version 是组件业务语义版本，
// schema_version 是流程图语法版本，registry_revision 是整个目录的修订。
type VersionContext struct {
	DefinitionVersion string
	NodeVersion       string
	SchemaVersion     string
	RegistryRevision  string
}

// 版本分层的判定边界（二）：
// definition_version 为声明语法版本，首个新类型使用固定的第一版。
// node_version 为组件业务语义版本，是正整数字符串，不接受前导零、符号或小数。
// schema_version 为流程图语法版本，历史档与目标档各自保留原有解释。
// registry_revision 为目录整体修订，由目录事务推进，声明内不得自行填写。
// 同一个声明允许 node_version 与 schema_version 取值不同，不视为冲突。
// 也不允许把 node_version 当作目录修订，或把声明语法版本当作图语法版本。
// 目录修订为空、声明语法版本不符、图语法版本不属于已登记两档都返回输入哨兵。
// node_version 复用正十进制字符串核验，超范围或格式不符不宽松放行。
// 用途说明去首尾空白后按字符数校验，纯文本不接受控制字符或非法 UTF-8。
// 用途说明没有默认值，也不能由标题、分类或 Schema 内容推断补齐。
// 用途说明不参与执行摘要，改动它不会改变已封存契约的摘要。
// 执行摘要删除 description 后对剩余声明做规范化，再走既有 Digest。
// 规范化保证键顺序与数字表示一致，跨服务读回时摘要不漂移。
// 目录修订、当前发现指针、环境状态与可用性结论都不进入执行摘要。
// 摘要不符属于状态冲突语义，由读取侧按已登记码分档返回。
// 本层不判定 HTTP 码，只提供具名哨兵供传输层映射。
// 版本上下文只校验格式与独立性，不证明组件已被授权或环境已就绪。
// 组件是否可用必须由目录、处理器、环境与授权四项实时检查共同决定。
// 缺任一权威检查结论时失败关闭，不得回退到历史版本上下文。
// 严格解码之后的每次取值都重新核验，不复用上一次解析的临时结果。
// 解析失败不返回部分声明，调用方不会拿到半填充的结构体。
// 分类枚举与适用模式分离，模式按目录契约声明。
// 类型键使用小写标识，避免跨库与跨服务寻址的大小写歧义。
// 判定细节补充：格式与摘要（七）
// 整数值一律用 json.Number 读取，避免浮点化导致摘要漂移。
// 字符串值严格解码，不接受数字或布尔被隐式转成字符串。
// 用途说明按 rune 计数，中文与西文字符使用同一口径。
// 去首尾空白后为空、超长或含控制字符都按输入错误拒绝。
// 执行摘要删除用途说明后重新规范化，不复用原始字节序列。
// 规范化后的数字表示可跨服务读回，不依赖数据库 JSONB 键顺序。
// 摘要不符由读取侧按状态冲突处理，不回显期望摘要。
// 用途说明改动不产生新组件版本，也不改变已封存执行契约。
// 组件升级新增版本，历史画布按确切版本与摘要精确回读。
// 声明语法版本固定第一版，未来新版本须重新评审兼容规则。
// 标题与用途说明只作展示，不参与图、端口、变量或摘要推导。
// CheckVersionContext 只逐层校验本机可判定的格式，不由一个版本推导另一个版本。
// 四层版本分别读取，任一格式不符即返回输入哨兵。
// 不因为取值相同就合并语义，也不因为取值不同就判冲突。
func CheckVersionContext(v VersionContext) error {
	if v.DefinitionVersion != declarationSyntaxV1 || v.RegistryRevision == "" {
		return ErrInput
	}
	if v.SchemaVersion != dslSchemaV10 && v.SchemaVersion != dslSchemaV11 {
		return ErrInput
	}
	_, err := Revision(v.NodeVersion)
	if err != nil {
		return ErrInput
	}
	return nil
}

// ValidateDescription 按去首尾空白后的字符数校验独立列；控制字符不属于纯文本。
// 独立列校验只接受纯文本与控制字符之外的字符。
// 用途说明不影响执行摘要，改动它不产生新的组件版本。
func ValidateDescription(text string) error {
	trimmed := strings.TrimSpace(text)
	length := utf8.RuneCountInString(trimmed)
	if length < minDescriptionChars || length > maxDescriptionChars {
		return ErrInput
	}
	for _, r := range trimmed {
		if r < ' ' || r == utf8.RuneError {
			return ErrInput
		}
	}
	return nil
}

// ContractDigest 只使用不含 description 的规范声明；目录修订、当前指针与环境状态不参与。
// 删除用途说明后再规范化，键顺序与数字表示不漂移。
// 目录修订、当前指针、环境与可用性结论都不进入摘要。
func ContractDigest(raw json.RawMessage) (string, error) {
	fields, err := declarationFields(raw)
	if err != nil {
		return "", err
	}
	delete(fields, "description")
	encoded, err := json.Marshal(fields)
	if err != nil {
		return "", ErrInput
	}
	canonical, err := Canonical(encoded)
	if err != nil {
		return "", err
	}
	return Digest(canonical), nil
}

// 登记期声明解析的失败语义（三）：
// 权威缺失时返回依赖哨兵，不把未知受审键当作已批准。
// 顶层键数量或集合不符时立即拒绝，且不推进目录修订。
// 标识、版本、标题、分类、用途说明与行为按固定顺序逐项核验。
// 任一分支失败只返回具名哨兵，不附带声明正文或用途说明原文。
// 行为对象恰含 executor、effect、failure 三项，缺项与多项同拒。
// executor 不在受审名单、effect 或 failure 不在枚举中都按输入错误拒绝。
// effect 与 failure 只表达声明期望，实际读写权限由执行端验证。
// 沙箱是否必需由确切执行键与安全策略推导，不由调用方传入。
// 代码执行键必须触发沙箱检查，普通执行键只接受 NOT_APPLICABLE。
// 端口、三类 Schema、绑定、控件与规则键共用同一失败收敛路径。
// 摘要在全部静态规则通过后才计算，避免给不合法声明生成可复用摘要。
// 声明解析不调用执行器、不执行脚本、不发起出站请求。
// 本函数返回的投影只含可披露字段，源码与凭据不属于声明语法。
// 已登记规则键随组件版本评审，规则数组内重复键也拒绝注册。
// 解析结果可由目录事务写入不可变版本，也可用于精确版本读回。
// 精确版本读回以摘要核对为准，摘要不符不回显期望值。
// 登记即发布，目录修订的比较、插入、指针切换与推进是另一层事务规则。
// 同键重放返回原回执，同键异参不复用原结果，也不二次推进修订。
// 已发布声明无原地改写入口，版本占用与修订冲突都是状态冲突。
// 本层不持有连接、事务与角色，也不缓存任何授权结论。
// ParseDeclaration 严格解码并核验整份声明；任何未知键或外部引用都不推进目录修订。
// 全部静态规则通过后才计算摘要，失败不返回半填充投影。
// 受审权威缺失时失败关闭，不把未知键当作已批准。
func ParseDeclaration(raw json.RawMessage, authority DeclarationAuthority) (Declaration, error) {
	if authority == nil {
		return Declaration{}, ErrUnavailable
	}
	fields, err := declarationFields(raw)
	if err != nil {
		return Declaration{}, err
	}
	declaration, err := parseDeclarationHead(fields, authority)
	if err != nil {
		return Declaration{}, err
	}
	if err = parseDeclarationContract(fields, &declaration, authority); err != nil {
		return Declaration{}, err
	}
	declaration.Digest, err = ContractDigest(raw)
	return declaration, err
}

// declarationFields 复用严格解码并断言恰好命中全部必填顶层键。
// 顶层键数量与集合同时核对，缺项和多项等价拒绝。
// 重复键与尾随正文由严格解码提前拦截。
func declarationFields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	fields, err := strictObject(raw)
	if err != nil || len(fields) != declarationKeyCount {
		return nil, ErrInput
	}
	for _, key := range declarationTopKeys {
		if _, ok := fields[key]; !ok {
			return nil, ErrInput
		}
	}
	return fields, nil
}

// parseDeclarationHead 校验标识、用途说明与行为；执行键必须来自受审权威。
// 标识、版本、标题、分类、用途说明与行为按固定顺序核验。
// 任一分支失败只返回具名哨兵，不回显声明正文。
func parseDeclarationHead(fields map[string]json.RawMessage, authority DeclarationAuthority) (Declaration, error) {
	var d Declaration
	var definition json.Number
	if rawScalar(fields["definition_version"], &definition) != nil {
		return Declaration{}, ErrInput
	}
	d.DefinitionVersion = definition.String()
	if d.DefinitionVersion != declarationSyntaxV1 {
		return Declaration{}, ErrInput
	}
	if rawScalar(fields["type"], &d.Type) != nil || !typeKeyRef.MatchString(d.Type) ||
		len(d.Type) > maxTypeChars {
		return Declaration{}, ErrInput
	}
	if rawScalar(fields["node_version"], &d.NodeVersion) != nil {
		return Declaration{}, ErrInput
	}
	if _, err := Revision(d.NodeVersion); err != nil {
		return Declaration{}, ErrInput
	}
	if rawScalar(fields["title"], &d.Title) != nil || strings.TrimSpace(d.Title) == "" ||
		rawScalar(fields["category"], &d.Category) != nil ||
		!slices.Contains(declarationCategories, d.Category) ||
		rawScalar(fields["description"], &d.Description) != nil {
		return Declaration{}, ErrInput
	}
	if ValidateDescription(d.Description) != nil {
		return Declaration{}, ErrInput
	}
	behavior, err := exactObject(fields["behavior"], []string{"executor", "effect", "failure"})
	if err != nil || rawScalar(behavior["executor"], &d.Executor) != nil ||
		!authority.Executor(d.Executor) ||
		rawScalar(behavior["effect"], &d.Effect) != nil || !slices.Contains(behaviorEffects, d.Effect) ||
		rawScalar(behavior["failure"], &d.Failure) != nil || !slices.Contains(behaviorFailures, d.Failure) {
		return Declaration{}, ErrInput
	}
	d.SandboxRequired = authority.SandboxExecutor(d.Executor)
	return d, nil
}

// parseDeclarationContract 校验端口、三类 Schema、绑定、控件与规则键。
// 端口、三类 Schema、绑定、控件与规则键依次核验。
// 契约摘要在调用方全部通过后计算，失败不推进目录修订。
func parseDeclarationContract(fields map[string]json.RawMessage, d *Declaration,
	authority DeclarationAuthority) error {
	ports, err := parseDeclarationPorts(fields["ports"])
	if err != nil {
		return err
	}
	d.Ports = ports
	for _, pair := range []struct {
		key    string
		target *json.RawMessage
	}{
		{"config_schema", &d.ConfigSchema}, {"input_schema", &d.InputSchema},
		{"output_schema", &d.OutputSchema},
	} {
		*pair.target = fields[pair.key]
		if validateObjectSchema(*pair.target) != nil {
			return ErrInput
		}
	}
	bindings, err := parseDeclarationBindings(fields["bindings"], authority)
	if err != nil {
		return err
	}
	d.Bindings = bindings
	controls, err := parseDeclarationControls(fields["ui"])
	if err != nil {
		return err
	}
	d.UI = controls
	return parseDeclarationRules(fields["rules"], d, authority)
}

// 端口与引用的静态边界（四）：
// ports 恰含 in 与 out 两个数组，没有端口时填空数组而不是省略。
// 每个端口恰含 key、min_edges、max_edges 三项，缺项按输入错误拒绝。
// key 唯一性按同一侧数组检查，重复标识会导致动态出口与连线歧义。
// 空串是协议默认口，命名口必须满足引擎标识约束。
// min_edges 与 max_edges 是非负整数，不接受小数、指数、布尔或字符串。
// max_edges 显式 null 表示继承环境的图规模上限，不表示无限。
// max_edges 小于 min_edges 时拒绝，避免声明不可能满足的连线要求。
// 控制边规定运行时机，数据引用不能代替连线。
// 动态出口在实例校验时由配置生成，未知端口与重复标识均拒绝。
// 必需分支缺边不静默降级，也不默认插入 join 或 aggregate 节点。
// 非回环图禁止环，循环只通过明确支持子图的容器表达。
// 子图与父图只通过声明的输入、输出边界交互，不允许跨层直连。
// 端口上限与全图节点、边上限分别判定，不能用其中一个替代另一个。
// 边数、深度与规模越界给出可定位的 ERROR 问题项并拒绝封存。
// 端口解析不读取运行时变量池，也不推断未声明的端口。
// parseDeclarationPorts 要求入口与出口各自键唯一，边数为非负整数且上限不小于下限。
// 同一侧端口键唯一，动态出口生成也依赖此唯一性。
// min_edges 与 max_edges 都是精确整数，不接受隐式转换。
func parseDeclarationPorts(raw json.RawMessage) (DeclarationPorts, error) {
	object, err := exactObject(raw, []string{"in", "out"})
	if err != nil {
		return DeclarationPorts{}, err
	}
	var ports DeclarationPorts
	for _, pair := range []struct {
		key    string
		target *[]DeclarationPort
	}{{"in", &ports.In}, {"out", &ports.Out}} {
		list, err := rawArray(object[pair.key])
		if err != nil {
			return DeclarationPorts{}, err
		}
		for _, item := range list {
			port, err := parseDeclarationPort(item)
			if err != nil {
				return DeclarationPorts{}, err
			}
			*pair.target = append(*pair.target, port)
		}
		if duplicatePortKeys(*pair.target) {
			return DeclarationPorts{}, ErrInput
		}
	}
	return ports, nil
}

// parseDeclarationPort 的 max_edges 允许显式 null，表示继承环境的图规模上限。
// 空串表示默认口，命名口使用运行时标识。
// max_edges 显式 null 表示继承环境图上限，不表示无限。
func parseDeclarationPort(raw json.RawMessage) (DeclarationPort, error) {
	fields, err := exactObject(raw, []string{"key", "min_edges", "max_edges"})
	if err != nil {
		return DeclarationPort{}, err
	}
	var port DeclarationPort
	if rawScalar(fields["key"], &port.Key) != nil ||
		(port.Key != "" && !engineRef.MatchString(port.Key)) {
		return DeclarationPort{}, ErrInput
	}
	minValue, err := rawInt(fields["min_edges"])
	if err != nil || minValue < 0 {
		return DeclarationPort{}, ErrInput
	}
	port.MinEdges = int(minValue)
	if string(fields["max_edges"]) != "null" {
		maxValue, err := rawInt(fields["max_edges"])
		if err != nil || maxValue < minValue {
			return DeclarationPort{}, ErrInput
		}
		value := int(maxValue)
		port.MaxEdges = &value
	}
	return port, nil
}

// duplicatePortKeys 防止同一侧出现两个等价出口，动态出口生成也依赖该唯一性。
// 重复键只在本侧数组内判定，避免出口与连线歧义。
func duplicatePortKeys(ports []DeclarationPort) bool {
	seen := map[string]bool{}
	for _, port := range ports {
		if seen[port.Key] {
			return true
		}
		seen[port.Key] = true
	}
	return false
}

// Schema 方言与本地引用的判定边界（五）：
// 三类 Schema 分别校验静态配置、解析完的输入值与执行输出。
// 根 Schema 必须是对象类型，且写明 additionalProperties 的关闭或字典形式。
// 出现 $schema 时必须是已冻结的 2020-12 方言，其他方言不宽松兼容。
// 出现 $id 即拒绝，因为声明不得对外声明身份或引入外部基址。
// $ref 必须以本地片段前缀开头，且能在同一 Schema 根内逐段解析。
// 片段按 JSON Pointer 分段定位，支持波浪线转义，不接受空段。
// 遍历全部嵌套对象与数组，任何一层出现外部引用都拒绝登记。
// 遍历深度有受管上限，防止小请求在登记期放大为深度递归。
// additionalProperties 为 false 时额外键在实例校验中一律拒绝。
// 数据字典形式必须是对象 Schema，不能是布尔真或任意正文。
// 根 required 决定必填项，default 由封存侧显式补齐，不由验证器自动写入。
// enum、minimum、maximum、minItems、maxItems 与条件子 Schema 属声明内容。
// 领域层不执行第三方 Schema 验证器，只检查方言、形状与引用边界。
// 节点运行前校验解析后的输入，节点成功前校验输出，任何失败不得返回假成功。
// 静态配置不能绑定变量；动态数据写在 inputs 表达式中。
// Schema 校验失败收敛为输入哨兵，不回显 Schema 正文或外部地址。
// 同一份声明的摘要覆盖三类 Schema，改动 Schema 必须新增组件版本。
// validateObjectSchema 要求 2020-12 对象 Schema 并逐一核验 $ref 只在同声明内可解析。
// 方言、根类型、额外属性与本地引用四项一起通过才算合法。
// 领域层不执行第三方验证器，只固定形状与引用边界。
func validateObjectSchema(raw json.RawMessage) error {
	root, err := strictObject(raw)
	if err != nil {
		return ErrInput
	}
	if schema, ok := root["$schema"]; ok {
		var name string
		if rawScalar(schema, &name) != nil || name != schemaDraft2020 {
			return ErrInput
		}
	}
	var kind string
	if rawScalar(root["type"], &kind) != nil || kind != "object" {
		return ErrInput
	}
	if !validAdditionalProperties(root["additionalProperties"]) {
		return ErrInput
	}
	if !scanLocalRefs(raw, root, 0) {
		return ErrInput
	}
	return nil
}

// validAdditionalProperties 只允许关闭额外键或明确的数据字典对象 Schema。
// 关闭额外属性或明确的数据字典对象 Schema 二选一。
// 布尔真与任意正文都不构成数据字典。
func validAdditionalProperties(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	if string(raw) == "false" {
		return true
	}
	var dictionary map[string]json.RawMessage
	if Decode(raw, &dictionary) != nil || dictionary == nil {
		return false
	}
	var kind string
	return rawScalar(dictionary["type"], &kind) == nil
}

// scanLocalRefs 遍历全部嵌套值；$id 与外部引用一律拒绝，片段必须在本 Schema 内可解析。
// 逐层遍历对象与数组，$id 与不可解析片段立即拒绝。
// 深度有受管上限，避免小请求在登记期放大为深度递归。
func scanLocalRefs(raw json.RawMessage, root map[string]json.RawMessage, depth int) bool {
	if depth > maxSchemaDepth {
		return false
	}
	var object map[string]json.RawMessage
	if Decode(raw, &object) == nil && object != nil {
		for key, value := range object {
			if key == "$id" {
				return false
			}
			if key == "$ref" {
				var ref string
				if rawScalar(value, &ref) != nil || !localFragment(root, ref) {
					return false
				}
			}
			if !scanLocalRefs(value, root, depth+1) {
				return false
			}
		}
		return true
	}
	var array []json.RawMessage
	if Decode(raw, &array) == nil {
		for _, item := range array {
			if !scanLocalRefs(item, root, depth+1) {
				return false
			}
		}
	}
	var scalar any
	return Decode(raw, &scalar) == nil
}

// localFragment 按 JSON Pointer 片段在同一声明的 Schema 根内逐段定位，不接受外部文件。
// 片段按 JSON Pointer 逐段定位，支持波浪线转义。
// 外部文件、网络基址与相对文件引用都不接受。
func localFragment(root map[string]json.RawMessage, ref string) bool {
	if !strings.HasPrefix(ref, "#/") {
		return false
	}
	segments := strings.Split(strings.TrimPrefix(ref, "#/"), "/")
	current := root
	for i, segment := range segments {
		key := strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
		value, ok := current[key]
		if !ok || len(value) == 0 {
			return false
		}
		if i == len(segments)-1 {
			return true
		}
		var next map[string]json.RawMessage
		if Decode(value, &next) != nil || next == nil {
			return false
		}
		current = next
	}
	return false
}

// 绑定、控件、规则与解码辅助的边界（六）：
// bindings 是数组，空数组合法；每项恰含 path、kinds、many、action_required。
// path 使用 JSON Pointer 形式，列表项路径以通配段结束表示遍历扩展。
// kinds 的资源种类由权威资源目录枚举核验，不接受模型凭据或部署地址。
// many 与 action_required 必须是布尔，不接受字符串或数字替代。
// ui 是数组，按顺序渲染控件；空数组合法，widget 必须是已登记枚举。
// ui 可加 help 与 visible_when，其他键不降级忽略。
// visible_when 恰含 path 与 equals，只控制显示，不替代 Schema 校验。
// rules 是不重复的规则键数组，空数组合法，未知规则键拒绝注册。
// 规则引用实现内已登记的跨字段或图级规则，声明内不得插入代码。
// strictObject 严格解码对象，拒绝重复键、尾随正文、null 与非对象。
// exactObject 在严格解码之上要求键集合与白名单完全一致。
// rawScalar 用同一解码器读取标量，确保字符串、整数与布尔不隐式转换。
// rawArray 读取数组且不把 nil 当作空数组，避免缺省被误判为已声明。
// rawInt 以精确十进制读取非负整数，拒绝小数、指数、前导零与符号。
// 所有辅助函数只返回具名哨兵，调用方按同一失败语义收敛。
// 失败登记不插入不可变版本、不切换当前指针、不推进目录修订。
// 本组规则与目录分页、可用性、代码节点、工具节点、实例与批查逐项对齐。
// 声明解析收口（八）
// 所有解析辅助只返回具名哨兵或合法投影。
// 失败登记不插入版本、不切指针、不推进修订。
// 缺任一权威结论时收敛为依赖哨兵。
// 本文件不导入基础设施、传输或引导包。
// 不出现连接池、跨库 Schema 引用或跨领域连接。
// 不引入新依赖，只复用标准库与本包既有规则。
// 规则变更必须同步评审声明语法版本。
// 补充边界：声明语法（九）
// 本文件不注册候选入口或在线下架入口。
// 所有失败语义可由表驱动假权威复验。
// 规则变更与目录修订不得互相推断。
// 缺任一权威结论时收敛为依赖哨兵，不返回部分可用或假成功。
// parseDeclarationBindings 校验资源指针、资源种类与布尔开关；不接受凭据或地址正文。
// 资源种类由权威目录枚举核验，不接受凭据或连接正文。
// 布尔开关必须是真布尔，不接受字符串或数字替代。
func parseDeclarationBindings(raw json.RawMessage, authority DeclarationAuthority) ([]DeclarationBinding, error) {
	list, err := rawArray(raw)
	if err != nil {
		return nil, err
	}
	bindings := []DeclarationBinding{}
	for _, item := range list {
		fields, err := exactObject(item, []string{"path", "kinds", "many", "action_required"})
		if err != nil {
			return nil, err
		}
		var binding DeclarationBinding
		var kinds []string
		if rawScalar(fields["path"], &binding.Path) != nil || !refPathRef.MatchString(binding.Path) ||
			rawScalar(fields["kinds"], &kinds) != nil ||
			rawScalar(fields["many"], &binding.Many) != nil ||
			rawScalar(fields["action_required"], &binding.ActionRequired) != nil {
			return nil, ErrInput
		}
		for _, kind := range kinds {
			if !authority.ResourceKind(kind) {
				return nil, ErrInput
			}
		}
		binding.Kinds = kinds
		bindings = append(bindings, binding)
	}
	return bindings, nil
}

// parseDeclarationControls 只接受已登记控件枚举与合法的显示联动字段。
// 控件按顺序渲染，widget 必须是已登记枚举。
// visible_when 只控制显示，不替代 Schema 校验。
func parseDeclarationControls(raw json.RawMessage) ([]DeclarationControl, error) {
	list, err := rawArray(raw)
	if err != nil {
		return nil, err
	}
	controls := []DeclarationControl{}
	for _, item := range list {
		fields, err := strictObject(item)
		if err != nil {
			return nil, err
		}
		var control DeclarationControl
		if rawScalar(fields["path"], &control.Path) != nil || !refPathRef.MatchString(control.Path) ||
			rawScalar(fields["label"], &control.Label) != nil ||
			rawScalar(fields["widget"], &control.Widget) != nil ||
			!slices.Contains(uiWidgets, control.Widget) {
			return nil, ErrInput
		}
		for key := range fields {
			if !slices.Contains([]string{"path", "label", "widget", "help", "visible_when"}, key) {
				return nil, ErrInput
			}
		}
		if _, ok := fields["visible_when"]; ok {
			when, err := exactObject(fields["visible_when"], []string{"path", "equals"})
			if err != nil || when == nil {
				return nil, ErrInput
			}
		}
		controls = append(controls, control)
	}
	return controls, nil
}

// parseDeclarationRules 要求规则键不重复且全部由受审权威登记，声明内不得插入代码。
// 规则键不重复且全部已登记，声明内不得插入代码。
func parseDeclarationRules(raw json.RawMessage, d *Declaration, authority DeclarationAuthority) error {
	list, err := rawArray(raw)
	if err != nil {
		return err
	}
	for _, item := range list {
		var key string
		if rawScalar(item, &key) != nil || !authority.Rule(key) || slices.Contains(d.Rules, key) {
			return ErrInput
		}
		d.Rules = append(d.Rules, key)
	}
	return nil
}

// strictObject 严格解码对象，拒绝重复键、尾随正文、null 与非对象输入。
// 严格解码拒绝重复键、尾随正文、null 与非对象。
func strictObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if Decode(raw, &fields) != nil || fields == nil {
		return nil, ErrInput
	}
	return fields, nil
}

// exactObject 在严格解码之上要求键集合与白名单完全一致，不宽松忽略未知字段。
// 键集合必须与白名单完全一致，不宽松忽略未知字段。
func exactObject(raw json.RawMessage, keys []string) (map[string]json.RawMessage, error) {
	fields, err := strictObject(raw)
	if err != nil || len(fields) != len(keys) {
		return nil, ErrInput
	}
	for _, key := range keys {
		if _, ok := fields[key]; !ok {
			return nil, ErrInput
		}
	}
	return fields, nil
}

// rawScalar 用同一严格解码器读取标量，确保字符串、整数和布尔不被隐式转换。
// 字符串、整数与布尔用同一解码器读取，禁止隐式转换。
func rawScalar(raw json.RawMessage, target any) error {
	return Decode(raw, target)
}

// rawArray 读取数组；空数组是合法声明，nil 数组不是。
// 空数组合法，nil 数组不合法，避免缺省被误判为已声明。
func rawArray(raw json.RawMessage) ([]json.RawMessage, error) {
	var list []json.RawMessage
	if Decode(raw, &list) != nil || list == nil {
		return nil, ErrInput
	}
	return list, nil
}

// rawInt 以精确十进制读取非负整数，不接受小数、指数或布尔。
// 精确十进制读取非负整数，拒绝小数、指数、前导零与符号。
func rawInt(raw json.RawMessage) (int64, error) {
	var number json.Number
	if Decode(raw, &number) != nil {
		return 0, ErrInput
	}
	text := number.String()
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 || strconv.FormatInt(value, 10) != text {
		return 0, ErrInput
	}
	return value, nil
}
