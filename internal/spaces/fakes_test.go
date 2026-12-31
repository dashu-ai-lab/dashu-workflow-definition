package spaces

import (
	"errors"
	"strings"
	"testing"
)

// fakeStore 以纯内存结构实现全部注入式窄端口，不引入网络、数据库或运行时打桩。
type fakeStore struct {
	spaces        map[string]Space
	personal      map[string]string
	members       map[string]Member
	drafts        map[string]Draft
	snapshots     map[string][]Snapshot
	receipts      map[string]Receipt
	audits        []Audit
	gates         map[string]Gate
	intents       map[string]IntentFact
	decisions     map[string]Decision
	failures      map[string]error
	spaceFacts    map[string]SpaceFacts
	workflowFacts map[string]WorkflowFacts
	spaceFactErr  error
	workflowErr   error
	verdict       DependencyVerdict
	verdictErr    error
	forwardErr    error
	forwardData   string
	forwarded     []ForwardRequest
	judged        []string
	targetChecks  []string
	clock         int64
}

func newFake() *fakeStore {
	return &fakeStore{
		spaces: map[string]Space{}, personal: map[string]string{}, members: map[string]Member{},
		drafts: map[string]Draft{}, snapshots: map[string][]Snapshot{}, receipts: map[string]Receipt{},
		gates: map[string]Gate{}, intents: map[string]IntentFact{}, decisions: map[string]Decision{},
		failures: map[string]error{}, spaceFacts: map[string]SpaceFacts{},
		workflowFacts: map[string]WorkflowFacts{}, verdict: DependencyVerdict{Authorizable: true},
	}
}

func newFixture() (*Service, *fakeStore) {
	f := newFake()
	return New(Ports{
		Spaces: f, Members: f, Drafts: f, Receipts: f, Audits: f, Gates: f,
		Authority: f, Publications: f, Dependencies: f, Clock: f, Forward: f,
	}), f
}

func principal() Principal {
	return Principal{
		Tenant: "tenant", Environment: "prod", Employee: "employee-a",
		Enterprise: "enterprise", Delegation: "delegation", Agent: "bff",
	}
}

func judgeKey(action, target string) string { return action + "|" + target }

func (f *fakeStore) Judge(_ Principal, action, target string) (Decision, error) {
	f.judged = append(f.judged, judgeKey(action, target))
	for _, key := range []string{judgeKey(action, target), action, ""} {
		if err, ok := f.failures[key]; ok {
			return Decision{}, err
		}
	}
	for _, key := range []string{judgeKey(action, target), action, ""} {
		if d, ok := f.decisions[key]; ok {
			return d, nil
		}
	}
	return Decision{Visible: true, Allow: true}, nil
}

func (f *fakeStore) PersonalOf(enterprise, employee string) (Space, bool) {
	id, ok := f.personal[enterprise+"|"+employee]
	if !ok {
		return Space{}, false
	}
	sp, ok := f.spaces[id]
	return sp, ok
}

func (f *fakeStore) AtomicPersonal(s Space) (Space, bool) {
	if old, ok := f.PersonalOf(s.Enterprise, s.Owner); ok {
		return old, false
	}
	f.spaces[s.ID] = s
	f.personal[s.Enterprise+"|"+s.Owner] = s.ID
	return s, true
}

func (f *fakeStore) AtomicShared(s Space, admin Member) {
	f.spaces[s.ID] = s
	f.members[admin.SpaceID+"|"+admin.Ref] = admin
}

func (f *fakeStore) Space(id string) (Space, bool) {
	sp, ok := f.spaces[id]
	return sp, ok
}

func (f *fakeStore) Spaces() []Space {
	out := []Space{}
	for _, sp := range f.spaces {
		out = append(out, sp)
	}
	return out
}

func (f *fakeStore) PutSpace(s Space) { f.spaces[s.ID] = s }

func (f *fakeStore) Member(space, ref string) (Member, bool) {
	m, ok := f.members[space+"|"+ref]
	return m, ok
}

func (f *fakeStore) Members(space string) []Member {
	out := []Member{}
	for _, m := range f.members {
		if m.SpaceID == space {
			out = append(out, m)
		}
	}
	return out
}

func (f *fakeStore) PutMember(m Member) { f.members[m.SpaceID+"|"+m.Ref] = m }

func (f *fakeStore) DeleteMember(space, ref string) { delete(f.members, space+"|"+ref) }

func (f *fakeStore) Draft(workflow string) (Draft, bool) {
	d, ok := f.drafts[workflow]
	return d, ok
}

func (f *fakeStore) Drafts(space string) []Draft {
	out := []Draft{}
	for _, d := range f.drafts {
		if d.SpaceID == space {
			out = append(out, d)
		}
	}
	return out
}

func (f *fakeStore) PutDraft(d Draft) { f.drafts[d.WorkflowID] = d }

func (f *fakeStore) Snapshots(workflow string) []Snapshot {
	return append([]Snapshot(nil), f.snapshots[workflow]...)
}

func (f *fakeStore) AppendSnapshot(s Snapshot) {
	f.snapshots[s.WorkflowID] = append(f.snapshots[s.WorkflowID], s)
}

func (f *fakeStore) Receipt(key string) (Receipt, bool) {
	r, ok := f.receipts[key]
	return r, ok
}

func (f *fakeStore) PutReceipt(r Receipt) { f.receipts[r.Key] = r }

func (f *fakeStore) Append(a Audit) { f.audits = append(f.audits, a) }

