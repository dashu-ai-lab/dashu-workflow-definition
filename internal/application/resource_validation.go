package application

import (
	"context"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// ResourceCheckTarget 精确定位设计态引用；不包含「最新版本」解析、目录展示或执行权限。
// Kind 来自已评审节点类型，不能由 DSL 额外声明或由目录可见性替代。
type ResourceCheckTarget struct {
	Kind, Resource, Version, Action string
}

// ResourceCheck 绑定经验证的调用方、作用域、工作流、模式和确切资源动作。
// 此绑定是权威检查的输入，不是凭据；身份验证仍由调用者边界负责。
type ResourceCheck struct {
	// Scope 来自受信调用上下文；作用域不从资源或工作流 ID 推断。
	Scope domain.Scope
	// Caller 保留服务与原委托主体的稳定绑定；模式隔离 DEBUG 与 RELEASE。
	Caller, Workflow, Mode string
	// Target 指定确切版本和动作，不能用同资源的另一动作许可替换。
	Target ResourceCheckTarget
}

// ResourceDecision 区分明确拒绝和无法获取权威事实，零值不会产生许可。
type ResourceDecision uint8

const (
	// ResourceUndetermined 表示缺少足够证据，不能当作确定不存在或明确无权。
	ResourceUndetermined ResourceDecision = iota
	// ResourceDenied 表示权威对绑定的原请求明确拒绝。
	ResourceDenied
	// ResourceAllowed 只允许把当前确切引用纳入依赖清单，不授予运行权限。
	ResourceAllowed
)

// ResourceEvidence 是本次在线核验的规范化结果，不是可缓存许可或运行时证明。
// 正向事实必须绑定原请求，并由权威提供 ACTIVE 资源、SEALED 版本和确切动作的必要摘要。
// ValidUntil 由权威提供；不得用本地时间延长。摘要只写入封存依赖清单，不写入凭据或路由。
type ResourceEvidence struct {
	// Check 是权威实际判定的绑定；适配器不能用请求值填补缺失回显。
	Check    ResourceCheck
	Decision ResourceDecision
	// Active 与 Sealed 分别来自资源和版本状态，不能从动作获准反推。
	Active, Sealed bool
	// PolicyRevision 用来标识动作判定所依据的策略，不是客户端可自报的版本。
	PolicyRevision string
	// ValidUntil 是当前允许证据的截止时间，不表示适配器可以缓存正向判定。
	ValidUntil time.Time
	// Dependency 只含领域清单可持久化的引用和摘要。
	Dependency domain.Dependency
}

// ReadResourceEvidence 由正式的资源版本事实与在线动作授权组成。
// 适配器应核对真实来源、撤权和动作，不得以命中目录、作者归属或旧凭据生成正向证据。
// 此处只定义进程内端口，不冻结远端线规，也不读取资源权威数据库。
type ReadResourceEvidence func(context.Context, ResourceCheck) (ResourceEvidence, error)

// CheckResourceManifest 仅核对资源证据并生成排序后的确切依赖清单。
// 调用方必须另行校验图结构、目录能力、当前修订及用例权限；本函数不执行封存。
// 当前不挂到 RegistryValidator：即使注入端口通过，也不解除 MCP 尚未开放的门禁。
// 本用例按资源动作去重，不按节点去重；多个节点的参数兼容性仍由节点规则校验。
// 空清单仅表示图不引用受管资源，不代表已完成目录或图结构校验。
// 截止时间只约束本次读取，不是跨事务的授权承诺，更不能用于后续运行。
func CheckResourceManifest(ctx context.Context, c Caller, mode string, g domain.Graph,
	read ReadResourceEvidence, now func() time.Time) ([]domain.Dependency, error) {
	if (mode != "DEBUG" && mode != "RELEASE") || c.Engine || c.Governance || c.Ref == "" ||
		c.Scope.Tenant == "" || c.Scope.Environment == "" || g.ID == "" {
		return nil, domain.ErrDenied
	}
	targets, err := resourceTargets(g)
	if err != nil {
		return nil, err
	}
	manifest := make([]domain.Dependency, 0, len(targets))
	if len(targets) == 0 {
		return manifest, nil
	}
	if read == nil || now == nil {
		return nil, domain.ErrUnavailable
	}
	// 沿用上游请求的取消和截止时间，不为每个依赖另开一段请求预算。
	// 上游若未设置截止时间，调用方应在未来的生产装配处补齐预算。
	// 全部检查成功前清单只保存在本次用例的内存中，不产生可读回执或持久化副作用。
	// 保留最早截止时间，避免前项在后项联网期间失效却仍被合并。
	var earliest time.Time
	for _, target := range targets {
		if ctx.Err() != nil {
			return nil, domain.ErrUnavailable
		}
		check := ResourceCheck{Scope: c.Scope, Caller: c.Ref, Workflow: g.ID, Mode: mode, Target: target}
		evidence, err := read(ctx, check)
		// 出站端口异常统一降为依赖失败，不将上游错误正文带入图诊断。
		// 即使端口忽略取消并返回允许，也不消费迟到证据。
		if err != nil || ctx.Err() != nil {
			return nil, domain.ErrUnavailable
		}
		dependency, err := checkedResource(check, evidence, now())
		if err != nil {
			return nil, err
		}
		manifest = append(manifest, dependency)
		if earliest.IsZero() || evidence.ValidUntil.Before(earliest) {
			earliest = evidence.ValidUntil
		}
	}
	// 排序之后也只返回整份仍在可用期的清单，不从前几条成功证据生成部分清单。
	domain.ManifestOrder(manifest)
	if ctx.Err() != nil || !earliest.After(now()) {
		return nil, domain.ErrUnavailable
	}
	return manifest, nil
}

// resourceTargets 对同一精确资源动作只查证一次。不同动作不可合并，资源也不能
// 藏在不支持受管引用的节点中；没有资源的基础图不调用外部事实端口。
// 不在这里把缺失动作解释成默认动作，也不修补不完整的版本标识。
// 先遍历完节点才开始联网，避免为后续已知不合法的图查询资源。
func resourceTargets(g domain.Graph) ([]ResourceCheckTarget, error) {
	seen := map[ResourceCheckTarget]bool{}
	var out []ResourceCheckTarget
	for _, n := range g.Nodes {
		r := n.Resource
		if r == nil && n.Type != "mcp_tool" {
			continue
		}
		if n.Type != "mcp_tool" || r == nil || r.ID == "" || r.Version == "" || r.Action == "" {
			return nil, domain.ErrInput
		}
		t := ResourceCheckTarget{Kind: "MCP", Resource: r.ID, Version: r.Version, Action: r.Action}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out, nil
}

// checkedResource 先核对权威时效和全部范围，再区分确切拒绝与不可判定。
// MCP 的执行契约以工具接口摘要为准；仅有制品摘要不能证明工具接口一致。
func checkedResource(check ResourceCheck, proof ResourceEvidence, now time.Time) (domain.Dependency, error) {
	if proof.Check != check || proof.PolicyRevision == "" || now.IsZero() || !proof.ValidUntil.After(now) {
		return domain.Dependency{}, domain.ErrUnavailable
	}
	// 先判断否定证据，不要求权威为不可见对象披露版本元数据。
	if proof.Decision == ResourceDenied {
		return domain.Dependency{}, domain.ErrDenied
	}
	// 正向许可与版本事实须同时成立。许可为正而状态不符属于矛盾证据，
	// 不是可以降级成普通图诊断并忽略的警告。
	if proof.Decision != ResourceAllowed || !proof.Active || !proof.Sealed {
		return domain.Dependency{}, domain.ErrUnavailable
	}
	// 回显的判权目标和实际依赖清单都要一致，防止同一个允许响应附带另一版本。
	// 这里只核对摘要形状；摘要真实性必须由精确资源版本的所有者证明。
	d, t := proof.Dependency, check.Target
	if d.Resource != t.Resource || d.Version != t.Version || d.Action != t.Action ||
		d.Interface == "" || !digestOrEmpty(d.Interface) || !digestOrEmpty(d.Artifact) {
		return domain.Dependency{}, domain.ErrUnavailable
	}
	return d, nil
}
