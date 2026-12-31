package spaces

import (
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestRoleTemplate 对应 6.2：三类角色只作空间模板，不授予资源／调试／发布／审批权。
func TestRoleTemplate(t *testing.T) {
	cases := []struct {
		name, role, action string
		want               bool
	}{
		{name: "管理员管成员", role: RoleAdmin, action: ActAddMember, want: true},
		{name: "编辑读草稿", role: RoleEditor, action: ActReadDraft, want: true},
		{name: "运行读空间", role: RoleRunner, action: ActGetSpace, want: true},
		{name: "运行不读草稿", role: RoleRunner, action: ActReadDraft},
		{name: "运行不管成员", role: RoleRunner, action: ActAddMember},
		{name: "管理员不获资源权", role: RoleAdmin, action: ActUseResource},
		{name: "编辑不获调试权", role: RoleEditor, action: ActDebug},
		{name: "管理员不获发布权", role: RoleAdmin, action: ActPublish},
		{name: "管理员不获审批权", role: RoleAdmin, action: ActApprove},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RoleAllows(tc.role, tc.action); got != tc.want {
				t.Fatalf("角色模板判定 %v，期望 %v", got, tc.want)
			}
		})
	}
}

// TestMemberStrongETag 对应 6.2：成员写使用空间强 ETag 并推进空间修订。
func TestMemberStrongETag(t *testing.T) {
	s, f := newFixture()
	p := principal()
	sp, tag := setupShared(t, s, "team", "key-shared")
	input := memberInput(sp.Enterprise, "employee-b", RoleEditor)
	cases := []struct {
		name, key, tag string
		input          MemberInput
		current        bool
		want           error
	}{
		{name: "过期标签", key: "key-stale", tag: "space:stale", input: input, want: domain.ErrCondition},
		{name: "草稿标签误用", key: "key-draft-tag", tag: "draft:wf-a:1:x", input: input,
			want: domain.ErrCondition},
		{name: "合法写入", key: "key-add", tag: tag, input: input},
		{name: "重复关系", key: "key-dup", input: input, current: true, want: domain.ErrState},
		{name: "跨企业员工", key: "key-other", current: true, input: MemberInput{
			Ref: "employee-c", Enterprise: "other", Role: RoleRunner, Valid: true,
		}, want: domain.ErrInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := f.spaces[sp.ID].Revision
			tag := tc.tag
			if tc.current {
				tag = f.spaces[sp.ID].ETag()
			}
			reply, err := s.AddMember(p, tc.key, sp.ID, tag, tc.input)
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if f.spaces[sp.ID].Revision != before {
					t.Fatal("拒绝路径推进了空间修订")
				}
				return
			}
			noErr(t, err)
			if reply.ETag == tag || reply.ETag != f.spaces[sp.ID].ETag() {
				t.Fatal("成员变更未给出新空间 ETag")
			}
			if f.spaces[sp.ID].Revision != before+1 {
				t.Fatal("成员变更未推进空间修订")
			}
		})
	}
}

// TestLastAdminProtection 对应 6.2：降级、移除或退出不得使共享空间无有效管理员。
func TestLastAdminProtection(t *testing.T) {
	cases := []struct {
		name string
		run  func(*Service, *fakeStore, Space) error
	}{
		{name: "降级最后管理员", run: func(s *Service, f *fakeStore, sp Space) error {
			_, err := s.UpdateMemberRole(principal(), "k1", sp.ID, "employee-a",
				f.spaces[sp.ID].ETag(), RoleEditor)
			return err
		}},
		{name: "移除最后管理员", run: func(s *Service, f *fakeStore, sp Space) error {
			_, err := s.RemoveMember(principal(), "k2", sp.ID, "employee-a", f.spaces[sp.ID].ETag())
			return err
		}},
		{name: "最后管理员退出", run: func(s *Service, f *fakeStore, sp Space) error {
			_, err := s.Depart(principal(), "k3", sp.ID, f.spaces[sp.ID].ETag())
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			sp, _ := setupShared(t, s, "team", "key-shared")
			before := f.spaces[sp.ID].Revision
			wantErr(t, tc.run(s, f, sp), domain.ErrState)
			if f.spaces[sp.ID].Revision != before {
				t.Fatal("最后管理员保护失败且推进了空间修订")
			}
			if _, ok := f.Member(sp.ID, "employee-a"); !ok {
				t.Fatal("最后管理员关系被移除")
			}
		})
	}
}

// TestRunnerCannotReadDraft 对应 6.2：仅有运行权的成员按对象隐藏拒绝读草稿。
func TestRunnerCannotReadDraft(t *testing.T) {
	cases := []struct {
		name, role string
		want       error
	}{
		{name: "RUNNER 读草稿", role: RoleRunner, want: domain.ErrNotFound},
		{name: "EDITOR 读草稿", role: RoleEditor},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newFixture()
			sp, tag := setupShared(t, s, "team", "key-shared")
			_, err := s.AddMember(principal(), "key-add", sp.ID, tag,
				memberInput(sp.Enterprise, "reader", tc.role))
			noErr(t, err)
			_, err = s.CreateDraft(principal(), "key-draft", sp.ID,
				CreateDraftInput{WorkflowID: "wf-a", DSL: "dsl-a"})
			noErr(t, err)
			reader := principal()
			reader.Employee = "reader"
			got, err := s.ReadDraft(reader, "wf-a")
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if got.DSL != "" {
					t.Fatal("拒绝路径泄露了草稿正文")
				}
				return
			}
			noErr(t, err)
			if got.DSL != "dsl-a" {
				t.Fatal("编辑角色应能读到唯一草稿")
			}
		})
	}
}