func (f *fakeStore) Entries() []Audit { return append([]Audit(nil), f.audits...) }

func copyGate(g Gate) Gate {
	out := g
	out.Targets = append([]string(nil), g.Targets...)
	out.Permits = map[string]bool{}
	for k, v := range g.Permits {
		out.Permits[k] = v
	}
	out.Blocks = map[string]bool{}
	for k, v := range g.Blocks {
		out.Blocks[k] = v
	}
	return out
}

func (f *fakeStore) Gate(key string) (Gate, bool) {
	g, ok := f.gates[key]
	return copyGate(g), ok
}

func (f *fakeStore) Gates() []Gate {
	out := []Gate{}
	for _, g := range f.gates {
		out = append(out, copyGate(g))
	}
	return out
}

func (f *fakeStore) PutGate(g Gate) { f.gates[g.Key] = copyGate(g) }

func (f *fakeStore) Release(key string) {
	g, ok := f.gates[key]
	if !ok {
		return
	}
	g.Released = true
	g.Blocks = map[string]bool{}
	f.gates[key] = copyGate(g)
}

func (f *fakeStore) Intent(key string) (IntentFact, bool) {
	v, ok := f.intents[key]
	return v, ok
}

func (f *fakeStore) PutIntent(v IntentFact) { f.intents[v.Key] = v }

func (f *fakeStore) InFlight() []IntentFact {
	out := []IntentFact{}
	for _, v := range f.intents {
		if v.Phase == PhaseOpen {
			out = append(out, v)
		}
	}
	return out
}

func (f *fakeStore) SpaceFacts(space string) (SpaceFacts, error) {
	return f.spaceFacts[space], f.spaceFactErr
}

func (f *fakeStore) WorkflowFacts(workflow string) (WorkflowFacts, error) {
	return f.workflowFacts[workflow], f.workflowErr
}

func (f *fakeStore) CheckTarget(space string, _ Draft) (DependencyVerdict, error) {
	f.targetChecks = append(f.targetChecks, space)
	return f.verdict, f.verdictErr
}

func (f *fakeStore) Now() int64 {
	f.clock++
	return f.clock
}

func (f *fakeStore) Forward(req ForwardRequest) (ForwardReply, error) {
	f.forwarded = append(f.forwarded, req)
	if f.forwardErr != nil {
		return ForwardReply{}, f.forwardErr
	}
	return ForwardReply{Data: f.forwardData}, nil
}

func memberInput(enterprise, ref, role string) MemberInput {
	return MemberInput{Ref: ref, Enterprise: enterprise, Role: role, Valid: true}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("期望 %v，实际 %v", want, err)
	}
}

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("意外错误：%v", err)
	}
}

// setupPersonal 建立个人空间与唯一草稿，返回空间、草稿与草稿强标签。
func setupPersonal(t *testing.T, s *Service, f *fakeStore) (Space, Draft) {
	t.Helper()
	reply, err := s.EnsurePersonal(principal(), "key-personal")
	noErr(t, err)
	draft, err := s.CreateDraft(principal(), "key-draft", reply.Space.ID,
		CreateDraftInput{WorkflowID: "wf-a", DSL: "dsl-a", Layout: "layout-a"})
	noErr(t, err)
	return reply.Space, draft.Draft
}

// setupShared 建立共享空间并把创建者登记为唯一管理员。
func setupShared(t *testing.T, s *Service, name, key string) (Space, string) {
	t.Helper()
	reply, err := s.CreateShared(principal(), key, CreateSpaceInput{Name: name})
	noErr(t, err)
	return reply.Space, reply.ETag
}

func TestFakeGateIsolation(t *testing.T) {
	cases := []struct {
		name string
		key  string
	}{
		{name: "阻断键", key: "block:a"},
		{name: "结算键", key: "settle:a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFake()
			g := Gate{Key: tc.key, Targets: []string{"wf-a"}, Permits: map[string]bool{}}
			f.PutGate(g)
			got, ok := f.Gate(tc.key)
			if !ok || got.Key != tc.key {
				t.Fatalf("门禁存取不一致：%v %v", got, ok)
			}
			got.Permits["wf-a"] = true
			again, _ := f.Gate(tc.key)
			if again.Permits["wf-a"] {
				t.Fatal("Fake 未隔离 map，测试会互相污染")
			}
			f.Release(tc.key)
			released, _ := f.Gate(tc.key)
			if !released.Released || GateBlocks(released, BlockDebug) {
				t.Fatal("释放未只清空本键阻断")
			}
		})
	}
}

func TestDesignStateTypes(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want bool
	}{
		{name: "空间", v: Space{}, want: true},
		{name: "草稿", v: Draft{}, want: true},
		{name: "封存", v: Snapshot{}, want: true},
		{name: "门禁", v: Gate{}, want: true},
		{name: "任务终态反例", v: struct{ TaskState string }{}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DesignState(tc.v); got != tc.want {
				t.Fatalf("设计态断言 %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestBFFEnvelopeHasNoBusinessTables(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want int
	}{
		{name: "转发信封", v: ForwardRequest{}, want: 0},
		{name: "含草稿表反例", v: struct{ DraftID string }{}, want: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := BusinessTableFields(tc.v); got != tc.want {
				t.Fatalf("业务表字段数 %d，期望 %d", got, tc.want)
			}
			if strings.Contains(tc.name, "反例") != (tc.want > 0) {
				t.Fatal("反例标注与期望不一致")
			}
		})
	}
}
