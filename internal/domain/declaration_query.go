package domain

import (
	"fmt"
	"slices"
	"strings"
)

// 本文件实现目录读取与可用性分离：列表按 type ASC、每页重新判权、游标固定目录修订；
// 可用性把目录、处理器、环境、授权与沙箱分别判定，任一必需项失败只给 DISABLED。
// 权威未知与检查类别不符收敛为具名依赖哨兵，由传输层映射为已登记的六位码。

// 分页与检查结果的固定枚举；数值边界一律具名，避免改变线规上限。
const (
	defaultPageLimit     = 5 * 10
	maxPageLimit         = defaultPageLimit * 2
	checkPass            = "PASS"
	checkFail            = "FAIL"
	checkNotApplicable   = "NOT_APPLICABLE"
	availabilityEnabled  = "AVAILABLE"
	availabilityDisabled = "DISABLED"
)

// CatalogCursor 固定目录修订、筛选、调用人与环境；跨页漂移必须从第一页重读。
type CatalogCursor struct {
	Revision  string
	AfterType string
	Mode      string
	Scope     Scope
}

// ComponentItem 的可用性来自实时探测，可发现但不可用仍显示且带可披露原因。
type ComponentItem struct {
	Type            string
	NodeVersion     string
	Title           string
	Description     string
	Availability    string
	Reason          string
	ContractDigest  string
	SandboxRequired bool
}

// CatalogPage 只含当前可发现的每类型一个已发布版本与下一页游标。
type CatalogPage struct {
	RegistryRevision string
	Items            []ComponentItem
	NextCursor       *CatalogCursor
}

// PageAvailability 是实时权威的只读结论，领域层不由目录已发布推导可运行。
type PageAvailability struct {
	Availability string
	Reason       string
}

// PageAuthority 每页重新判权并逐项探测；不可用、撤权或权威未知都不能返回空列表代替。
type PageAuthority interface {
	Authorize(scope Scope, cursor *CatalogCursor) error
	Probe(key DeclarationKey, digest string) (PageAvailability, error)
}

// ListComponentsRequest 的作用域来自已校验身份，不接受请求体自报租户或环境。
type ListComponentsRequest struct {
	Scope  Scope
	Mode   string
	Limit  int
	Cursor *CatalogCursor
}

