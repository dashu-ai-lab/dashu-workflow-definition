package spaces

import (
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestArchiveSpacePreconditions 对应 6.5：前置确认、持久拒绝与可披露阻塞类别。
func TestArchiveSpacePreconditions(t *testing.T) {
	cases := []struct {
		name       string
		facts      SpaceFacts
		failure    error
		categories []string
		want       error
	}{
		{name: "全部确认通过", facts: SpaceFacts{}},
		{name: "仍有未归档应用", facts: SpaceFacts{UnarchivedApps: 1},
			categories: []string{CategoryUnarchived}, want: domain.ErrState},
		{name: "仍有生效发布", facts: SpaceFacts{ActivePublications: 1},
			categories: []string{CategoryActivePublication}, want: domain.ErrState},
		{name: "在途试运行", facts: SpaceFacts{InFlightTrials: 1},
			categories: []string{CategoryInFlight}, want: domain.ErrState},
		{name: "在途发布", facts: SpaceFacts{InFlightPublications: 1},
			categories: []string{CategoryInFlight}, want: domain.ErrState},
		{name: "权威不可用", failure: domain.ErrAuthUnavailable, want: domain.ErrAuthUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			p := principal()
			sp, _ := setupShared(t, s, "team", "key-shared")
			f.spaceFacts[sp.ID] = tc.facts
			f.spaceFactErr = tc.failure
			other, err := s.BeginGate(OpTransfer, []string{"wf-z"}, sp.Epoch)
			noErr(t, err)
			reply, err := s.ArchiveSpace(p, "key-archive", sp.ID, f.spaces[sp.ID].ETag(), "cleanup")
			if tc.want != nil {
				wantErr(t, err, tc.want)
			} else {
				noErr(t, err)
			}
			if !equalStrings(reply.Categories, tc.categories) {
				t.Fatalf("阻塞类别 %v，期望 %v", reply.Categories, tc.categories)
			}
			for _, category := range reply.Categories {
				if strings.Contains(category, sp.ID) || strings.Contains(category, p.Employee) {
					t.Fatal("阻塞类别透出了无权标识")
				}
			}
			key := BlockKey(IntentKey(OpArchiveSpace, sp.ID, sp.Epoch))
			gate, ok := f.Gate(key)
			if !ok {
				t.Fatal("空间归档未先持久阻断")
			}
			if tc.want == nil {
				if f.spaces[sp.ID].Status != StatusArchived || reply.Receipt.Key != "key-archive" {
					t.Fatal("归档成功未原子提交状态与回执")
				}
				if !gate.Released || !GateBlocks(f.gates[other.Key], BlockDebug) {
					t.Fatal("归档成功释放了他键门禁或未释放本键")
				}
				return
			}
			if f.spaces[sp.ID].Status != StatusActive {
				t.Fatal("拒绝或未知路径改变了空间状态")
			}
			if _, ok := f.receipts["key-archive"]; ok {
				t.Fatal("拒绝或未知路径产生了回执")
			}
			if !GateBlocks(f.gates[other.Key], BlockDebug) {
				t.Fatal("拒绝路径级联释放了他键门禁")
			}
		})
	}
}

