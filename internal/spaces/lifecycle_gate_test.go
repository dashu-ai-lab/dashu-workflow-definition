package spaces

import (
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const gateEpoch = int64(1)

// TestStableKeysAndDurableBlocking 对应 6.4：两阶段独立稳定键、OPEN 原意图与持久阻断。
func TestStableKeysAndDurableBlocking(t *testing.T) {
	s, f := newFixture()
	intent := IntentKey(OpTransfer, "wf-a", gateEpoch)
	g, err := s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
	noErr(t, err)
	cases := []struct {
		name string
		ok   bool
	}{
		{name: "原意图登记", ok: g.Intent == intent && g.Phase == PhaseOpen},
		{name: "阻断阶段键", ok: g.Key == BlockKey(intent)},
		{name: "两阶段键独立", ok: BlockKey(intent) != SettleKey(intent)},
		{name: "键稳定可重放", ok: BlockKey(intent) == g.Key && SettleKey(intent) != g.Key},
		{name: "阻断新建", ok: GateBlocks(g, BlockDefinition)},
		{name: "阻断迁入", ok: GateBlocks(g, BlockTransfer)},
		{name: "阻断调试", ok: GateBlocks(g, BlockDebug)},
		{name: "阻断发布交接", ok: GateBlocks(g, BlockPublish)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok {
				t.Fatal("门禁登记不满足不变量")
			}
		})
	}
	again, err := s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
	noErr(t, err)
	if again.Key != g.Key || len(f.Gates()) != 1 {
		t.Fatal("同键重放产生了第二份阻断登记")
	}
}

// TestPermitsAscendingAndNoPartialCommit 对应 6.4：按工作流 ID 升序取齐许可，未获齐不提交。
func TestPermitsAscendingAndNoPartialCommit(t *testing.T) {
	s, _ := newFixture()
	targets := []string{"wf-c", "wf-a", "wf-b"}
	g, err := s.BeginGate(OpArchiveSpace, targets, gateEpoch)
	noErr(t, err)
	if !equalStrings(g.Targets, SortedTargets(targets)) {
		t.Fatal("多目标未按工作流 ID 升序排列")
	}
	cases := []struct {
		name, target string
		want         error
	}{
		{name: "乱序许可被拒", target: "wf-b", want: domain.ErrState},
		{name: "首目标", target: "wf-a"},
		{name: "次目标", target: "wf-b"},
		{name: "末目标", target: "wf-c"},
	}
	evidence := Evidence{Kind: EvidenceTerminal, Epoch: gateEpoch, Intent: g.Intent}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if AllPermits(g) {
				t.Fatal("许可未取齐却已被判为取齐")
			}
			out, err := s.Permit(g, tc.target)
			if tc.want != nil {
				wantErr(t, err, tc.want)
				return
			}
			noErr(t, err)
			g = out
			if tc.name != "末目标" {
				_, err := s.CommitGate(g, evidence, gateEpoch)
				wantErr(t, err, domain.ErrState)
			}
		})
	}
	if !AllPermits(g) {
		t.Fatal("按序登记后仍未取齐许可")
	}
	_, err = s.CommitGate(g, evidence, gateEpoch)
	noErr(t, err)
}

