// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"context"
	"slices"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// evaluate 是只读诊断与封存独立复核共用的唯一规则入口。
// 图、端口、变量、依赖与能力规则只在此组合；诊断不落盘，封存另做提交复核。
// 依赖故障直接返回具名哨兵，绝不伪造 valid:true 或空问题列表。
// 诊断与封存共用的唯一规则入口。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) evaluate(ctx context.Context, p Principal, snap Snapshot, mode string) (Evaluation, error) {
	if mode != modeDebug && mode != modeRelease {
		return Evaluation{}, domain.ErrInput
	}
	if snap.Workflow == "" || p.Scope.Tenant == "" || p.Scope.Environment == "" || p.Ref == "" {
		return Evaluation{}, domain.ErrInput
	}
	plan, err := s.buildPlan(ctx, p, snap)
	if err != nil {
		return Evaluation{}, err
	}
	ev := Evaluation{Plan: plan, Result: ValidationResult{Revision: snap.Revision,
		Mode: mode, Schema: snap.Schema, Issues: append([]domain.Issue{}, plan.Issues...)}}
	if plan.Schema == schemaModern {
		err = s.modernFacts(ctx, p, snap, &ev)
	} else {
		err = s.legacyFacts(ctx, p, snap, &ev)
	}
	if err != nil {
		return Evaluation{}, err
	}
	if !issuesWellFormed(ev.Result.Issues) {
		return Evaluation{}, domain.ErrUnavailable
	}
	ev.Result.Valid = !hasError(ev.Result.Issues)
	if !ev.Result.Valid {
		ev.Result.Manifest = nil
	}
	return ev, nil
}

// buildPlan 按实际保存修订读取的 schema 分支；1.0 复用领域图规则与目录事实。
// 目录修订漂移或目录不可用返回依赖故障，不降级为作者可修复的图诊断。
// 按实际保存修订分支构建核验计划。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) buildPlan(ctx context.Context, p Principal, snap Snapshot) (Plan, error) {
	switch snap.Schema {
	case schemaLegacy:
		var g domain.Graph
		if err := domain.Decode(snap.DSL, &g); err != nil {
			return Plan{}, domain.ErrInput
		}
		issues := domain.GraphIssues(g)
		if len(issues) == 0 {
			if s.Registry == nil {
				return Plan{}, domain.ErrUnavailable
			}
			registry, err := s.Registry.Snapshot(ctx, p, snap.Workflow)
			if err != nil {
				return Plan{}, domain.ErrUnavailable
			}
			more, err := domain.CheckRegistry(g, registry)
			if err != nil {
				return Plan{}, err
			}
			issues = append(issues, more...)
		}
		plan := planLegacy(g)
		plan.Issues = issues
		return plan, nil
	case schemaModern:
		d, err := decodeModern(snap.DSL)
		if err != nil {
			return Plan{}, err
		}
		return planModern(d, snap.Workflow), nil
	default:
		return Plan{}, domain.ErrInput
	}
}

// modernFacts 按版本与摘要去重批查能力，再做环境、资源与知识域确认。
// 任一权威未知、缺项、错序或证据不符都以失败关闭收敛，并登记缺证项。
// 批查能力并确认环境、资源与知识域。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) modernFacts(ctx context.Context, p Principal, snap Snapshot, ev *Evaluation) error {
	requests := capabilityRequests(ev.Plan)
	ev.Requests = requests
	facts, err := s.batch(ctx, p, requests)
	if err != nil {
		return err
	}
	ev.Facts = facts
	ev.Result.Issues = append(ev.Result.Issues, portIssues(ev.Plan, facts)...)
	m, issues, err := manifestFromPlan(ev.Plan, facts)
	if err != nil {
		return err
	}
	ev.Manifest = m
	ev.Result.Issues = append(ev.Result.Issues, issues...)
	ev.Result.Issues = append(ev.Result.Issues, dependencyLimitIssues(m)...)
	if len(m.Manifest) > maxDependencies {
		return nil
	}
	keys := manifestKeys(m)
	contracts, err := s.confirmResources(ctx, p, keys)
	if err != nil {
		return err
	}
	for i := range ev.Manifest.Manifest {
		ev.Manifest.Manifest[i].Interface = contracts[ev.Manifest.Manifest[i].DependencyKey]
	}
	if err = s.confirmKnowledge(ctx, p, ev); err != nil {
		return err
	}
	definition, err := s.definitionDigest(snap.DSL)
	if err != nil {
		return err
	}
	manifest, err := s.manifestDigest(ev.Manifest)
	if err != nil {
		return err
	}
	ev.DefinitionDigest, ev.ManifestDigest = definition, manifest
	return nil
}