// TestDepartureReplay 对应 6.2：退出重放仅在仍获回执访问权时返回原 space_id。
func TestDepartureReplay(t *testing.T) {
	cases := []struct {
		name     string
		decision Decision
		set      bool
		failure  error
		want     error
	}{
		{name: "仍有权回原回执", decision: Decision{Visible: true, Allow: true}, set: true},
		{name: "已失权", decision: Decision{Visible: true}, set: true, want: domain.ErrDenied},
		{name: "回执不可见", set: true, want: domain.ErrNotFound},
		{name: "权威不可用", failure: domain.ErrAuthUnavailable, want: domain.ErrAuthUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			sp, tag := setupShared(t, s, "team", "key-shared")
			_, err := s.AddMember(principal(), "key-add", sp.ID, tag,
				memberInput(sp.Enterprise, "employee-b", RoleAdmin))
			noErr(t, err)
			leaver := principal()
			leaver.Employee = "employee-b"
			_, err = s.Depart(leaver, "key-depart", sp.ID, f.spaces[sp.ID].ETag())
			noErr(t, err)
			if tc.set {
				f.decisions[judgeKey(ActReceipt, sp.ID)] = tc.decision
			}
			if tc.failure != nil {
				f.failures[judgeKey(ActReceipt, sp.ID)] = tc.failure
			}
			reply, err := s.Depart(leaver, "key-depart", sp.ID, f.spaces[sp.ID].ETag())
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if reply.SpaceID != "" {
					t.Fatal("失权重放仍返回了空间标识")
				}
				return
			}
			noErr(t, err)
			if !reply.Replayed || reply.SpaceID != sp.ID {
				t.Fatal("重放未返回原 {space_id}")
			}
		})
	}
}

// TestListOrderingAndCursorBinding 对应 6.2：列表降序、成员升序与游标绑定。
func TestListOrderingAndCursorBinding(t *testing.T) {
	s, f := newFixture()
	p := principal()
	first, _ := setupShared(t, s, "first", "key-1")
	second, _ := setupShared(t, s, "second", "key-2")
	third, _ := setupShared(t, s, "third", "key-3")
	cases := []struct {
		name   string
		status string
		want   int
	}{
		{name: "默认活跃列表", want: 3},
		{name: "归档列表为空", status: StatusArchived, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := s.ListSpaces(p, SpaceQuery{Status: tc.status})
			noErr(t, err)
			if len(page.Items) != tc.want {
				t.Fatalf("列表项 %d，期望 %d", len(page.Items), tc.want)
			}
			for i := 1; i < len(page.Items); i++ {
				prev, cur := page.Items[i-1], page.Items[i]
				if prev.Updated < cur.Updated || prev.Updated == cur.Updated && prev.ID < cur.ID {
					t.Fatal("列表未按 (updated_at,space_id) DESC")
				}
			}
			if len(page.Items) > 0 && (page.Next.Principal != p.KeyDomain() ||
				page.Next.Revision != f.spaces[third.ID].Revision) {
				t.Fatal("列表游标未绑定授权主体与修订")
			}
		})
	}
	page, err := s.ListSpaces(p, SpaceQuery{})
	noErr(t, err)
	if len(page.Items) != 3 || page.Items[0].ID == first.ID {
		t.Fatal("降序首项应为最新创建的空间")
	}
	_, err = s.AddMember(p, "key-m", second.ID, f.spaces[second.ID].ETag(),
		memberInput(second.Enterprise, "employee-c", RoleRunner))
	noErr(t, err)
	wantErr(t, func() error {
		_, err := s.ListSpaces(p, SpaceQuery{Cursor: page.Next})
		return err
	}(), domain.ErrCondition)
	other := p
	other.Employee = "employee-z"
	wantErr(t, func() error {
		_, err := s.ListSpaces(other, SpaceQuery{Cursor: page.Next})
		return err
	}(), domain.ErrCondition)
}

// TestMemberListCursor 对应 6.2：成员按 member_ref ASC，游标绑定空间修订与授权。
func TestMemberListCursor(t *testing.T) {
	s, _ := newFixture()
	p := principal()
	sp, tag := setupShared(t, s, "team", "key-shared")
	_, err := s.AddMember(p, "key-add", sp.ID, tag,
		memberInput(sp.Enterprise, "employee-z", RoleRunner))
	noErr(t, err)
	page, err := s.ListMembers(p, sp.ID, MemberQuery{})
	noErr(t, err)
	if len(page.Items) != 2 || page.Items[0].Ref > page.Items[1].Ref {
		t.Fatal("成员未按 member_ref ASC")
	}
	if page.Next == "" {
		t.Fatal("成员分页未给出游标")
	}
	wantErr(t, func() error {
		_, err := s.ListMembers(p, sp.ID, MemberQuery{Cursor: "1|employee-a|" + p.KeyDomain()})
		return err
	}(), domain.ErrCondition)
	noErr(t, func() error {
		_, err := s.ListMembers(p, sp.ID, MemberQuery{Cursor: page.Next})
		return err
	}())
}
