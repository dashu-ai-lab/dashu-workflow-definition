package spaces

import (
	"errors"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestEnsurePersonalReplay 对应 6.1：同企业员工唯一，同键重放不产生第二空间。
func TestEnsurePersonalReplay(t *testing.T) {
	s, f := newFixture()
	cases := []struct {
		name, key, employee string
		wantReplayed        bool
		wantSpaces          int
	}{
		{name: "首次初始化", key: "key-a", employee: "employee-a", wantSpaces: 1},
		{name: "同键重放", key: "key-a", employee: "employee-a", wantReplayed: true, wantSpaces: 1},
		{name: "同员工换键", key: "key-b", employee: "employee-a", wantSpaces: 1},
		{name: "他员工首次", key: "key-c", employee: "employee-b", wantSpaces: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := principal()
			p.Employee = tc.employee
			reply, err := s.EnsurePersonal(p, tc.key)
			noErr(t, err)
			if reply.Replayed != tc.wantReplayed {
				t.Fatalf("重放标志 %v，期望 %v", reply.Replayed, tc.wantReplayed)
			}
			if len(f.spaces) != tc.wantSpaces {
				t.Fatalf("空间数 %d，期望 %d", len(f.spaces), tc.wantSpaces)
			}
			if _, ok := f.PersonalOf(p.Enterprise, p.Employee); !ok {
				t.Fatal("个人空间未按企业与员工唯一登记")
			}
			if reply.Space.Kind != KindPersonal || reply.ETag != reply.Space.ETag() {
				t.Fatal("首次进入未返回个人空间与强 ETag")
			}
		})
	}
}

// TestOrdinaryGetDoesNotInitialize 对应 6.1：普通 GET 只读，不触发初始化。
func TestOrdinaryGetDoesNotInitialize(t *testing.T) {
	p := principal()
	cases := []struct {
		name string
		run  func(*Service) error
	}{
		{name: "列出空间", run: func(s *Service) error { _, err := s.ListSpaces(p, SpaceQuery{}); return err }},
		{name: "读取空间", run: func(s *Service) error { _, err := s.GetSpace(p, "missing"); return err }},
		{name: "切换视图", run: func(s *Service) error { _, err := s.SwitchView(p, "missing"); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			_ = tc.run(s)
			if len(f.spaces) != 0 || len(f.personal) != 0 {
				t.Fatal("普通 GET 触发了个人空间初始化")
			}
			if len(f.receipts) != 0 {
				t.Fatal("普通 GET 产生了写回执")
			}
		})
	}
}

// TestUniqueDraftAndSealedHistory 对应 6.1：唯一可变草稿、切换视图不复制草稿、封存不覆盖历史。
func TestUniqueDraftAndSealedHistory(t *testing.T) {
	s, f := newFixture()
	p := principal()
	sp, d := setupPersonal(t, s, f)
	cases := []struct {
		name, key string
		wantCount int
	}{
		{name: "首次封存", key: "seal-a", wantCount: 1},
		{name: "再次封存", key: "seal-b", wantCount: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap, err := s.Seal(p, tc.key, d.WorkflowID, d.ETag())
			noErr(t, err)
			if len(f.snapshots[d.WorkflowID]) != tc.wantCount {
				t.Fatalf("封存数 %d，期望 %d", len(f.snapshots[d.WorkflowID]), tc.wantCount)
			}
			if snap.Body != d.DSL || snap.Digest != d.Digest {
				t.Fatal("封存快照内容应与草稿一致")
			}
		})
	}
	view, err := s.SwitchView(p, sp.ID)
	noErr(t, err)
	if len(view.Drafts) != 1 || len(f.drafts) != 1 || view.Drafts[0].WorkflowID != d.WorkflowID {
		t.Fatal("切换视图复制或新增了草稿")
	}
	first := f.snapshots[d.WorkflowID][0]
	second := f.snapshots[d.WorkflowID][1]
	if first.VersionID == second.VersionID || first.Body != second.Body {
		t.Fatal("历史封存被覆盖或版本 ID 复用")
	}
	if f.drafts[d.WorkflowID].Revision != d.Revision {
		t.Fatal("封存不应改变草稿修订")
	}
}

// TestSpaceAndDraftRevisionsIndependent 对应 6.1：空间与工作流各用自身修订。
func TestSpaceAndDraftRevisionsIndependent(t *testing.T) {
	s, f := newFixture()
	p := principal()
	personal, d := setupPersonal(t, s, f)
	shared, _ := setupShared(t, s, "team", "key-shared")
	cases := []struct {
		name string
		run  func() error
	}{
		{name: "成员变更", run: func() error {
			_, err := s.AddMember(p, "key-member", shared.ID, f.spaces[shared.ID].ETag(),
				memberInput(shared.Enterprise, "employee-b", RoleEditor))
			return err
		}},
		{name: "空间改名", run: func() error {
			name := "team-renamed"
			_, err := s.UpdateSpace(p, "key-patch", shared.ID, f.spaces[shared.ID].ETag(),
				PatchSpaceInput{Name: &name})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeSpace := f.spaces[shared.ID].Revision
			beforeDraft := f.drafts[d.WorkflowID].Revision
			noErr(t, tc.run())
			if f.spaces[shared.ID].Revision <= beforeSpace {
				t.Fatal("空间变更未推进空间修订")
			}
			if f.drafts[d.WorkflowID].Revision != beforeDraft {
				t.Fatal("空间修订被当作草稿修订")
			}
			if f.spaces[personal.ID].Revision != personal.Revision {
				t.Fatal("个人空间修订被无关操作推进")
			}
		})
	}
}

// TestPersonalBoundaryAndReplayConflict 对应 6.1／6.2：个人空间不可加成员，同键异参为幂等冲突。
func TestPersonalBoundaryAndReplayConflict(t *testing.T) {
	s, f := newFixture()
	p := principal()
	sp, _ := setupPersonal(t, s, f)
	cases := []struct {
		name string
		run  func() error
		want error
	}{
		{name: "个人空间加成员", want: domain.ErrState, run: func() error {
			_, err := s.AddMember(p, "key-member", sp.ID, sp.ETag(),
				memberInput(sp.Enterprise, "employee-b", RoleEditor))
			return err
		}},
		{name: "同键异参重放", want: domain.ErrReplay, run: func() error {
			_, err := s.CreateShared(p, "key-personal", CreateSpaceInput{Name: "other"})
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := f.spaces[sp.ID].Revision
			wantErr(t, tc.run(), tc.want)
			if f.spaces[sp.ID].Revision != before || len(f.members) != 0 {
				t.Fatal("拒绝路径推进了空间修订或写入成员")
			}
		})
	}
}

func TestStrongTagMustMatchResourceType(t *testing.T) {
	s, f := newFixture()
	p := principal()
	sp, d := setupPersonal(t, s, f)
	cases := []struct {
		name, tag string
		want      error
	}{
		{name: "草稿标签当空间标签", tag: d.ETag(), want: domain.ErrCondition},
		{name: "空标签", tag: "", want: domain.ErrCondition},
		{name: "旧空间标签", tag: "space:stale", want: domain.ErrCondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := "renamed"
			_, err := s.UpdateSpace(p, "key-x", sp.ID, tc.tag, PatchSpaceInput{Name: &name})
			if !errors.Is(err, tc.want) {
				t.Fatalf("期望 %v，实际 %v", tc.want, err)
			}
			if f.spaces[sp.ID].Name != sp.Name {
				t.Fatal("条件失败后仍改动了空间")
			}
		})
	}
}