// legacyFacts 沿用 1.0 历史摘要形状与 domain.ManifestOrder；不补锁、不重算历史版本。
// 沿用 1.0 历史摘要形状。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) legacyFacts(ctx context.Context, p Principal, snap Snapshot, ev *Evaluation) error {
	keys := planKeys(ev.Plan)
	contracts, err := s.confirmResources(ctx, p, keys)
	if err != nil {
		return err
	}
	items := make([]domain.Dependency, 0, len(keys))
	for _, k := range keys {
		items = append(items, domain.Dependency{Resource: k.Resource,
			Version: k.Version, Action: k.Action, Interface: contracts[k]})
	}
	domain.ManifestOrder(items)
	ev.Result.Manifest = items
	definition, manifest, err := s.legacyDigests(snap.DSL, items)
	if err != nil {
		return err
	}
	ev.DefinitionDigest, ev.ManifestDigest = definition, manifest
	return nil
}

// capabilityRequests 对全图节点按 (type, node_version, contract_digest) 去重并排序。
// 按版本与摘要去重批查请求。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func capabilityRequests(plan Plan) []CapabilityRequest {
	seen := map[CapabilityRequest]bool{}
	var out []CapabilityRequest
	for _, n := range plan.Nodes {
		q := CapabilityRequest{Type: n.Type, Version: n.Version, Digest: n.ContractDigest}
		if q.Type == "" || q.Version == "" || q.Digest == "" || seen[q] {
			continue
		}
		seen[q] = true
		out = append(out, q)
	}
	slices.SortFunc(out, func(a, b CapabilityRequest) int {
		if a.Type != b.Type {
			return compare(a.Type, b.Type)
		}
		if a.Version != b.Version {
			return compare(a.Version, b.Version)
		}
		return compare(a.Digest, b.Digest)
	})
	return out
}

// batch 校验引擎回包同长度同顺序逐项吻合，并确认目标环境、处理器与沙箱。
// 目录已发布、单实例 PASS 或历史结论都不能替代本次在线确认。
// 逐项核对引擎能力回包。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) batch(ctx context.Context, p Principal, reqs []CapabilityRequest) ([]CapabilityFact, error) {
	if s.Capabilities == nil || len(reqs) == 0 {
		return nil, domain.ErrUnavailable
	}
	facts, err := s.Capabilities.Batch(ctx, p, reqs)
	if err != nil || len(facts) != len(reqs) {
		return nil, domain.ErrUnavailable
	}
	for i, f := range facts {
		if f.Request != reqs[i] || !f.Available || f.Handler == "" || f.Contract == "" ||
			f.Major == "" || f.Environment != p.Scope.Environment {
			return nil, domain.ErrUnavailable
		}
		if f.Request.Type == codeType && (!f.Sandbox || !dualRuntimes(f.Runtimes)) {
			return nil, domain.ErrUnavailable
		}
	}
	return facts, nil
}

// dualRuntimes 要求代码节点同时具备双语言运行时；单语言就绪保持失败关闭。
// 核对代码节点双语言运行时。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func dualRuntimes(items []string) bool {
	return slices.Contains(items, "Python3") && slices.Contains(items, "JavaScript")
}

// portIssues 用能力回包的端口清单核对连线；空串代表当前协议默认边。
// 用能力端口清单核对连线。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func portIssues(plan Plan, facts []CapabilityFact) []domain.Issue {
	index := map[CapabilityRequest]CapabilityFact{}
	for _, f := range facts {
		index[f.Request] = f
	}
	nodes := map[string]PlanNode{}
	for _, n := range plan.Nodes {
		nodes[pathKey(n.Path)] = n
	}
	var out []domain.Issue
	for _, e := range plan.Edges {
		from, ok := nodes[pathKey(e.From)]
		if !ok {
			continue
		}
		to, ok := nodes[pathKey(e.To)]
		if !ok {
			continue
		}
		q := CapabilityRequest{Type: from.Type, Version: from.Version, Digest: from.ContractDigest}
		if e.SourcePort != "" && !slices.Contains(index[q].OutputPorts, e.SourcePort) {
			out = append(out, errorIssue("/edges", from.ID, "源端口未在该组件声明中"))
		}
		q = CapabilityRequest{Type: to.Type, Version: to.Version, Digest: to.ContractDigest}
		if e.TargetPort != "" && !slices.Contains(index[q].InputPorts, e.TargetPort) {
			out = append(out, errorIssue("/edges", to.ID, "目标端口未在该组件声明中"))
		}
	}
	return out
}

