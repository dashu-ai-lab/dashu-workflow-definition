// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// lessKey 按 (kind, resource_id, version, action 或空串) 比较 UTF-8 字节序。
// 按依赖键字节序比较。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func lessKey(a, b DependencyKey) bool {
	if a.Kind != b.Kind {
		return a.Kind < b.Kind
	}
	if a.Resource != b.Resource {
		return a.Resource < b.Resource
	}
	if a.Version != b.Version {
		return a.Version < b.Version
	}
	return a.Action < b.Action
}

// lessPath 逐段比较 UTF-8 字节序，前缀较短者先；重复路径由调用方拒绝。
// 按路径逐段字节序比较。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func lessPath(a, b []string) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// sortKeys 就地按字节序排序并去重节点依赖键，不改变已封存数组的内部语义。
// 排序并去重节点依赖键。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sortKeys(items []DependencyKey) []DependencyKey {
	sort.Slice(items, func(i, j int) bool { return lessKey(items[i], items[j]) })
	out := items[:0]
	for _, k := range items {
		if len(out) == 0 || lessKey(out[len(out)-1], k) {
			out = append(out, k)
		}
	}
	return out
}

// sortManifest 合并全局同键且内容一致的项；同键而摘要不同拒绝封存。
// 合并同键一致项并拒绝矛盾摘要。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sortManifest(items []ManifestItem) ([]ManifestItem, error) {
	sort.Slice(items, func(i, j int) bool { return lessKey(items[i].DependencyKey, items[j].DependencyKey) })
	out := make([]ManifestItem, 0, len(items))
	for _, item := range items {
		if len(out) != 0 && !lessKey(out[len(out)-1].DependencyKey, item.DependencyKey) {
			last := out[len(out)-1]
			if last.Interface != item.Interface || last.Artifact != item.Artifact {
				return nil, domain.ErrState
			}
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// sortLocks 按 node_path 字节序排序；重复路径（含同路径不同摘要）返回状态冲突。
// 按 node_path 排序并拒绝重复路径。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sortLocks(locks []ComponentLock) ([]ComponentLock, error) {
	sort.Slice(locks, func(i, j int) bool { return lessPath(locks[i].NodePath, locks[j].NodePath) })
	for i := 1; i < len(locks); i++ {
		if sameParent(locks[i-1].NodePath, locks[i].NodePath) {
			return nil, domain.ErrState
		}
	}
	return locks, nil
}

// sortAttribution 对归因按路径排序、每节点键数组按字节序排序并去重。
// 排序归因并规范每节点键数组。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sortAttribution(items []NodeAttribution) ([]NodeAttribution, error) {
	sort.Slice(items, func(i, j int) bool { return lessPath(items[i].NodePath, items[j].NodePath) })
	for i := 1; i < len(items); i++ {
		if sameParent(items[i-1].NodePath, items[i].NodePath) {
			return nil, domain.ErrState
		}
	}
	for i := range items {
		items[i].DependencyKeys = sortKeys(items[i].DependencyKeys)
		if items[i].DependencyKeys == nil {
			items[i].DependencyKeys = []DependencyKey{}
		}
	}
	return items, nil
}

// manifestFromPlan 按同一套能力事实生成锁、清单与逐节点归因。
// 锁与键均按字节序对账；父容器不继承子节点依赖，空归因项不得遗漏。
// 由同一套能力事实生成锁、清单与归因。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func manifestFromPlan(plan Plan, facts []CapabilityFact) (SealedManifest, []domain.Issue, error) {
	m := SealedManifest{Schema: plan.Schema,
		Locks: []ComponentLock{}, Manifest: []ManifestItem{}, Attribution: []NodeAttribution{}}
	index := map[CapabilityRequest]CapabilityFact{}
	for _, f := range facts {
		index[f.Request] = f
	}
	seen := map[string]bool{}
	for _, n := range plan.Nodes {
		key := pathKey(n.Path)
		if seen[key] {
			return SealedManifest{}, nil, domain.ErrState
		}
		seen[key] = true
		request := CapabilityRequest{Type: n.Type, Version: n.Version, Digest: n.ContractDigest}
		f, ok := index[request]
		if !ok || f.Contract != n.ContractDigest || n.ContractDigest == "" {
			return SealedManifest{}, nil, domain.ErrUnavailable
		}
		m.Locks = append(m.Locks, ComponentLock{NodePath: append([]string{}, n.Path...),
			Type: n.Type, NodeVersion: n.Version, ContractDigest: f.Contract,
			Standalone: n.Standalone})
		attr := NodeAttribution{NodePath: append([]string{}, n.Path...),
			DependencyKeys: append([]DependencyKey{}, n.Keys...)}
		m.Attribution = append(m.Attribution, attr)
		for _, k := range n.Keys {
			m.Manifest = append(m.Manifest, ManifestItem{DependencyKey: k})
		}
	}
	items, err := sortManifest(m.Manifest)
	if err != nil {
		return SealedManifest{}, nil, err
	}
	m.Manifest = items
	m.Locks, err = sortLocks(m.Locks)
	if err != nil {
		return SealedManifest{}, nil, err
	}
	m.Attribution, err = sortAttribution(m.Attribution)
	if err != nil {
		return SealedManifest{}, nil, err
	}
	return m, reconcileAttribution(m), nil
}