// 目录分页与可用性的分离（二）：
// 列表只返回当前可发现的每类型一个已发布版本，按 type 升序。
// 历史版本不在列表中出现，但可按确切版本与摘要精确读回。
// 每页重新判权，撤权后立即生效，不复用上一页授权结论。
// 游标固定目录修订、筛选、调用人与环境，任一漂移都从第一页重读。
// 修订漂移在领域层收敛为输入哨兵，传输层按非法参数分档。
// 授权权威不可用时收敛为授权依赖哨兵，不返回空列表伪装成功。
// 实时探测不可用的组件仍显示在列表中，并给出可披露原因。
// 不可用但可发现不得标为可运行，禁止新增、试运行与发布。
// limit 使用协议默认值并拒绝越界规模，不静默放大判权范围。
// 下一页游标只含修订、末类型、模式与作用域，不含请求正文。
// 分页不缓存可用结论，也不从历史 PASS 推导当前可用。
// 环境未就绪时显示原因；处理器不兼容时同样显示原因。
// 目录可见不等于已授权，封存与执行不能靠目录已发布放行。
// 领域层不发起网络调用，权威判权与探测由注入端口给出。
// 判定细节补充：分页与回包（四）
// 页内每项都单独探测，不以上一项结果代替整页结论。
// 下一页游标只在仍有剩余条目时给出，避免空页循环。
// 游标取本页末类型作为起点，保持 type 升序的单调性。
// 每页判权使用请求作用域，不接受请求体自报租户或环境。
// 模式与作用域绑定游标，换模式或换环境都视为漂移。
// 修订漂移在领域层收敛为输入哨兵，传输层按非法参数分档。
// 授权权威不可用收敛为授权依赖哨兵，不返回混合修订数据。
// 实时探测结论不缓存，权限撤销与环境停用即时生效。
// 列表不返回组件 Schema，Schema 由确切版本读取给出。
// 可用性结论不代表某一 DSL 所绑定资源已获授权。
// 检查类别不符与权威未知都收敛为具名依赖哨兵。
// 四类必需检查缺一即不可判定，不返回部分可用。
// 分页与可用性收口（五）
// 可用性与可发现性是两种独立结论。
// 列表展示原因但不展示权威内部错误。
// 检查类别不符不降级为 DISABLED 的成功回包。
// 授权类别问题给授权依赖哨兵，其余给普通依赖哨兵。
// 摘要精确读取不取得枚举权，也不回显摘要原文。
// 引擎修订与目录修订都非空才报告可用性。
// 所有结论都可由注入的假权威复验。
// 领域层不缓存结论、不发起网络调用、不新建错误码。
// 分页与可用性都不改变目录状态。
// 失败语义再确认（六）
// 判权失败沿用注入端口返回的具名哨兵。
// 修订漂移从第一页重读，不返回混合修订。
// 摘要不符不回显期望值，也不改写当前指针。
// 探测结果未知不伪装为空列表或全部通过。
// 沙箱类别不符与检查类别不符同一收敛路径。
// 四项必需检查不给 NOT_APPLICABLE。
// 原因文本固定，不含源码、密钥或权威原文。
// 回包只给可披露结论，原因链不进响应正文。
// 领域层不新建六位码或第二套错误框架。
// 每页判权与逐项探测均可用假权威复验。
// 目录状态、环境状态与授权结论彼此分离。
// 本组规则不改写历史目录修订。
// 补充边界：读取与探测（七）
// 目录修订推进只由登记事务负责。
// 本组规则不注册候选入口或在线下架入口。
// 每页判权顺序固定为验权、游标、逐项探测。
// 回包结论按现时环境给出，不作缓存。
// 检查类别不符不返回部分可用。
// 所有数值边界与枚举均具名常量。
// ListComponents 按 type ASC 返回当前发现版本；每页重新判权，游标与修订不符时失败关闭。
// 每页重新判权，游标漂移从第一页重读。
// 不可用但可发现仍显示原因，不标为可运行。
func ListComponents(state CatalogState, req ListComponentsRequest,
	authority PageAuthority) (CatalogPage, error) {
	if authority == nil {
		return CatalogPage{}, ErrAuthUnavailable
	}
	limit, err := pageLimit(req.Limit)
	if err != nil {
		return CatalogPage{}, err
	}
	if err = checkCursor(req, state.Revision); err != nil {
		return CatalogPage{}, err
	}
	if err = authority.Authorize(req.Scope, req.Cursor); err != nil {
		return CatalogPage{}, err
	}
	keys := discoverableKeys(state, req)
	page := CatalogPage{RegistryRevision: state.Revision, Items: []ComponentItem{}}
	for _, key := range keys {
		if len(page.Items) == limit {
			break
		}
		item, err := buildComponentItem(state, key, authority)
		if err != nil {
			return CatalogPage{}, err
		}
		page.Items = append(page.Items, item)
	}
	if len(keys) > len(page.Items) && len(page.Items) != 0 {
		last := page.Items[len(page.Items)-1]
		next := CatalogCursor{Revision: state.Revision, AfterType: last.Type,
			Mode: req.Mode, Scope: req.Scope}
		page.NextCursor = &next
	}
	return page, nil
}

// pageLimit 使用协议默认值并拒绝越界规模，不静默放大每页判权范围。
// 协议默认值与上限都具名，越界规模不静默放大判权范围。
func pageLimit(limit int) (int, error) {
	if limit == 0 {
		return defaultPageLimit, nil
	}
	if limit < 0 || limit > maxPageLimit {
		return 0, ErrInput
	}
	return limit, nil
}

// checkCursor 检查修订、筛选、调用人与环境不漂移；该错误由传输层映射为非法参数。
// 修订、模式、调用人与环境任一漂移都收敛为输入哨兵。
func checkCursor(req ListComponentsRequest, revision string) error {
	cursor := req.Cursor
	if cursor == nil {
		return nil
	}
	if cursor.Revision != revision || cursor.Mode != req.Mode || cursor.Scope != req.Scope {
		return ErrInput
	}
	return nil
}

