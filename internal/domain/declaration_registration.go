package domain

import (
	"encoding/json"
	"strconv"
)

// 本文件把「登记即发布」表达为纯领域事务：比较目录修订、插入不可变版本、切换当前
// 指针、推进修订并登记原键回执。目录库的连接、事务与角色不由领域层持有。
// 已发布执行契约没有原地改写或物理删除入口；描述由独立列读取，不进入执行摘要。

// 登记成功的线规常量；状态与位置按已登记契约给出，不新造编号。
const (
	catalogCreatedStatus   = "201"
	catalogLocationPrefix  = "/internal/v1/workflow-components/"
	catalogVersionsSegment = "/versions/"
	catalogInitialRevision = "1"
)

// DeclarationKey 是目录主键；同一类型升级必须新增版本，不覆盖 @1。
type DeclarationKey struct {
	Type        string
	NodeVersion string
}

// CatalogState 是目录事务当前状态的纯内存投影，不缓存授权或可用性结论。
type CatalogState struct {
	Revision string
	Sequence int64
	Versions map[DeclarationKey]Declaration
	Current  map[string]string
	Replays  map[string]registerRecord
}

// registerRecord 保存原键与规范化请求摘要；同键异参不得复用原回执。
type registerRecord struct {
	RequestDigest string
	Receipt       CatalogReceipt
}

// RegisterRequest 的修订期望来自维护身份读取的同域目录修订，不由声明自行填写。
type RegisterRequest struct {
	IdempotencyKey           string
	ExpectedRegistryRevision string
	Declaration              json.RawMessage
}

// CatalogReceipt 只回显状态、Location 与推进后的目录修订，不含声明正文或用途说明。
type CatalogReceipt struct {
	Status           string
	Location         string
	RegistryRevision string
	ContractDigest   string
}

// NewCatalogState 建立空目录；空目录的修订仍是非空字符串，不能据此推断已授权。
// 空目录修订仍非空，不能据此推断已授权或环境就绪。
func NewCatalogState() CatalogState {
	return CatalogState{
		Revision: catalogInitialRevision,
		Sequence: 1,
		Versions: map[DeclarationKey]Declaration{},
		Current:  map[string]string{},
		Replays:  map[string]registerRecord{},
	}
}

// 登记即发布的事务边界（二）：
// 顺序固定为先验原键，再验声明、修订与版本占用，最后一次性提交。
// 原键命中且规范化请求摘要一致时返回原 201 回执与 Location。
// 原键命中但摘要不一致时返回重放冲突，不改写目录或清除当前指针。
// 版本占用与目录修订冲突都收敛为状态冲突哨兵，由传输层映射 409001。
// 冲突不插入半成功条目，也不推进目录修订。
// 已发布执行契约没有原地改写或物理删除入口。
// 升级必须新增 node_version，历史画布按确切版本与摘要读回。
// 比较的期望修订来自维护身份读取的同域目录修订，不由声明填写。
// 声明内出现 registry_revision 属于未知顶层键，登记期即被拒绝。
// 提交在同一目录事务内写入不可变版本、切换当前指针与推进修订。
// 三个事实必须一起可见；缺少任一个都不算登记成功。
// 目录可见不等于可用或获权，授权与可用性不随登记静态化。
// 用途说明以独立列为准，不在 jsonb 重复存储，也不进入执行摘要。
// 修改用途说明不产生新组件版本，也不改变已封存的执行契约摘要。
// 回执只给状态、Location 与推进后的目录修订，不回显声明正文。
// 维护身份可读取当前目录修订，不取得员工可用性权限。
// 首期不开放在线下架；下架不注册、不授权，旧路径与直写不得绕过。
// 登记新版本可切换发现指针，但不得隐式下架既有版本。
// 权限撤销、环境停用、处理器不可用仍按各权威即时生效。
// 领域层不持有连接、事务、角色或缓存，也不发起外部调用。
// 判定细节补充：事务原子性（四）
// 提交前的每个失败分支都不改写状态，因此没有半成功条目。
// 修订比较使用字符串精确相等，不接受前缀、范围或模糊匹配。
// 发现指针只在同一事务内切换，不与插入分离可见。
// 修订推进与回执登记一起完成，重放不会二次推进。
// 版本占用按类型与版本组合判定，不同类型允许同版本。
// 已发布声明不可覆盖，目录修订不由组件声明自行填写。
// 维护身份读取当前修订，不取得员工可用性权限。
// 首期不注册在线下架入口，旧路径与直写不得绕过。
// RegisterComponentVersion 是登记事务的领域规则：先验原键，再验声明、修订与版本占用。
// 任一步失败都不写入状态，因此不会留下半成功条目或失效的当前指针。
// 先验原键，再验声明、修订与版本占用，最后一次性提交。
// 冲突不插入半成功条目，也不清除当前发现指针。
func RegisterComponentVersion(state *CatalogState, req RegisterRequest,
	authority DeclarationAuthority) (CatalogReceipt, error) {
	if state == nil || req.IdempotencyKey == "" || req.ExpectedRegistryRevision == "" {
		return CatalogReceipt{}, ErrInput
	}
	digest, err := registerRequestDigest(req)
	if err != nil {
		return CatalogReceipt{}, err
	}
	if prior, ok := state.Replays[req.IdempotencyKey]; ok {
		if prior.RequestDigest != digest {
			return CatalogReceipt{}, ErrReplay
		}
		return prior.Receipt, nil
	}
	declaration, err := ParseDeclaration(req.Declaration, authority)
	if err != nil {
		return CatalogReceipt{}, err
	}
	if state.Revision != req.ExpectedRegistryRevision {
		return CatalogReceipt{}, ErrState
	}
	key := DeclarationKey{declaration.Type, declaration.NodeVersion}
	if _, exists := state.Versions[key]; exists {
		return CatalogReceipt{}, ErrState
	}
	receipt := commitRegistration(state, req.IdempotencyKey, digest, key, declaration)
	return receipt, nil
}