// reconcileAttribution 核对每条归因键都在清单内、每项清单至少被一个节点引用。
// 漏锁、重复路径、多余锁或类型／版本不符都表现为 ERROR 而非截断清单。
// 对账归因键、清单引用与锁覆盖。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func reconcileAttribution(m SealedManifest) []domain.Issue {
	available := map[DependencyKey]bool{}
	for _, item := range m.Manifest {
		available[item.DependencyKey] = true
	}
	used := map[DependencyKey]bool{}
	paths := map[string]bool{}
	for _, lock := range m.Locks {
		paths[pathKey(lock.NodePath)] = true
	}
	var issues []domain.Issue
	if len(m.Locks) != len(m.Attribution) {
		issues = append(issues, errorIssue("/component_locks", "", "锁与归因数量不一致"))
	}
	for _, attr := range m.Attribution {
		if !paths[pathKey(attr.NodePath)] {
			issues = append(issues, errorIssue("/node_dependency_keys", "", "归因路径缺少对应锁"))
		}
		for _, k := range attr.DependencyKeys {
			if !available[k] {
				issues = append(issues, errorIssue("/dependency_manifest", "", "归因键不在本版清单内"))
			}
			used[k] = true
		}
	}
	for k := range available {
		if !used[k] {
			issues = append(issues, errorIssue("/dependency_manifest", "", "清单项未被任何节点引用"))
		}
	}
	return issues
}

// dependencyLimitIssues 在 1.1 去重后超过上限时给出 ERROR，不返回截断清单。
// 超限时给出 ERROR 而不截断清单。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func dependencyLimitIssues(m SealedManifest) []domain.Issue {
	if len(m.Manifest) <= maxDependencies {
		return nil
	}
	return []domain.Issue{errorIssue("/dependency_manifest", "", "去重后依赖超出本版上限")}
}

// manifestDigest 对完整 SealedManifest 的规范化 UTF-8 取摘要；layout 不参与。
// 计算封存清单摘要。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// manifest_digest 只覆盖规范 DSL 之外的锁、清单与归因，layout 不计入。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) manifestDigest(m SealedManifest) (string, error) {
	return digest(m)
}

// definitionDigest 对已补齐默认值的规范 DSL 取摘要，不加入布局或回执字段。
// 计算完整规范 DSL 摘要。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 历史 1.0 沿用原摘要算法与内容，不补锁、不重算、不背填旧摘要。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) definitionDigest(raw json.RawMessage) (string, error) {
	return digest(raw)
}

// legacyDigests 按历史 1.0 口径计算双摘要；读取历史版本时不重算、不补锁。
// 按 1.0 原口径计算双摘要。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) legacyDigests(dsl json.RawMessage, items []domain.Dependency) (string, string, error) {
	canonical, err := canonical(items)
	if err != nil {
		return "", "", err
	}
	definition, err := s.definitionDigest(dsl)
	if err != nil {
		return "", "", err
	}
	return definition, digestString(canonical), nil
}

// digestString 对已规范化字节取 sha256；与 digest 共用同一表示口径。
// 对已规范化字节取小写十六进制摘要。
// 设计意图：锁与归因按 node_path 逐段比较 UTF-8 字节升序，前缀较短者先。
// 全局依赖与每节点键数组按 (kind, resource_id, version, action 或空串) 排序。
// 漏锁、重复路径、多余锁、类型或版本不符一律拒绝封存，不返回截断清单。
// 去重后依赖最多 100 项，超限图校验 valid:false 且封存拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func digestString(raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:])
}
