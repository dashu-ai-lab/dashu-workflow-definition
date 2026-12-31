// 口径说明：本文件只表达设计态纯规则与注入端口，不含网络、数据库或路由装配。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。

package designstate

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// DebugScope 表达 GRAPH 或 NODE 范围；node_path 只接受纯值节点 ID 数组。
type DebugScope struct {
	Kind          string   `json:"kind"`
	NodePath      []string `json:"node_path,omitempty"`
	TriggerNodeID string   `json:"trigger_node_id,omitempty"`
}

// DebugRunRequest 是受理前的纯值试运行输入；material_refs 非空必须显式拒绝。
type DebugRunRequest struct {
	Workflow, Version string
	Scope             DebugScope
	MaterialRefs      []string
	InputValues       map[string]json.RawMessage
}

// DebugVersionFacts 只给版本摘要与用途，不返回完整 DSL、输入正文或布局。
type DebugVersionFacts struct {
	Workflow, ID, Purpose            string
	DefinitionDigest, ManifestDigest string
}

// DebugProjection 是不可变 DEBUG 版本按范围只读投影；NODE 只返回所选节点的锁与依赖。
type DebugProjection struct {
	Version            DebugVersionFacts `json:"version"`
	DSLSchemaVersion   string            `json:"dsl_schema_version"`
	Scope              DebugScope        `json:"scope"`
	InputSchema        map[string]string `json:"input_schema"`
	DependencyManifest []ManifestItem    `json:"dependency_manifest"`
	ComponentLocks     []ComponentLock   `json:"component_locks,omitempty"`
	NodeDependencyKeys []NodeAttribution `json:"node_dependency_keys,omitempty"`
}

// AdmissionRequest 用同一准入 ID 登记 OPEN 或以权威证据关闭 CLOSED。
type AdmissionRequest struct {
	Workflow, ID, State, Version, EvidenceRef, Key, Epoch string
	Scope                                                 DebugScope
}

// ProjectDebugScope 在受理前拒绝材料输入、非法范围与非法 node_path。
// 投影只读，不创建任务、快照或门禁；不返回完整 DSL、布局或执行权。
// 按规范范围读取不可变 DEBUG 投影。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) ProjectDebugScope(ctx context.Context, p Principal,
	req DebugRunRequest) (DebugProjection, error) {
	if len(req.MaterialRefs) != 0 {
		return DebugProjection{}, domain.ErrInput
	}
	if p.Audience != audienceTask || p.Delegation == "" || p.DispatchGrant != "" ||
		p.VersionView != "" || req.Workflow == "" || req.Version == "" {
		return DebugProjection{}, domain.ErrInput
	}
	if err := s.authorize(ctx, p, actionDebugProjection,
		Fact{Workflow: req.Workflow, Version: req.Version, Purpose: purposeDebug}); err != nil {
		return DebugProjection{}, err
	}
	v, err := s.Store.Version(ctx, p.Scope, req.Workflow, req.Version)
	if err != nil {
		return DebugProjection{}, err
	}
	if v.Purpose != purposeDebug || v.Environment != p.Scope.Environment {
		return DebugProjection{}, domain.ErrState
	}
	if err = materialInputCheck(v.InputSchema, req.InputValues); err != nil {
		return DebugProjection{}, err
	}
	scope, err := normalizeScope(req.Scope, v)
	if err != nil {
		return DebugProjection{}, err
	}
	return projectVersion(v, scope), nil
}

// materialInputCheck 拒绝需材料的输入与嵌在 input_values 内的受管引用。
// 普通文本按纯值处理，避免把普通字符串误判为材料输入。
// 拒绝需材料的输入与嵌入的受管引用。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func materialInputCheck(schema map[string]string, values map[string]json.RawMessage) error {
	for _, kind := range schema {
		if kind == "MATERIAL" {
			return domain.ErrInput
		}
	}
	for _, raw := range values {
		var value any
		if err := domain.Decode(raw, &value); err != nil {
			return domain.ErrInput
		}
		if embedsMaterial(value) {
			return domain.ErrInput
		}
	}
	return nil
}

// embedsMaterial 只识别明确的材料引用键，不接受转义提交或自报运行身份。
// 识别明确的材料引用键而不误判普通文本。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func embedsMaterial(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, nested := range v {
			if key == "material_ref" || key == "material_refs" || embedsMaterial(nested) {
				return true
			}
		}
	case []any:
		for _, nested := range v {
			if embedsMaterial(nested) {
				return true
			}
		}
	}
	return false
}