func equalStrings(a, b []string) bool {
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

// TestCloseGateEvidence 对应 6.4：仅权威终态或永久拒绝可关闭，关闭后不得重开。
func TestCloseGateEvidence(t *testing.T) {
	cases := []struct {
		name     string
		evidence Evidence
		permit   bool
		want     error
		closed   bool
	}{
		{name: "权威终态", evidence: Evidence{Kind: EvidenceTerminal, Epoch: gateEpoch},
			permit: true, closed: true},
		{name: "永久拒绝", evidence: Evidence{Kind: EvidenceReject, Epoch: gateEpoch}, closed: true},
		{name: "超时", evidence: Evidence{Kind: EvidenceTimeout, Epoch: gateEpoch},
			want: domain.ErrUnavailable},
		{name: "查无记录", evidence: Evidence{Kind: EvidenceNoRecord, Epoch: gateEpoch},
			want: domain.ErrUnavailable},
		{name: "未知", evidence: Evidence{Kind: EvidenceUnknown, Epoch: gateEpoch},
			want: domain.ErrUnavailable},
		{name: "坐标不符", evidence: Evidence{Kind: EvidenceTerminal, Epoch: gateEpoch, Intent: "other"},
			want: domain.ErrState},
		{name: "旧纪元", evidence: Evidence{Kind: EvidenceTerminal, Epoch: gateEpoch + 1},
			want: domain.ErrState},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			g, err := s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
			noErr(t, err)
			if tc.permit {
				g, err = s.Permit(g, "wf-a")
				noErr(t, err)
			}
			tc.evidence.Intent = g.Intent
			if tc.name == "坐标不符" {
				tc.evidence.Intent = "other"
			}
			out, err := s.CloseGate(g, tc.evidence)
			if tc.want != nil {
				wantErr(t, err, tc.want)
			} else {
				noErr(t, err)
				if out.Phase != PhaseClosed || out.ClosedBy != tc.evidence.Kind {
					t.Fatal("关闭记录未带证据类别")
				}
			}
			stored, _ := f.Gate(g.Key)
			if (stored.Phase == PhaseClosed) != tc.closed {
				t.Fatal("门禁关闭状态与证据不符")
			}
			if !tc.closed && !GateBlocks(stored, BlockDebug) {
				t.Fatal("超时或查无记录释放了门禁")
			}
			if _, ok := f.Gate(SettleKey(g.Intent)); ok != tc.closed {
				t.Fatal("结算阶段稳定键记录缺失或误写")
			}
			if tc.closed {
				_, err := s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
				wantErr(t, err, domain.ErrState)
			}
		})
	}
}

// TestTwoPhaseKeysAndOldEpoch 对应 6.4：两阶段独立稳定键、接管排除旧纪元提交。
func TestTwoPhaseKeysAndOldEpoch(t *testing.T) {
	s, f := newFixture()
	g, err := s.BeginGate(OpArchiveWorkflow, []string{"wf-a"}, gateEpoch)
	noErr(t, err)
	g, err = s.Permit(g, "wf-a")
	noErr(t, err)
	evidence := Evidence{Kind: EvidenceTerminal, Epoch: gateEpoch, Intent: g.Intent}
	_, err = s.CommitGate(g, evidence, gateEpoch+1)
	wantErr(t, err, domain.ErrState)
	if err := s.ExcludeOldEpoch(g, gateEpoch+1); err != domain.ErrState {
		t.Fatal("旧纪元未被排除")
	}
	closed, err := s.CommitGate(g, evidence, gateEpoch)
	noErr(t, err)
	cases := []struct {
		name string
		ok   bool
	}{
		{name: "阻断键仍记录", ok: f.gates[BlockKey(g.Intent)].Released && closed.Phase == PhaseClosed},
		{name: "结算键独立", ok: f.gates[SettleKey(g.Intent)].Phase == PhaseClosed},
		{name: "仅本键释放", ok: len(f.Gates()) == 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok {
				t.Fatal("两阶段稳定键或纪元排除不满足不变量")
			}
		})
	}
}

