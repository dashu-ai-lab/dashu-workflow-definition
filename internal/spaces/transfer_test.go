package spaces

import (
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// transferFixture 建立个人空间、唯一草稿、目标共享空间与可授权权威事实。
func transferFixture(t *testing.T) (*Service, *fakeStore, Space, Space, Draft) {
	t.Helper()
	s, f := newFixture()
	personal, d := setupPersonal(t, s, f)
	shared, _ := setupShared(t, s, "team", "key-shared")
	f.workflowFacts[d.WorkflowID] = WorkflowFacts{}
	return s, f, personal, shared, d
}

// TestTransferHappyPath 对应 6.3：原 ID 归属更新、修订推进、迁入审计与同键重放。
func TestTransferHappyPath(t *testing.T) {
	s, f, personal, shared, d := transferFixture(t)
	p := principal()
	snap, err := s.Seal(p, "key-seal", d.WorkflowID, d.ETag())
	noErr(t, err)
	reply, err := s.Transfer(p, "key-transfer", d.WorkflowID, d.ETag(),
		TransferInput{TargetSpaceID: shared.ID})
	noErr(t, err)
	snapshots := f.snapshots[d.WorkflowID]
	sealed := len(snapshots) == 1 && snapshots[0].Digest == snap.Digest && snapshots[0].Body == snap.Body
	gateKey := BlockKey(IntentKey(OpTransfer, d.WorkflowID, personal.Epoch))
	cases := []struct {
		name string
		ok   bool
	}{
		{name: "原 ID 不变", ok: reply.Draft.WorkflowID == d.WorkflowID},
		{name: "归属改为目标空间", ok: reply.Draft.SpaceID == shared.ID && reply.Draft.Owner == shared.Owner},
		{name: "草稿修订推进", ok: reply.Draft.Revision == d.Revision+1},
		{name: "新草稿 ETag", ok: reply.ETag == reply.Draft.ETag() && reply.ETag != d.ETag()},
		{name: "唯一草稿未被复制", ok: len(f.drafts) == 1},
		{name: "DSL 未被改写", ok: reply.Draft.DSL == d.DSL},
		{name: "封存快照未改写", ok: sealed},
		{name: "未迁移资源授权", ok: !reply.ResourceGrantsMigrated},
		{name: "未改写历史快照", ok: !reply.SnapshotsRewritten},
		{name: "迁入审计已记录", ok: reply.Audit.Operation == OpTransfer &&
			reply.Audit.SpaceID == shared.ID && len(f.Entries()) == 1},
		{name: "空间修订不替代草稿修订", ok: f.spaces[personal.ID].Revision == personal.Revision &&
			f.spaces[shared.ID].Revision == shared.Revision},
		{name: "只释放本操作门禁", ok: f.gates[gateKey].Released},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok {
				t.Fatal("迁入提交不满足不变量")
			}
		})
	}
	again, err := s.Transfer(p, "key-transfer", d.WorkflowID, d.ETag(),
		TransferInput{TargetSpaceID: shared.ID})
	noErr(t, err)
	if !again.Replayed || again.Draft.SpaceID != shared.ID {
		t.Fatal("同键重放未返回原回执")
	}
	if f.drafts[d.WorkflowID].Revision != reply.Draft.Revision {
		t.Fatal("同键重放重复推进修订")
	}
}

