package spaces

import (
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestAuthorityUnavailableFailsClosed 对应 6.6：权威不可用不返回列表、对象或旧回执。
func TestAuthorityUnavailableFailsClosed(t *testing.T) {
	cases := []struct {
		name string
		run  func(*Service, *fakeStore) (string, error)
	}{
		{name: "不返回列表", run: func(s *Service, f *fakeStore) (string, error) {
			page, err := s.ListSpaces(principal(), SpaceQuery{})
			if err != nil {
				return "", err
			}
			return strings.Join(spaceIDs(page.Items), ","), nil
		}},
		{name: "不返回对象", run: func(s *Service, f *fakeStore) (string, error) {
			reply, err := s.GetSpace(principal(), "space-a")
			return reply.Space.ID, err
		}},
		{name: "不返回草稿正文", run: func(s *Service, f *fakeStore) (string, error) {
			d, err := s.ReadDraft(principal(), "wf-a")
			return d.DSL, err
		}},
		{name: "不返回旧回执", run: func(s *Service, f *fakeStore) (string, error) {
			reply, err := s.EnsurePersonal(principal(), "key-personal")
			return reply.Space.ID, err
		}},
		{name: "不返回成员列表", run: func(s *Service, f *fakeStore) (string, error) {
			page, err := s.ListMembers(principal(), "space-a", MemberQuery{})
			return page.Next, err
		}},
		{name: "不返回转发数据", run: func(s *Service, f *fakeStore) (string, error) {
			out, err := s.Forward(principal(), ForwardRequest{Operation: ActListSpaces})
			return out.Data, err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			setupPersonal(t, s, f)
			before := len(f.judged)
			f.failures[""] = domain.ErrAuthUnavailable
			data, err := tc.run(s, f)
			wantErr(t, err, domain.ErrAuthUnavailable)
			if data != "" {
				t.Fatalf("权威不可用仍返回了业务数据：%s", data)
			}
			if len(f.judged) <= before {
				t.Fatal("未发起在线判权")
			}
		})
	}
}

func spaceIDs(items []Space) []string {
	out := []string{}
	for _, sp := range items {
		out = append(out, sp.ID)
	}
	return out
}

// TestObjectHidden 对应 6.6：对象明确不可见按 404001 语义隐藏。
func TestObjectHidden(t *testing.T) {
	cases := []struct {
		name   string
		action string
		target string
		run    func(*Service, string) error
	}{
		{name: "空间对象隐藏", action: ActGetSpace, target: "space-a",
			run: func(s *Service, target string) error {
				_, err := s.GetSpace(principal(), target)
				return err
			}},
		{name: "草稿对象隐藏", action: ActReadDraft, target: "wf-a",
			run: func(s *Service, target string) error {
				_, err := s.ReadDraft(principal(), target)
				return err
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			setupPersonal(t, s, f)
			f.decisions[judgeKey(tc.action, tc.target)] = Decision{}
			wantErr(t, tc.run(s, tc.target), domain.ErrNotFound)
		})
	}
}

// TestBFFZeroTableForward 对应 6.6：BFF 仅转发且零业务表，权威失败时失败关闭。
func TestBFFZeroTableForward(t *testing.T) {
	cases := []struct {
		name    string
		failure error
		want    error
	}{
		{name: "正常转发"},
		{name: "下游不可用", failure: domain.ErrUnavailable, want: domain.ErrUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			f.forwardData = "envelope"
			f.forwardErr = tc.failure
			req := ForwardRequest{Operation: ActListSpaces, Path: "/workflow-spaces", Body: "{}"}
			out, err := s.Forward(principal(), req)
			if tc.want != nil {
				wantErr(t, err, tc.want)
				if out.Data != "" {
					t.Fatal("失败路径返回了转发数据")
				}
				return
			}
			noErr(t, err)
			if out.Data != "envelope" || len(f.forwarded) != 1 || f.forwarded[0] != req {
				t.Fatal("转发被改写或追加了业务表字段")
			}
			if BusinessTableFields(req) != 0 {
				t.Fatal("BFF 信封含业务表字段")
			}
		})
	}
}