// normalizeScope 校验范围：NODE 仅适用 1.1，多入口整图必须给 trigger_node_id。
// 规范化 GRAPH 与 NODE 范围。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func normalizeScope(scope DebugScope, v VersionRecord) (DebugScope, error) {
	switch scope.Kind {
	case "GRAPH":
		if scope.TriggerNodeID == "" {
			if len(v.Triggers) > 1 {
				return DebugScope{}, domain.ErrInput
			}
			if len(v.Triggers) == 1 {
				scope.TriggerNodeID = v.Triggers[0]
			}
		} else if !slices.Contains(v.Triggers, scope.TriggerNodeID) {
			return DebugScope{}, domain.ErrInput
		}
		return DebugScope{Kind: "GRAPH", TriggerNodeID: scope.TriggerNodeID}, nil
	case "NODE":
		if v.Schema != schemaModern || !validPath(scope.NodePath) || len(scope.NodePath) > maxDepth {
			return DebugScope{}, domain.ErrInput
		}
		if !standaloneLock(v.Locks, scope.NodePath) {
			return DebugScope{}, domain.ErrInput
		}
		return DebugScope{Kind: "NODE", NodePath: append([]string{}, scope.NodePath...)}, nil
	default:
		return DebugScope{}, domain.ErrInput
	}
}

// standaloneLock 只接受声明了独立试运行能力的节点；容器与触发器不直接单试。
// 核对节点声明的独立试运行能力。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func standaloneLock(locks []ComponentLock, path []string) bool {
	for _, lock := range locks {
		if !sameParent(lock.NodePath, path) || lock.Type == "container" || lock.Type == "trigger" {
			continue
		}
		return lock.Standalone
	}
	return false
}

// projectVersion 整图返回整版锁、归因与依赖；单节点只返回准确的一条与键引用的子集。
// 按范围截取锁、归因与依赖子集。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func projectVersion(v VersionRecord, scope DebugScope) DebugProjection {
	out := DebugProjection{Version: DebugVersionFacts{Workflow: v.Workflow, ID: v.ID,
		Purpose: v.Purpose, DefinitionDigest: v.DefinitionDigest, ManifestDigest: v.ManifestDigest},
		DSLSchemaVersion: v.Schema, Scope: scope, InputSchema: v.InputSchema,
		DependencyManifest: []ManifestItem{}, ComponentLocks: []ComponentLock{},
		NodeDependencyKeys: []NodeAttribution{}}
	if scope.Kind == "GRAPH" {
		out.DependencyManifest = append(out.DependencyManifest, v.Manifest...)
		out.ComponentLocks = append(out.ComponentLocks, v.Locks...)
		out.NodeDependencyKeys = append(out.NodeDependencyKeys, v.Attribution...)
		return out
	}
	for _, lock := range v.Locks {
		if sameParent(lock.NodePath, scope.NodePath) {
			out.ComponentLocks = append(out.ComponentLocks, lock)
		}
	}
	for _, attr := range v.Attribution {
		if !sameParent(attr.NodePath, scope.NodePath) {
			continue
		}
		out.NodeDependencyKeys = append(out.NodeDependencyKeys, attr)
		for _, item := range v.Manifest {
			if slices.Contains(attr.DependencyKeys, item.DependencyKey) {
				out.DependencyManifest = append(out.DependencyManifest, item)
			}
		}
	}
	return out
}

// UpdateDebugAdmission 按同一准入 ID 登记 OPEN 或仅凭吻合证据关闭 CLOSED。
// OPEN 与 CLOSED 各用独立稳定键；202 受理、证据不符或未知均不关闭门禁。
// 按同一准入 ID 登记 OPEN 或关闭 CLOSED。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) UpdateDebugAdmission(ctx context.Context, p Principal,
	req AdmissionRequest) (Admission, error) {
	if p.Audience != audienceAdmission || p.DispatchGrant != "" || p.VersionView != "" ||
		req.Workflow == "" || req.ID == "" || req.Key == "" {
		return Admission{}, domain.ErrInput
	}
	switch req.State {
	case stateOpen:
		return s.openAdmission(ctx, p, req)
	case stateClosed:
		return s.closeAdmission(ctx, p, req)
	default:
		return Admission{}, domain.ErrInput
	}
}

// openAdmission 需原员工委托与确切版本；关闭后不得重开，重放只返回当前状态。
// 登记 OPEN 并在线判权。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) openAdmission(ctx context.Context, p Principal,
	req AdmissionRequest) (Admission, error) {
	if p.Delegation == "" || req.Version == "" || req.EvidenceRef != "" ||
		req.Scope.Kind == "" {
		return Admission{}, domain.ErrInput
	}
	if err := s.admissionAuthority(ctx, p, req, actionAdmissionOpen); err != nil {
		return Admission{}, err
	}
	current, found, err := s.Debug.Admission(ctx, p, req.ID)
	if err != nil {
		return Admission{}, err
	}
	if found {
		if current.State != stateOpen || current.Workflow != req.Workflow || current.Version != req.Version {
			return current, domain.ErrState
		}
		return current, nil
	}
	next := Admission{ID: req.ID, Workflow: req.Workflow, Version: req.Version,
		State: stateOpen, Epoch: req.Epoch, Scope: req.Scope}
	if err = s.Debug.Register(ctx, p, next); err != nil {
		return Admission{}, err
	}
	return next, nil
}