// discoverableKeys 只列出当前指针指向的已发布版本，按类型字节序升序且不含历史版本。
// 只列当前指针的已发布版本，按类型字节序升序。
// 历史版本不出现在列表中，仍支持精确读回。
func discoverableKeys(state CatalogState, req ListComponentsRequest) []DeclarationKey {
	types := []string{}
	for componentType := range state.Current {
		types = append(types, componentType)
	}
	slices.Sort(types)
	after := ""
	if req.Cursor != nil {
		after = req.Cursor.AfterType
	}
	keys := []DeclarationKey{}
	for _, componentType := range types {
		if componentType <= after {
			continue
		}
		version := state.Current[componentType]
		key := DeclarationKey{componentType, version}
		if _, ok := state.Versions[key]; ok {
			keys = append(keys, key)
		}
	}
	return keys
}

// buildComponentItem 逐项实时探测；不可用原因使用固定诊断，不回显权威原文。
// 逐项实时探测，原因使用固定诊断，不回显权威原文。
// 探测失败不返回空列表伪装成功。
func buildComponentItem(state CatalogState, key DeclarationKey, authority PageAuthority) (ComponentItem, error) {
	declaration, err := PublishedDeclaration(state, key)
	if err != nil {
		return ComponentItem{}, err
	}
	probe, err := authority.Probe(key, declaration.Digest)
	if err != nil {
		return ComponentItem{}, err
	}
	if probe.Availability != availabilityEnabled && probe.Availability != availabilityDisabled {
		return ComponentItem{}, ErrUnavailable
	}
	if probe.Availability == availabilityDisabled && strings.TrimSpace(probe.Reason) == "" {
		return ComponentItem{}, ErrUnavailable
	}
	return ComponentItem{
		Type: key.Type, NodeVersion: key.NodeVersion, Title: declaration.Title,
		Description: declaration.Description, Availability: probe.Availability,
		Reason: probe.Reason, ContractDigest: declaration.Digest,
		SandboxRequired: declaration.SandboxRequired,
	}, nil
}

// 精确读取与可用性回包的边界（三）：
// Engine 必须提供 contract_digest，缺失时按依赖哨兵失败关闭。
// BFF 可选提供摘要，提供时仍须与不可变声明的执行摘要精确吻合。
// 摘要不符属于状态冲突，不回显期望摘要或声明正文。
// Engine 只读明确版本和摘要，不取得目录枚举权。
// 可用性查询不接受调用方传入的 sandbox_required。
// 沙箱是否必需由确切声明与安全策略推导，所有代码组件均须检查。
// 目录、处理器、环境、授权四项必需检查只接受 PASS 或 FAIL。
// 沙箱必需时只接受 PASS 或 FAIL，不要求沙箱时只接受 NOT_APPLICABLE。
// 类别不符与权威未知收敛为授权或普通依赖哨兵，不返回部分可用。
// 任一必需项失败只给 DISABLED 与可披露原因，不给 AVAILABLE。
// 全部必需项通过才给 AVAILABLE，且不表示 DSL 所绑资源已获授权。
// 权威可判定性由注入端口确认，确认失败沿用原哨兵原因链。
// 结果只含可披露结论与固定诊断，不回显权威原文或凭据。
// ReadComponentVersion 按确切版本与摘要读取；Engine 必须提供摘要、且不取得目录枚举权。
// Engine 必须提供摘要，BFF 可选；摘要不符是状态冲突。
// 精确读取不取得目录枚举权。
func ReadComponentVersion(state CatalogState, key DeclarationKey, digest string, engine bool) (Declaration, error) {
	declaration, err := PublishedDeclaration(state, key)
	if err != nil {
		return Declaration{}, err
	}
	if engine && digest == "" {
		return Declaration{}, ErrUnavailable
	}
	if digest != "" && digest != declaration.Digest {
		return Declaration{}, ErrState
	}
	return declaration, nil
}