// TestBidirectionalRace 对应 6.4：在途受理与归档／迁入双向竞争。
func TestBidirectionalRace(t *testing.T) {
	cases := []struct {
		name        string
		intentFirst bool
		kind        string
		workflow    string
		want        error
	}{
		{name: "调试在途排斥迁入", intentFirst: true, kind: IntentDebug, workflow: "wf-a",
			want: domain.ErrState},
		{name: "发布在途排斥归档", intentFirst: true, kind: IntentPublish, workflow: "wf-a",
			want: domain.ErrState},
		{name: "门禁先到排斥调试受理", workflow: "wf-a", want: domain.ErrState},
		{name: "无关工作流可登记", workflow: "wf-z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			key := IntentKeyFor(tc.kind, tc.workflow, gateEpoch)
			var err error
			if tc.intentFirst {
				err = s.RegisterIntent(tc.kind, tc.workflow, key, gateEpoch)
				noErr(t, err)
				_, err = s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
			} else {
				_, err = s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
				noErr(t, err)
				err = s.RegisterIntent(tc.kind, tc.workflow, key, gateEpoch)
			}
			if tc.want != nil {
				wantErr(t, err, tc.want)
				return
			}
			noErr(t, err)
			if f.intents[key].Phase != PhaseOpen || len(f.Gates()) != 1 {
				t.Fatal("无关工作流登记或门禁状态异常")
			}
		})
	}
}

// TestTimeoutAndNoRecordRetainGate 对应 6.4：超时、查无记录与未知不释放门禁。
func TestTimeoutAndNoRecordRetainGate(t *testing.T) {
	s, f := newFixture()
	g, err := s.BeginGate(OpTransfer, []string{"wf-a"}, gateEpoch)
	noErr(t, err)
	cases := []struct {
		name string
		run  func() error
		want error
	}{
		{name: "结算超时", want: domain.ErrUnavailable, run: func() error {
			_, err := s.RetainGate(g)
			return err
		}},
		{name: "查无记录", want: domain.ErrUnavailable, run: func() error {
			return s.SettleIntent("missing", Evidence{Kind: EvidenceTerminal})
		}},
		{name: "超时证据", want: domain.ErrUnavailable, run: func() error {
			_, err := s.CloseGate(g, Evidence{Kind: EvidenceTimeout, Epoch: gateEpoch, Intent: g.Intent})
			return err
		}},
		{name: "未知证据关闭意图", want: domain.ErrUnavailable, run: func() error {
			key := IntentKeyFor(IntentDebug, "wf-a", gateEpoch)
			noErrErr := s.RegisterIntent(IntentDebug, "wf-b", key, gateEpoch)
			if noErrErr != nil {
				return noErrErr
			}
			return s.SettleIntent(key, Evidence{Kind: EvidenceUnknown})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantErr(t, tc.run(), tc.want)
			stored, ok := f.Gate(g.Key)
			if !ok || stored.Phase != PhaseOpen || !GateBlocks(stored, BlockPublish) {
				t.Fatal("未知结果释放了门禁")
			}
			if _, ok := f.Gate(SettleKey(g.Intent)); ok {
				t.Fatal("未知结果写入了结算记录")
			}
		})
	}
}

// TestGateBlocksOldWriteEntrypoint 对应 6.4：旧写入口不得绕过已持久阻断的门禁。
func TestGateBlocksOldWriteEntrypoint(t *testing.T) {
	cases := []struct {
		name   string
		target string
		want   error
	}{
		{name: "同空间新建被阻断", target: "same", want: domain.ErrState},
		{name: "无关空间不受影响", target: "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			sp, _ := setupShared(t, s, "team", "key-shared")
			_, err := s.BeginGate(OpArchiveSpace, []string{sp.ID}, sp.Epoch)
			noErr(t, err)
			target := sp.ID
			if tc.target == "other" {
				target = "space-other"
				f.spaces[target] = Space{ID: target, Kind: KindShared, Status: StatusActive}
			}
			_, err = s.CreateDraft(principal(), "key-new", target,
				CreateDraftInput{WorkflowID: "wf-new"})
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if len(f.drafts) != 0 {
					t.Fatal("门禁阻断下仍创建了草稿")
				}
				return
			}
			noErr(t, err)
			if len(f.drafts) != 1 {
				t.Fatal("无关空间新建被错误地阻断")
			}
		})
	}
}