// TestResponsibilityBoundary 对应 6.6：无跨域能力且登记归属冲突。
func TestResponsibilityBoundary(t *testing.T) {
	cases := []struct {
		name       string
		capability string
	}{
		{name: "不写任务终态", capability: CapTaskTerminal},
		{name: "不维护对象授权表", capability: CapObjectAuth},
		{name: "不创建活动发布绑定", capability: CapActiveBinding},
		{name: "不作出批准决定", capability: CapApproval},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newFixture()
			if CapabilityAllowed(tc.capability) {
				t.Fatal("本域不应具备跨域能力")
			}
			wantErr(t, s.RejectCapability(principal(), tc.capability), domain.ErrDenied)
			audits := f.Entries()
			if len(audits) != 1 || audits[0].Operation != "RESPONSIBILITY_CONFLICT" ||
				audits[0].Outcome != tc.capability {
				t.Fatal("越界请求未登记归属冲突")
			}
		})
	}
}

// TestDelegationAndKeyDomain 对应 6.6：原员工委托稳定主体与在线判权坐标。
func TestDelegationAndKeyDomain(t *testing.T) {
	p := principal()
	cases := []struct {
		name   string
		mutate func(*Principal)
		equal  bool
	}{
		{name: "原委托不变", equal: true},
		{name: "换员工主体", mutate: func(v *Principal) { v.Employee = "employee-b" }},
		{name: "换代理服务主体", mutate: func(v *Principal) { v.Agent = "other-bff" }},
		{name: "换环境", mutate: func(v *Principal) { v.Environment = "stage" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			other := p
			if tc.mutate != nil {
				tc.mutate(&other)
			}
			if (other.KeyDomain() == p.KeyDomain()) != tc.equal {
				t.Fatal("幂等键域未按原员工委托稳定主体隔离")
			}
			if !strings.Contains(DelegationSubject(other), other.Agent) {
				t.Fatal("委托主体缺少代理服务稳定主体")
			}
		})
	}
	s, f := newFixture()
	_, d := setupPersonal(t, s, f)
	_, err := s.ReadDraft(p, d.WorkflowID)
	noErr(t, err)
	want := judgeKey(ActReadDraft, d.WorkflowID)
	found := false
	for _, call := range f.judged {
		if call == want {
			found = true
		}
	}
	if !found {
		t.Fatal("动作与目标未由服务端路由确定后在线判权")
	}
}

// TestDepartureReceiptHiddenWhenAuthorityDown 对应 6.6：权威不可用不回放旧回执。
func TestDepartureReceiptHiddenWhenAuthorityDown(t *testing.T) {
	s, f := newFixture()
	sp, tag := setupShared(t, s, "team", "key-shared")
	_, err := s.AddMember(principal(), "key-add", sp.ID, tag,
		memberInput(sp.Enterprise, "employee-b", RoleAdmin))
	noErr(t, err)
	leaver := principal()
	leaver.Employee = "employee-b"
	_, err = s.Depart(leaver, "key-depart", sp.ID, f.spaces[sp.ID].ETag())
	noErr(t, err)
	cases := []struct {
		name     string
		failure  error
		decision Decision
		want     error
	}{
		{name: "权威不可用", failure: domain.ErrAuthUnavailable, want: domain.ErrAuthUnavailable},
		{name: "回执不可见", decision: Decision{}, want: domain.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.failure != nil {
				f.failures[judgeKey(ActReceipt, sp.ID)] = tc.failure
			} else {
				delete(f.failures, judgeKey(ActReceipt, sp.ID))
				f.decisions[judgeKey(ActReceipt, sp.ID)] = tc.decision
			}
			reply, err := s.Depart(leaver, "key-depart", sp.ID, f.spaces[sp.ID].ETag())
			wantErr(t, err, tc.want)
			if reply.SpaceID != "" {
				t.Fatal("旧回执被返回")
			}
		})
	}
}