// confirmResources 由资源权威确认精确版本与权限；回包缺项、错序或未知一律失败关闭。
// 由资源权威确认精确版本与权限。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) confirmResources(ctx context.Context, p Principal,
	keys []DependencyKey) (map[DependencyKey]string, error) {
	contracts := map[DependencyKey]string{}
	if len(keys) == 0 {
		return contracts, nil
	}
	if s.Resources == nil {
		return nil, domain.ErrAuthUnavailable
	}
	facts, err := s.Resources.Confirm(ctx, p, keys)
	if err != nil || len(facts) != len(keys) {
		return nil, domain.ErrAuthUnavailable
	}
	for i, f := range facts {
		if f.Key != keys[i] || !f.VersionOK || !f.Permission || f.Contract == "" {
			return nil, domain.ErrAuthUnavailable
		}
		contracts[f.Key] = f.Contract
	}
	return contracts, nil
}

// confirmKnowledge 对静态多库组合要求知识域的原资源版本、目标环境与组合资格证据。
// 缺证不发通行结论，登记 GATE_PENDING，且不新增通用知识验权路由。
// 核对静态多库组合资格证据。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) confirmKnowledge(ctx context.Context, p Principal, ev *Evaluation) error {
	keys := staticCombination(ev.Plan)
	if len(keys) < minRuntimes {
		return nil
	}
	missing := func() error {
		ev.GateNotes = append(ev.GateNotes, GateNote{Category: "STATIC_MULTI_LIBRARY_COMBINATION",
			Reason: "缺知识域对原资源版本、目标环境及组合资格的证据", Subject: p.Scope.Environment})
		return domain.ErrAuthUnavailable
	}
	if s.Knowledge == nil {
		return missing()
	}
	fact, err := s.Knowledge.Combination(ctx, p, keys, p.Scope.Environment)
	if err != nil || fact.Environment != p.Scope.Environment || !fact.Eligible ||
		fact.Publisher == "" || !fact.Expires.After(s.now()) || !sameKeys(fact.Versions, keys) {
		return missing()
	}
	return nil
}

// staticCombination 取知识节点上的去重资源键；同一资源被多节点引用仍只计一项。
// 取知识节点上的去重资源键。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func staticCombination(plan Plan) []DependencyKey {
	seen := map[DependencyKey]bool{}
	var out []DependencyKey
	for _, n := range plan.Nodes {
		if n.Type != knowledgeType {
			continue
		}
		for _, k := range n.Keys {
			if k.Kind == kindResource && !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return sortKeys(out)
}

// sameKeys 要求证据覆盖的完整键集合与本次去重集合逐项吻合。
// 逐项核对证据覆盖的键集合。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func sameKeys(a, b []DependencyKey) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// manifestKeys 提供清单中已按字节序排序的依赖键，供资源与知识域确认。
// 提取已排序的清单键。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func manifestKeys(m SealedManifest) []DependencyKey {
	out := make([]DependencyKey, 0, len(m.Manifest))
	for _, item := range m.Manifest {
		out = append(out, item.DependencyKey)
	}
	return out
}

// planKeys 汇总归一化节点上的依赖键并去重；1.0 只接受其历史依赖形状。
// 汇总并去重归一化节点依赖键。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 按组件版本及摘要去重批查引擎能力，并确认目标环境处理器与沙箱。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func planKeys(plan Plan) []DependencyKey {
	seen := map[DependencyKey]bool{}
	var out []DependencyKey
	for _, n := range plan.Nodes {
		for _, k := range n.Keys {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return sortKeys(out)
}

// issuesWellFormed 限定诊断 severity；未知严重度属于能力契约失配而非图问题。
// 限定诊断 severity 取值。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 代码节点另验双语言运行时与隔离，单语言就绪保持失败关闭。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func issuesWellFormed(items []domain.Issue) bool {
	for _, i := range items {
		if i.Severity != "ERROR" && i.Severity != "WARNING" {
			return false
		}
	}
	return true
}

// compare 用字节序给出稳定的三态比较，供具名排序复用。
// 提供稳定的三态字节序比较。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 静态多库组合须知识域对原资源版本、目标环境及组合资格的证据。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func compare(a, b string) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// expires 只判定注入时钟下的证据截止，不延长或刷新权威提供的有效期。
// 判定证据截止而不延长期限。
// 设计意图：只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 缺证、权威未知或错序登记 GATE_PENDING，不以目录已发布或历史结论放行。
// 只读诊断与封存独立复核共用同一套图、端口、变量、依赖与能力规则。
// 依赖故障返回正式依赖错误，不伪造 valid:true 或空问题列表。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func expires(at time.Time, now time.Time) bool { return at.After(now) }