// closeAdmission 不使用员工委托；仅凭同坐标权威终态或永久拒绝证据关闭。
// 未终结、查无记录、坐标不符或 202 受理都保留 OPEN 并按原意图继续核对。
// 仅凭吻合的权威终态证据关闭门禁。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) closeAdmission(ctx context.Context, p Principal,
	req AdmissionRequest) (Admission, error) {
	if p.Delegation != "" || req.EvidenceRef == "" {
		return Admission{}, domain.ErrInput
	}
	if err := s.admissionAuthority(ctx, p, req, actionAdmissionClose); err != nil {
		return Admission{}, err
	}
	current, found, err := s.Debug.Admission(ctx, p, req.ID)
	if err != nil {
		return Admission{}, err
	}
	if !found {
		return Admission{}, domain.ErrUnavailable
	}
	if current.State == stateClosed {
		return current, nil
	}
	evidence, err := s.Debug.Terminal(ctx, p, req.ID)
	if err != nil {
		return current, domain.ErrUnavailable
	}
	if !terminalMatches(evidence, current, req) {
		return current, domain.ErrState
	}
	current.State, current.Evidence = stateClosed, req.EvidenceRef
	if err = s.Debug.Close(ctx, p, current); err != nil {
		return current, err
	}
	return current, nil
}

// admissionAuthority 在线判权并按阶段绑定独立稳定键；故障不降级为旧许可。
// 在线判权并绑定阶段独立稳定键。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// CLOSED 证据不吻合、查无记录或终态不明保留 OPEN 并按原意图继续核对。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func (s Service) admissionAuthority(ctx context.Context, p Principal, req AdmissionRequest,
	action string) error {
	if s.Debug == nil {
		return domain.ErrAuthUnavailable
	}
	if _, err := writeKey(p, "ADMISSION_"+req.State, req.Key,
		[]any{req.Workflow, req.ID, req.Version, req.EvidenceRef, action}); err != nil {
		return err
	}
	return s.authorize(ctx, p, action, Fact{Workflow: req.Workflow,
		Version: req.Version, Purpose: purposeDebug, Action: action})
}

// terminalMatches 核对同一准入 ID、工作流、版本、纪元与规范范围；202 不算终态。
// 核对终态证据的同一坐标与范围。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 关闭后不得重开；投影类型不含完整 DSL、输入、布局或执行权。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func terminalMatches(e TerminalEvidence, a Admission, req AdmissionRequest) bool {
	if e.AdmissionID != req.ID || e.Workflow != a.Workflow || e.Version != a.Version ||
		e.Epoch != a.Epoch || e.Scope != scopeSignature(a.Scope) {
		return false
	}
	if e.Accepted && !e.Terminal {
		return false
	}
	return e.Terminal || e.Permanent
}

// scopeSignature 用纯值拼出规范范围，供关闭阶段核对坐标而非回显凭据。
// 生成规范范围的纯值签名。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func scopeSignature(scope DebugScope) string {
	return scope.Kind + "/" + pathKey(scope.NodePath) + "/" + scope.TriggerNodeID
}

// debugScopeJSON 只用于测试与本地核对，不把投影写入任何持久状态。
// 把范围规范化为本地核对用 JSON。
// 设计意图：整图与单节点共用完整 DEBUG 版本，投影只读且不创建任务、快照或门禁。
// 非空 material_refs、需材料的输入或嵌在 input_values 内的受管引用在受理前拒绝。
// NODE 仅适用 1.1，传完整 node_path 纯值数组，只运行声明允许独立试运行的节点。
// OPEN 与 CLOSED 使用同一准入 ID 与各自独立稳定键，202 不关闭门禁。
// 边界：只使用已验真上下文与注入端口，不采信请求体身份，不注册路由，不连接数据库。
// 失败语义：依赖或权威未知按 domain.ErrUnavailable / domain.ErrAuthUnavailable 失败关闭。
// 失败语义：状态冲突用 domain.ErrState，条件冲突用 domain.ErrCondition，不以缓存或旧回执放行。
func debugScopeJSON(scope DebugScope) (json.RawMessage, error) { return canonical(scope) }