// ComponentChecks 的四项必需检查与沙箱检查各自给结论；不接受部分可用。
type ComponentChecks struct {
	Catalog       string
	Handler       string
	Environment   string
	Sandbox       string
	Authorization string
}

// AvailabilityQuery 不携带调用方传入的 sandbox_required，该值只由确切声明与安全策略推导。
type AvailabilityQuery struct {
	RegistryRevision string
	EngineRevision   string
	Declaration      Declaration
	ContractDigest   string
	Checks           ComponentChecks
}

// AvailabilityResult 只报告可披露结论；目录已发布、单实例或历史 PASS 都不能代替本回包。
type AvailabilityResult struct {
	RegistryRevision string
	EngineRevision   string
	Availability     string
	SandboxRequired  bool
	Checks           ComponentChecks
	Reason           string
}

// AvailabilityAuthority 只确认权威可判定性；未知由注入端口给出具名哨兵。
type AvailabilityAuthority interface {
	Confirm(query AvailabilityQuery) error
}

// CheckAvailability 先确认权威，再核对摘要与检查类别；类别不符收敛为依赖哨兵。
// 先确认权威可判定性，再核对摘要与检查类别。
// 沙箱是否必需由确切声明推导，不由调用方传入。
func CheckAvailability(query AvailabilityQuery, authority AvailabilityAuthority) (AvailabilityResult, error) {
	if authority == nil {
		return AvailabilityResult{}, ErrAuthUnavailable
	}
	if err := authority.Confirm(query); err != nil {
		return AvailabilityResult{}, fmt.Errorf("可用性权威未确认: %w", err)
	}
	if query.ContractDigest == "" || query.ContractDigest != query.Declaration.Digest ||
		strings.TrimSpace(query.RegistryRevision) == "" || strings.TrimSpace(query.EngineRevision) == "" {
		return AvailabilityResult{}, ErrState
	}
	required := query.Declaration.SandboxRequired
	if err := checkCategories(query.Checks, required); err != nil {
		return AvailabilityResult{}, err
	}
	return availabilityVerdict(query, required), nil
}

// checkCategories 区分授权类别不符与其余依赖类别不符，分别给两种具名依赖哨兵。
// 授权类别不符与普通依赖类别不符分别给两种具名哨兵。
func checkCategories(checks ComponentChecks, required bool) error {
	if !passOrFail(checks.Authorization) {
		return ErrAuthUnavailable
	}
	for _, value := range []string{checks.Catalog, checks.Handler, checks.Environment} {
		if !passOrFail(value) {
			return ErrUnavailable
		}
	}
	if required && !passOrFail(checks.Sandbox) {
		return ErrUnavailable
	}
	if !required && checks.Sandbox != checkNotApplicable {
		return ErrUnavailable
	}
	return nil
}

// passOrFail 是四项必需检查的唯一合法枚举；NOT_APPLICABLE 在这里意味着类别不符。
// 四项必需检查只接受 PASS 或 FAIL，NOT_APPLICABLE 属类别不符。
func passOrFail(value string) bool {
	return value == checkPass || value == checkFail
}

// availabilityVerdict 只在全部必需项通过时给 AVAILABLE，否则带可披露原因给 DISABLED。
// 全部必需项通过才 AVAILABLE，否则带可披露原因给 DISABLED。
func availabilityVerdict(query AvailabilityQuery, required bool) AvailabilityResult {
	result := AvailabilityResult{
		RegistryRevision: query.RegistryRevision, EngineRevision: query.EngineRevision,
		Availability: availabilityDisabled, SandboxRequired: required, Checks: query.Checks,
	}
	for _, check := range []struct {
		name, value string
	}{
		{"目录", query.Checks.Catalog}, {"处理器", query.Checks.Handler},
		{"环境", query.Checks.Environment}, {"授权", query.Checks.Authorization},
	} {
		if check.value != checkPass {
			result.Reason = check.name + "检查未通过"
			return result
		}
	}
	if required && query.Checks.Sandbox != checkPass {
		result.Reason = "沙箱检查未通过"
		return result
	}
	result.Availability = availabilityEnabled
	return result
}