// TestArchivedSpaceForbidsChanges 对应 6.5：归档后默认隐藏且禁止新建、迁入与成员变更。
func TestArchivedSpaceForbidsChanges(t *testing.T) {
	s, f := newFixture()
	p := principal()
	sp, _ := setupShared(t, s, "team", "key-shared")
	personal, d := setupPersonal(t, s, f)
	_, err := s.ArchiveSpace(p, "key-archive", sp.ID, f.spaces[sp.ID].ETag(), "cleanup")
	noErr(t, err)
	cases := []struct {
		name string
		run  func() error
		want error
	}{
		{name: "禁止新建草稿", want: domain.ErrState, run: func() error {
			_, err := s.CreateDraft(p, "key-new", sp.ID, CreateDraftInput{WorkflowID: "wf-new"})
			return err
		}},
		{name: "禁止成员变更", want: domain.ErrState, run: func() error {
			_, err := s.AddMember(p, "key-member", sp.ID, f.spaces[sp.ID].ETag(),
				memberInput(sp.Enterprise, "employee-b", RoleRunner))
			return err
		}},
		{name: "禁止迁入归档空间", want: domain.ErrState, run: func() error {
			_, err := s.Transfer(p, "key-transfer", d.WorkflowID, f.drafts[d.WorkflowID].ETag(),
				TransferInput{TargetSpaceID: sp.ID})
			return err
		}},
		{name: "无权查看归档记录", want: domain.ErrDenied, run: func() error {
			f.decisions[judgeKey(ActViewArchived, sp.ID)] = Decision{Visible: true}
			_, err := s.GetSpace(p, sp.ID)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantErr(t, tc.run(), tc.want)
			if f.spaces[sp.ID].Status != StatusArchived || f.spaces[personal.ID].Kind != KindPersonal {
				t.Fatal("归档后状态被自助恢复")
			}
		})
	}
	page, err := s.ListSpaces(p, SpaceQuery{})
	noErr(t, err)
	for _, item := range page.Items {
		if item.ID == sp.ID {
			t.Fatal("归档空间未在默认列表中隐藏")
		}
	}
	if CapabilityAllowed("SELF_RESTORE") {
		t.Fatal("归档不应开放自助恢复能力")
	}
}

// TestArchiveWorkflow 对应 6.5：发布域停用生效绑定后返回原回执与新草稿 ETag。
func TestArchiveWorkflow(t *testing.T) {
	cases := []struct {
		name       string
		facts      WorkflowFacts
		failure    error
		categories []string
		want       error
	}{
		{name: "已停用且无在途", facts: WorkflowFacts{BindingsStopped: true}},
		{name: "仍有生效绑定", facts: WorkflowFacts{ActiveBindings: true},
			categories: []string{CategoryActivePublication}, want: domain.ErrState},
		{name: "仍有在途操作", facts: WorkflowFacts{BindingsStopped: true, InFlight: true},
			categories: []string{CategoryInFlight}, want: domain.ErrState},
		{name: "权威不可用", failure: domain.ErrUnavailable, want: domain.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			p := principal()
			sp, d := setupPersonal(t, s, f)
			f.workflowFacts[d.WorkflowID] = tc.facts
			f.workflowErr = tc.failure
			other, err := s.BeginGate(OpTransfer, []string{"wf-z"}, sp.Epoch)
			noErr(t, err)
			reply, err := s.ArchiveWorkflow(p, "key-archive", d.WorkflowID,
				f.drafts[d.WorkflowID].ETag(), "cleanup")
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if !equalStrings(reply.Categories, tc.categories) {
					t.Fatalf("阻塞类别 %v，期望 %v", reply.Categories, tc.categories)
				}
				for _, category := range reply.Categories {
					if strings.Contains(category, d.WorkflowID) {
						t.Fatal("阻塞类别透出了工作流标识")
					}
				}
				if !GateBlocks(f.gates[other.Key], BlockDebug) {
					t.Fatal("拒绝路径级联释放了他键门禁")
				}
				return
			}
			noErr(t, err)
			if reply.Receipt.Key != "key-archive" || reply.ETag != f.drafts[d.WorkflowID].ETag() {
				t.Fatal("成功未返回原回执与新草稿 ETag")
			}
			if f.drafts[d.WorkflowID].Revision != d.Revision+1 {
				t.Fatal("工作流归档未推进草稿修订")
			}
			key := BlockKey(IntentKey(OpArchiveWorkflow, d.WorkflowID, sp.Epoch))
			if !f.gates[key].Released || !GateBlocks(f.gates[other.Key], BlockPublish) {
				t.Fatal("成功时未只释放本操作门禁")
			}
			again, err := s.ArchiveWorkflow(p, "key-archive", d.WorkflowID,
				f.drafts[d.WorkflowID].ETag(), "cleanup")
			noErr(t, err)
			if !again.Replayed || again.Receipt.OperationID != reply.Receipt.OperationID {
				t.Fatal("同键重放未返回原回执")
			}
		})
	}
}