// TestTransferFailures 对应 6.3：目标不可授权 409001 语义、权威不可用 503002/503003 语义。
func TestTransferFailures(t *testing.T) {
	cases := []struct {
		name       string
		prepare    func(*fakeStore, Draft, Space)
		tag        string
		want       error
		wantIntent bool
		wantGate   string
	}{
		{name: "目标明确不可授权", want: domain.ErrState, wantIntent: true,
			wantGate: CategoryNotAuthorizable,
			prepare:  func(f *fakeStore, _ Draft, _ Space) { f.verdict = DependencyVerdict{} }},
		{name: "判权权威不可用", want: domain.ErrAuthUnavailable, wantIntent: true,
			prepare: func(f *fakeStore, _ Draft, _ Space) { f.verdictErr = domain.ErrAuthUnavailable }},
		{name: "依赖权威不可用", want: domain.ErrUnavailable, wantIntent: true,
			prepare: func(f *fakeStore, _ Draft, _ Space) { f.verdictErr = domain.ErrUnavailable }},
		{name: "发布事实权威不可用", want: domain.ErrAuthUnavailable, wantIntent: true,
			prepare: func(f *fakeStore, _ Draft, _ Space) { f.workflowErr = domain.ErrAuthUnavailable }},
		{name: "曾正式发布", want: domain.ErrState, wantGate: CategoryStateConflict,
			prepare: func(f *fakeStore, d Draft, _ Space) {
				f.workflowFacts[d.WorkflowID] = WorkflowFacts{Published: true}
			}},
		{name: "在途发布操作", want: domain.ErrState, wantGate: CategoryStateConflict,
			prepare: func(f *fakeStore, d Draft, _ Space) {
				f.workflowFacts[d.WorkflowID] = WorkflowFacts{InFlight: true}
			}},
		{name: "草稿强标签过期", tag: "draft:stale", want: domain.ErrCondition},
		{name: "源转移权不足", want: domain.ErrDenied,
			prepare: func(f *fakeStore, _ Draft, _ Space) {
				f.decisions[ActTransferSource] = Decision{Visible: true}
			}},
		{name: "目标接收权不足", want: domain.ErrDenied,
			prepare: func(f *fakeStore, _ Draft, _ Space) {
				f.decisions[ActAcceptSpace] = Decision{Visible: true}
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, personal, shared, d := transferFixture(t)
			if tc.prepare != nil {
				tc.prepare(f, d, shared)
			}
			tag := d.ETag()
			if tc.tag != "" {
				tag = tc.tag
			}
			reply, err := s.Transfer(principal(), "key-transfer", d.WorkflowID, tag,
				TransferInput{TargetSpaceID: shared.ID})
			wantErr(t, err, tc.want)
			if f.drafts[d.WorkflowID].SpaceID != personal.ID {
				t.Fatal("失败路径更新了归属")
			}
			if f.drafts[d.WorkflowID].Revision != d.Revision {
				t.Fatal("失败路径推进了修订")
			}
			if _, ok := f.receipts["key-transfer"]; ok {
				t.Fatal("失败路径产生了回执")
			}
			gate, ok := f.Gate(BlockKey(IntentKey(OpTransfer, d.WorkflowID, personal.Epoch)))
			if !ok {
				return
			}
			if tc.wantGate != "" && (gate.Rejection != tc.wantGate || !gate.Released) {
				t.Fatal("已确认冲突未持久拒绝并释放本操作门禁")
			}
			if tc.wantGate == "" && (gate.Phase != PhaseOpen || !GateBlocks(gate, BlockDebug)) {
				t.Fatal("权威未知未保留阻断")
			}
			if reply.Draft.DSL != "" {
				t.Fatal("失败路径返回了草稿正文")
			}
		})
	}
}

// TestTransferIntentPreservedForReconciliation 对应 6.3：权威不可用保留原意图、不改封存快照。
func TestTransferIntentPreservedForReconciliation(t *testing.T) {
	s, f, personal, shared, d := transferFixture(t)
	p := principal()
	snap, err := s.Seal(p, "key-seal", d.WorkflowID, d.ETag())
	noErr(t, err)
	f.verdictErr = domain.ErrAuthUnavailable
	wantErr(t, func() error {
		_, err := s.Transfer(p, "key-transfer", d.WorkflowID, d.ETag(),
			TransferInput{TargetSpaceID: shared.ID})
		return err
	}(), domain.ErrAuthUnavailable)
	key := keyIntent + ":" + OpTransfer + ":" + "key-transfer"
	cases := []struct {
		name string
		ok   bool
	}{
		{name: "原意图 OPEN 保留", ok: f.intents[key].Phase == PhaseOpen &&
			f.intents[key].WorkflowID == d.WorkflowID},
		{name: "门禁仍阻断", ok: GateBlocks(f.gates[BlockKey(IntentKey(OpTransfer,
			d.WorkflowID, personal.Epoch))], BlockPublish)},
		{name: "封存快照未改写", ok: f.snapshots[d.WorkflowID][0].VersionID == snap.VersionID &&
			f.snapshots[d.WorkflowID][0].Body == snap.Body},
		{name: "未自动改绑", ok: f.drafts[d.WorkflowID].DSL == d.DSL && len(f.targetChecks) == 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.ok {
				t.Fatal("权威不可用分支不满足对账不变量")
			}
		})
	}
}

// TestTransferBoundary 对应 6.3：仅个人到共享，目标归档或来源共享均拒绝。
func TestTransferBoundary(t *testing.T) {
	cases := []struct {
		name      string
		firstMove bool
		archive   bool
		want      error
	}{
		{name: "共享到共享", firstMove: true, want: domain.ErrState},
		{name: "目标归档", archive: true, want: domain.ErrState},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f, _, shared, d := transferFixture(t)
			p := principal()
			if tc.firstMove {
				_, err := s.Transfer(p, "k1", d.WorkflowID, d.ETag(),
					TransferInput{TargetSpaceID: shared.ID})
				noErr(t, err)
			}
			if tc.archive {
				sp := f.spaces[shared.ID]
				sp.Status = StatusArchived
				f.PutSpace(sp)
			}
			tag := f.drafts[d.WorkflowID].ETag()
			_, err := s.Transfer(p, "k2", d.WorkflowID, tag,
				TransferInput{TargetSpaceID: shared.ID})
			wantErr(t, err, tc.want)
		})
	}
}