// 摘要与只读投影的边界（三）：
// 幂等摘要覆盖目标路径条件修订与规范化声明，不含令牌或追踪头。
// 规范化先复用严格解码，再走 Canonical 保证键顺序与数字表示稳定。
// 同一原键同参必然得到同一摘要，换令牌或重启不改变键域。
// 同一原键异参不复用原回执，也不二次推进目录修订。
// 摘要不覆盖用途说明以外的展示字段以外的可变环境状态。
// PublishedDeclaration 只返回副本，调用方不能借投影改写目录。
// PublishedDescription 只从独立列提供用途说明，供列表与属性面板展示。
// CurrentVersion 是发现指针的只读投影，不证明可用或已授权。
// 历史精确读取按确切类型与版本，不取得目录枚举权。
// 空目录的修订仍是非空字符串，不能据此推断已授权或环境已就绪。
// 缺项、未知主键与摘要不符分别收敛为输入、未找到与状态冲突哨兵。
// 全部失败语义都沿用具名哨兵，领域层不构造第二套错误框架。
// registerRequestDigest 覆盖规范化请求与条件修订，不含令牌或追踪头。
// 摘要覆盖规范化声明与条件修订，不含令牌或追踪头。
// 同键同参摘要稳定，同键异参不复用原回执。
func registerRequestDigest(req RegisterRequest) (string, error) {
	if _, err := strictObject(req.Declaration); err != nil {
		return "", ErrInput
	}
	canonical, err := Canonical(req.Declaration)
	if err != nil {
		return "", err
	}
	return Digest([]any{canonical, req.ExpectedRegistryRevision}), nil
}

// commitRegistration 在全部前置条件通过后一次性写入三个事实，并推进目录修订。
// 不可变版本、发现指针与修订推进在同一事务内一起可见。
func commitRegistration(state *CatalogState, key string, digest string,
	declarationKey DeclarationKey, declaration Declaration) CatalogReceipt {
	state.Versions[declarationKey] = declaration
	state.Current[declaration.Type] = declaration.NodeVersion
	state.Sequence++
	state.Revision = strconv.FormatInt(state.Sequence, 10)
	receipt := CatalogReceipt{
		Status: catalogCreatedStatus,
		Location: catalogLocationPrefix + declarationKey.Type + catalogVersionsSegment +
			declarationKey.NodeVersion,
		RegistryRevision: state.Revision,
		ContractDigest:   declaration.Digest,
	}
	state.Replays[key] = registerRecord{RequestDigest: digest, Receipt: receipt}
	return receipt
}

// PublishedDeclaration 按确切主键读取不可变版本；只返回副本，调用方不能改写目录。
// 只返回副本，调用方不能借投影改写目录。
func PublishedDeclaration(state CatalogState, key DeclarationKey) (Declaration, error) {
	declaration, ok := state.Versions[key]
	if !ok {
		return Declaration{}, ErrNotFound
	}
	return declaration, nil
}

// PublishedDescription 只从独立列提供用途说明；列表与属性面板展示它，执行摘要不读它。
// 用途说明只从独立列读取，供列表与属性面板展示。
func PublishedDescription(state CatalogState, key DeclarationKey) (string, error) {
	declaration, err := PublishedDeclaration(state, key)
	if err != nil {
		return "", err
	}
	return declaration.Description, nil
}

// CurrentVersion 是发现指针的只读投影；历史画布仍按确切版本回读。
// 发现指针不证明可用或已授权，历史画布仍按确切版本回读。
func CurrentVersion(state CatalogState, componentType string) (string, error) {
	version, ok := state.Current[componentType]
	if !ok {
		return "", ErrNotFound
	}
	return version, nil
}
