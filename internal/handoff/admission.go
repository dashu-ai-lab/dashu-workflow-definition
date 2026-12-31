package handoff

// 本文件实现 updateWorkflowPublicationAdmission 的纯门禁规则。
// 发布域在新建、恢复或更换生效绑定前独立办理 OPEN／CLOSED。
// 异步提交、重试、接管与回滚都按原工作负载及完整坐标核验。
// 纯停用不要求 OPEN，但不能借停用分支重新激活。
// 两阶段各用独立稳定键；同键异参或换键改坐标都是冲突。
// CLOSED 只凭权威终态或永久拒绝证据关闭，关闭后不得重开。
// 先到 CLOSED 建立墓碑后，迟到 OPEN 一律返回状态冲突。
// 证据回读校验调用域稳定服务身份，不绑定单个实例。
// ADMISSION_OUTCOME 的查无记录或 503 都不是关闭证据。
// 未终结、响应丢失、超时或仅查无记录都保留原门禁。
// 门禁以原幂等操作及单调执行纪元绑定，旧纪元提交被排除。
// 失败分支返回原门禁与具名哨兵，不把临时错误缓存为终态。
// OPEN 登记在途后，Definition 不可能完成同一工作流的迁入或归档。
// 多目标按工作流 ID 升序登记全部目标，未获齐不得部分提交。
// Definition 不会在操作仍可提交时关闭 OPEN。

import (
	"context"
	"slices"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// UpdateAdmission 按 WDPH-05 原子串行办理 OPEN／CLOSED 门禁。
// 发布域独立提交、重试、接管与回滚；Definition 只核对坐标与门禁事实。
// 权威未知或坐标不符时返回带码错误且原门禁原样保留，继续对账。
func UpdateAdmission(ctx context.Context, store GateStore, req Admission,
	outcome Outcome, life Lifecycle) (GateRecord, error) {
	if store == nil {
		return GateRecord{}, domain.ErrUnavailable
	}
	return store.Update(ctx, req.ID, func(cur GateRecord) (GateRecord, error) {
		return ApplyAdmission(cur, req, outcome, life)
	})
}

// ApplyAdmission 是纯门禁规则，供并发结算与阶段重放复验。
// 先到的 CLOSED 建立墓碑，迟到的 OPEN 一律被阻止且关闭后不得重开。
func ApplyAdmission(cur GateRecord, req Admission, outcome Outcome, life Lifecycle) (GateRecord, error) {
	// 先固定当前记录，任何失败分支都返回原门禁而非零值。
	// 准入 ID 不符说明请求不属于同一意图，直接拒绝。
	record := cur
	if cur.ID == "" || req.ID != cur.ID {
		return record, domain.ErrInput
	}
	// 关闭是单向终态：同阶段重放返回当前状态，迟到的 OPEN 被阻止。
	if cur.State == GateClosed {
		if req.State == GateClosed {
			return record, nil
		}
		if req.State == GateOpen {
			return record, domain.ErrState
		}
		return record, domain.ErrInput
	}
	switch req.State {
	case GateOpen:
		return openGate(record, req, life)
	case GateClosed:
		return closeGate(record, req, outcome)
	default:
		return record, domain.ErrInput
	}
}

// openGate 复核完整坐标、阶段原键与串行生命周期门禁后才登记当前 OPEN。
func openGate(cur GateRecord, req Admission, life Lifecycle) (GateRecord, error) {
	// 纯停用例外不要求 OPEN，且不能借停用分支重新激活。
	if req.Phase == PhasePureStop && req.Action == ActionActivate {
		return cur, domain.ErrState
	}
	if !PhaseRequiresOpen(req.Phase) || req.Key != cur.OpenKey {
		return cur, domain.ErrReplay
	}
	// 按 admission_id 校验完整坐标，不能只查幂等键。
	if !sameCoordinates(cur.Coordinates, req) || !openFieldsPresent(req) {
		return cur, domain.ErrReplay
	}
	// 串行边界：迁入或归档已持久阻断时不得登记在途。
	if life.Err != nil {
		return cur, life.Err
	}
	if life.Blocked {
		return cur, domain.ErrState
	}
	// 许可不替代审批、版本资源现态或发布域自身验权。
	cur.State = GateOpen
	return cur, nil
}

// closeGate 只凭权威终态或永久拒绝证据关闭，查无记录或未知不释放门禁。
func closeGate(cur GateRecord, req Admission, outcome Outcome) (GateRecord, error) {
	if req.Key != cur.CloseKey || req.Evidence == "" ||
		!sameCoordinates(cur.Coordinates, req) {
		return cur, domain.ErrReplay
	}
	// 权威不可用返回已登记依赖错误，门禁原样保留并继续对账。
	if outcome.Err != nil {
		return cur, outcome.Err
	}
	// 只有坐标吻合、证据已核实且为终态或永久拒绝才写墓碑。
	if !outcome.Verified || !outcome.CoordinatesMatch || !outcome.Permanent {
		return cur, domain.ErrState
	}
	cur.State = GateClosed
	return cur, nil
}

// 阶段枚举闭合，未知阶段不视为已获许可。
// 重试与接管沿用原键，恢复以新纪元继续而非让旧执行者再提交。
// 纯停用是唯一例外，且不改变其他阶段的门禁要求。

// PhaseRequiresOpen 说明除纯停用外，新建、重试、接管与回滚都须当前 OPEN。
func PhaseRequiresOpen(phase string) bool {
	switch phase {
	case PhaseSubmit, PhaseRetry, PhaseTakeover, PhaseRollback:
		return true
	default:
		return false
	}
}

// openFieldsPresent 检查 OPEN 必填的完整业务坐标，缺项不得给许可。
func openFieldsPresent(req Admission) bool {
	return (req.Action == ActionActivate || req.Action == ActionRollback) &&
		req.Binding != "" && req.Operation != "" && req.Version != "" &&
		req.Definition != "" && req.Manifest != "" && req.Workflow != ""
}

// sameCoordinates 按 admission_id 校验完整坐标，不能只查幂等键。
// 状态、键、证据、阶段与目标列表不属于初次固定的坐标。
func sameCoordinates(a, b Admission) bool {
	return a.ID == b.ID && a.Workflow == b.Workflow && a.Action == b.Action &&
		a.Binding == b.Binding && a.Operation == b.Operation && a.Version == b.Version &&
		a.Definition == b.Definition && a.Manifest == b.Manifest
}

// 目标顺序由工作流 ID 决定，不接受调用方自定义顺序。
// 返回副本避免规则内部改写调用方状态。

// OrderedTargets 返回按工作流 ID 升序的目标副本，不改写调用方入参。
func OrderedTargets(targets []string) []string {
	out := slices.Clone(targets)
	slices.Sort(out)
	return out
}

// 任一目标未获许可或结果未知都返回假，不产生部分生效。
// 门禁记录本身按准入 ID 绑定，防止挪用其他操作的许可。
// 单目标也走同一规则，避免快路径绕过串行边界。

// AllTargetsLicensed 要求目标已升序登记且每个目标持有同一意图的当前 OPEN。
// 未获齐或结果未知不得部分提交；纯停用例外由 PhaseRequiresOpen 处理。
func AllTargetsLicensed(targets []string, gates map[string]GateRecord, id string) bool {
	if len(targets) == 0 || !slices.IsSorted(targets) {
		return false
	}
	for _, target := range targets {
		g, ok := gates[target]
		if !ok || g.ID != id || g.State != GateOpen {
			return false
		}
	}
	return true
}
