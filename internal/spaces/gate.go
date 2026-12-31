// 统一生命周期门禁：迁入、两类归档、调试受理与发布生效共用同一串行边界。
// 先按操作与纪元持久阻断新建、迁入、调试及发布交接，再向权威核对事实。
// OPEN 按原意图登记；多目标按工作流 ID 升序取齐许可，未获齐不得部分提交。
// CLOSED 只凭权威终态或永久拒绝证据，关闭后不得重开，两阶段各用独立稳定键。
// 超时、查无记录、坐标不符与接管后的旧纪元一律保留阻断，按原意图查证。
package spaces

import (
	"fmt"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// IntentKey 由操作、目标集合与纪元构成原意图；不引入令牌或追踪头。
// 原意图稳定键由操作、目标集合与纪元构成。
// 不含令牌与追踪头，换令牌不改键域。
// 两阶段门禁共用同一意图，不另起编号。
func IntentKey(op, id string, epoch int64) string {
	return fmt.Sprintf("%s:%s:%d", op, id, epoch)
}

// BlockKey 是阻断登记阶段的稳定键；同键重放回到原登记，不重复阻断。
// 阻断阶段独立稳定键。
// 同键重放回到原登记，不重复持久阻断。
// 不得用于结算阶段。
func BlockKey(intent string) string { return keyBlock + ":" + intent }

// SettleKey 是结算关闭阶段的独立稳定键，与阻断键永不混用。
// 结算阶段独立稳定键，与阻断键永不混用。
// 关闭后保留记录供重开检查。
// 坐标不符不写结算记录。
func SettleKey(intent string) string { return keySettle + ":" + intent }

// GateBlocks 只有 OPEN 且仍持有阻断登记的门禁才排斥新准入。
// 只有仍 OPEN 且未释放的门禁才排斥新准入。
// 释放只清空本键阻断，不级联他键。
// 旧写入口同样受此判定。
func GateBlocks(g Gate, kind string) bool {
	return g.Phase == PhaseOpen && !g.Released && g.Blocks[kind]
}

// AllPermits 要求每个目标都已取得许可；缺一即不允许提交。
// 逐目标核对许可，缺一即不得提交。
// 空目标集不算取齐许可。
// 防止部分提交掩盖在途事实。
func AllPermits(g Gate) bool {
	for _, t := range g.Targets {
		if !g.Permits[t] {
			return false
		}
	}
	return len(g.Targets) > 0
}

// NextTarget 返回升序排列中首个未获许可的目标，用于强制按序取得许可。
// 返回升序首个未获许可的目标。
// 用于强制按工作流 ID 升序取得许可。
// 空值表示已取齐，乱序许可返回状态冲突。
func NextTarget(g Gate) string {
	for _, t := range g.Targets {
		if !g.Permits[t] {
			return t
		}
	}
	return ""
}

// BeginGate 先持久阻断，再允许核对权威事实；在途 OPEN 意图优先于后到操作。
// 已关闭意图不得重开，旧纪元登记也不得复用。
// 先持久阻断四类新准入，再向权威核对事实。
// 已关闭意图不得重开，旧纪元登记不复用。
// 在途 OPEN 意图优先于后到生命周期操作。
func (s *Service) BeginGate(op string, targets []string, epoch int64) (Gate, error) {
	ts := SortedTargets(targets)
	if len(ts) == 0 {
		return Gate{}, domain.ErrInput
	}
	intent := IntentKey(op, strings.Join(ts, "+"), epoch)
	key := BlockKey(intent)
	if old, ok := s.P.Gates.Gate(key); ok {
		if old.Phase == PhaseClosed || old.Epoch != epoch {
			return Gate{}, domain.ErrState
		}
		return old, nil
	}
	for _, f := range s.P.Gates.InFlight() {
		if f.Phase != PhaseOpen || f.Epoch != epoch {
			continue
		}
		for _, t := range ts {
			if f.WorkflowID == t {
				return Gate{}, domain.ErrState
			}
		}
	}
	g := Gate{
		Intent: intent, Operation: op, Epoch: epoch, Phase: PhaseOpen, Key: key,
		Targets: ts, Permits: map[string]bool{},
		Blocks: map[string]bool{
			BlockDefinition: true, BlockTransfer: true, BlockDebug: true, BlockPublish: true,
		},
	}
	s.P.Gates.PutGate(g)
	return g, nil
}

// Permit 按工作流 ID 升序登记单个许可；乱序或旧纪元请求被拒绝。
// 按工作流 ID 升序登记单个许可。
// 仅接受下一个目标，旧纪元或已关闭门禁拒绝。
// 未获齐许可不得部分提交。
func (s *Service) Permit(g Gate, workflow string) (Gate, error) {
	current, ok := s.P.Gates.Gate(g.Key)
	if !ok || current.Phase != PhaseOpen || current.Epoch != g.Epoch {
		return g, domain.ErrState
	}
	if NextTarget(current) != workflow {
		return current, domain.ErrState
	}
	current.Permits[workflow] = true
	s.P.Gates.PutGate(current)
	return current, nil
}

// CloseGate 只接受权威终态或永久拒绝；坐标不符、超时与查无记录保留阻断。
// 终态证据须已取齐全部许可，永久拒绝证据用于已确认冲突。
// 只凭权威终态或永久拒绝证据关闭。
// 终态证据须已取齐全部许可。
// 坐标不符、超时与查无记录一律保留阻断。
func (s *Service) CloseGate(g Gate, e Evidence) (Gate, error) {
	if g.Phase != PhaseOpen || e.Intent != g.Intent || e.Epoch != g.Epoch {
		return g, domain.ErrState
	}
	if e.Kind != EvidenceTerminal && e.Kind != EvidenceReject {
		return g, domain.ErrUnavailable
	}
	if e.Kind == EvidenceTerminal && !AllPermits(g) {
		return g, domain.ErrState
	}
	current, ok := s.P.Gates.Gate(g.Key)
	if !ok || current.Epoch != g.Epoch || current.Phase != PhaseOpen {
		return g, domain.ErrState
	}
	current.Phase, current.ClosedBy = PhaseClosed, e.Kind
	s.P.Gates.PutGate(current)
	s.P.Gates.PutGate(Gate{
		Intent: current.Intent, Key: SettleKey(current.Intent), Epoch: current.Epoch,
		Phase: PhaseClosed, ClosedBy: e.Kind, Targets: append([]string(nil), current.Targets...),
	})
	s.P.Gates.Release(current.Key)
	return current, nil
}

// CommitGate 只在纪元吻合、许可取齐且证据为权威终态时结算本操作门禁。
// 纪元吻合、许可取齐且证据为权威终态才结算。
// 只释放本操作门禁。
// 未知保留阻断并按原意图查证。
func (s *Service) CommitGate(g Gate, e Evidence, epoch int64) (Gate, error) {
	if err := s.ExcludeOldEpoch(g, epoch); err != nil {
		return g, err
	}
	if !AllPermits(g) {
		return g, domain.ErrState
	}
	return s.CloseGate(g, e)
}

// RetainGate 表示权威或提交结果未知：保留阻断、按原意图查证，返回依赖失败。
// 结算超时或查无记录时保留阻断。
// 返回依赖失败具名哨兵，不猜测结算。
// 原意图不换键重做。
func (s *Service) RetainGate(g Gate) (Gate, error) {
	current, ok := s.P.Gates.Gate(g.Key)
	if !ok {
		return g, fmt.Errorf("门禁查无记录，保留原意图: %w", domain.ErrUnavailable)
	}
	s.P.Gates.PutGate(current)
	return current, fmt.Errorf("门禁结算未知，保留阻断: %w", domain.ErrUnavailable)
}

// RejectGate 先持久拒绝再返回冲突；只释放本操作门禁，不透出无权标识。
// 已确认冲突先持久拒绝再返回冲突。
// 写可披露阻塞类别，只释放本操作门禁。
// 不透出无权任务、人员或资源标识。
func (s *Service) RejectGate(g Gate, category string) (Gate, error) {
	current := g
	current.Rejection = category
	s.P.Gates.PutGate(current)
	out, err := s.CloseGate(current, Evidence{Kind: EvidenceReject, Epoch: g.Epoch, Intent: g.Intent})
	if err != nil {
		return out, err
	}
	return out, domain.ErrState
}

// ExcludeOldEpoch 阻止接管后旧纪元提交；纪元不符按状态冲突处理。
// 接管后旧纪元不得提交。
// 先比对纪元，再比对台账当前登记。
// 不符按状态冲突，避免旧写入口绕过门禁。
func (s *Service) ExcludeOldEpoch(g Gate, epoch int64) error {
	current, ok := s.P.Gates.Gate(g.Key)
	if !ok || g.Epoch != epoch || current.Epoch != epoch {
		return domain.ErrState
	}
	return nil
}

// RegisterIntent 让调试受理／发布生效按原意图登记 OPEN。
// 先取得门禁的生命周期操作排斥新准入，形成双向竞争。
// 调试受理与发布生效按原意图登记 OPEN。
// 先取得门禁的生命周期操作排斥新准入。
// 由此形成在途受理与归档的双向竞争。
func (s *Service) RegisterIntent(kind, workflow, key string, epoch int64) error {
	for _, g := range s.P.Gates.Gates() {
		if g.Phase != PhaseOpen || g.Epoch != epoch || g.Released {
			continue
		}
		if !GateBlocks(g, BlockDebug) && !GateBlocks(g, BlockPublish) {
			continue
		}
		for _, t := range g.Targets {
			if t == workflow {
				return domain.ErrState
			}
		}
	}
	if old, ok := s.P.Gates.Intent(key); ok && old.Phase == PhaseClosed {
		return domain.ErrState
	}
	s.P.Gates.PutIntent(IntentFact{
		Key: key, Kind: kind, WorkflowID: workflow,
		Phase: PhaseOpen, Epoch: epoch,
	})
	return nil
}

// SettleIntent 同样只凭权威终态或永久拒绝证据关闭；查无记录不释放门禁。
// 关闭在途意图也只认权威终态或永久拒绝。
// 查无记录不释放门禁，关闭后不得重开。
// 坐标不符保留 OPEN 并继续按原键查证。
func (s *Service) SettleIntent(key string, e Evidence) error {
	f, ok := s.P.Gates.Intent(key)
	if !ok {
		return fmt.Errorf("原意图查无记录，保留阻断: %w", domain.ErrUnavailable)
	}
	if f.Phase == PhaseClosed || e.Kind != EvidenceTerminal && e.Kind != EvidenceReject {
		return domain.ErrUnavailable
	}
	f.Phase, f.ClosedBy = PhaseClosed, e.Kind
	s.P.Gates.PutIntent(f)
	return nil
}

// IntentKeyFor 给在途意图生成稳定键，与生命周期两阶段键互不复用。
// 在途意图键与生命周期两阶段键互不复用。
// 由意图类型、工作流与纪元构成。
// 用于后续按原键对账。
func IntentKeyFor(kind, workflow string, epoch int64) string {
	return fmt.Sprintf("%s:%s:%s:%d", keyIntent, kind, workflow, epoch)
}

// 边界小结：以下不变量由本文件规则与注入端口共同保证。
// 设计态空间与工作流各用自身修订，空间修订不替代草稿修订。
