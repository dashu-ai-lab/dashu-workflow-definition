package handoff

import (
	"context"
	"sync"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 固定夹具坐标；全部为测试内常量，不参与生产规则。
const (
	testWorkflow = "workflow-001"
	testVersion  = "version-001"
	testApproval = "approval-001"
	testTarget   = "release_target_ref_demo_001"
	testOpID     = "operation-001"
	testOpenKey  = "open-stage-key"
	testCloseKey = "close-stage-key"
	testDigest   = "sha256:aaaa"
	testManifest = "sha256:bbbb"
)

var testScope = domain.Scope{Tenant: "tenant-a", Environment: "env-a"}

// 编译期断言注入式 Fake 与各只读／本地端口契约一致。
var (
	_ ApprovalInputs     = (*fakeAuthorities)(nil)
	_ VersionDetails     = (*fakeAuthorities)(nil)
	_ ApprovalBinding    = (*fakeAuthorities)(nil)
	_ WritePolicy        = (*fakeAuthorities)(nil)
	_ LifecycleGate      = (*fakeGate)(nil)
	_ IntentLedger       = (*fakeLedger)(nil)
	_ AdmissionAuthority = fakeOutcomeAuthority{}
	_ OperationAuthority = (*fakeOperationAuthority)(nil)
	_ GateStore          = (*fakeGateStore)(nil)
)

func testMaterial() Material {
	return Material{Workflow: testWorkflow, Version: testVersion, Definition: testDigest,
		Manifest: testManifest, Generation: 7, Purpose: PurposeCandidate}
}

func testPlan() Plan {
	return Plan{Approval: testApproval, Material: testMaterial(), Target: testTarget,
		Permission: 3, Eligible: true, Entry: EntryPublication}
}

func testClaim() application.Claim {
	version := testVersion
	return application.Claim{
		Scope:  testScope,
		Caller: "employee-subject-ref",
		Receipt: domain.Receipt{ID: testOpID, Workflow: testWorkflow, Version: &version,
			Kind: KindPublish, State: StatePending},
		Intent: application.Intent{Reason: "发布", Target: testTarget, Definition: testDigest,
			Manifest: testManifest, Key: testOpID},
		Epoch: 1,
	}
}

type fakeAuthorities struct {
	target      string
	targetErr   error
	detail      Material
	detailErr   error
	bound       Plan
	boundErr    error
	perm        Permission
	permErr     error
	inputCalls  int
	detailCalls int
	boundCalls  int
	policyCalls int
}

func (f *fakeAuthorities) OriginalTarget(context.Context, domain.Scope, string) (string, error) {
	f.inputCalls++
	return f.target, f.targetErr
}

func (f *fakeAuthorities) Read(context.Context, domain.Scope, string, string) (Material, error) {
	f.detailCalls++
	return f.detail, f.detailErr
}

func (f *fakeAuthorities) Bound(context.Context, domain.Scope, string) (Plan, error) {
	f.boundCalls++
	return f.bound, f.boundErr
}

func (f *fakeAuthorities) Current(context.Context, domain.Scope, string) (Permission, error) {
	f.policyCalls++
	return f.perm, f.permErr
}

func goodAuthorities() *fakeAuthorities {
	bound := testPlan()
	return &fakeAuthorities{target: testTarget, detail: testMaterial(), bound: bound,
		perm: Permission{Allowed: true, Generation: 3}}
}

type fakeGate struct {
	life  Lifecycle
	calls int
}

func (g *fakeGate) Check(context.Context, domain.Scope, string) (Lifecycle, error) {
	g.calls++
	return g.life, nil
}

type fakeLedger struct {
	registrations []Registration
	claim         application.Claim
	err           error
}

func (l *fakeLedger) Register(_ context.Context, r Registration) (application.Claim, error) {
	l.registrations = append(l.registrations, r)
	if l.err != nil {
		return application.Claim{}, l.err
	}
	if l.claim.Intent.Key != "" {
		return l.claim, nil
	}
	return application.Claim{Intent: r.Intent, Receipt: r.Receipt, Scope: testScope}, nil
}

type fakeAuthority struct {
	submit      application.Handoff
	lookup      application.Handoff
	submitErr   error
	lookupErr   error
	submitCalls int
	lookupCalls int
	keys        []string
}

func (a *fakeAuthority) Submit(_ context.Context, c application.Claim) (application.Handoff, error) {
	a.submitCalls++
	a.keys = append(a.keys, c.Intent.Key)
	return a.submit, a.submitErr
}

func (a *fakeAuthority) Lookup(_ context.Context, c application.Claim) (application.Handoff, error) {
	a.lookupCalls++
	a.keys = append(a.keys, c.Intent.Key)
	return a.lookup, a.lookupErr
}

var _ PublicationAuthority = (*fakeAuthority)(nil)

type fakeOutcomeAuthority struct{ outcome Outcome }

func (a fakeOutcomeAuthority) Outcome(context.Context, domain.Scope, string) (Outcome, error) {
	return a.outcome, a.outcome.Err
}

type fakeOperationAuthority struct {
	effect Effect
	calls  int
}

func (a *fakeOperationAuthority) Effect(context.Context, domain.Scope, string) (Effect, error) {
	a.calls++
	return a.effect, a.effect.Err
}

// fakeGateStore 以互斥锁串行执行回调，可安全用于 -race 并发结算用例。
type fakeGateStore struct {
	mu      sync.Mutex
	record  GateRecord
	calls   int
	loadErr error
}

func (s *fakeGateStore) Update(_ context.Context, id string,
	apply func(GateRecord) (GateRecord, error)) (GateRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.loadErr != nil {
		return GateRecord{}, s.loadErr
	}
	if s.record.ID != id {
		return s.record, domain.ErrNotFound
	}
	next, err := apply(s.record)
	if err == nil {
		s.record = next
	}
	return s.record, err
}

func admissionCoordinates() Admission {
	return Admission{ID: "admission-001", Workflow: testWorkflow, Action: ActionActivate,
		Binding: "binding-001", Operation: "pub-op-001", Version: testVersion,
		Definition: testDigest, Manifest: testManifest}
}

func admissionRecord() GateRecord {
	return GateRecord{ID: "admission-001", State: GateOpen, OpenKey: testOpenKey,
		CloseKey: testCloseKey, Coordinates: admissionCoordinates()}
}

func openRequest() Admission {
	req := admissionCoordinates()
	req.State, req.Phase, req.Key = GateOpen, PhaseSubmit, testOpenKey
	return req
}

func closeRequest() Admission {
	req := admissionCoordinates()
	req.State, req.Key, req.Evidence = GateClosed, testCloseKey, "evidence-ref-001"
	return req
}

// TestFakeAuthorityTracksOriginalKey 验证 Fake 只按原键记录交接与查证调用。
func TestFakeAuthorityTracksOriginalKey(t *testing.T) {
	cases := []struct {
		name       string
		first      bool
		wantSubmit int
		wantLookup int
	}{
		{"首次交接走 Submit", true, 1, 0},
		{"后续查证走 Lookup", false, 0, 1},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			a := &fakeAuthority{}
			_ = Observe(context.Background(), testClaim(), a, tt.first)
			if a.submitCalls != tt.wantSubmit || a.lookupCalls != tt.wantLookup ||
				len(a.keys) != 1 || a.keys[0] != testOpID {
				t.Fatalf("Fake 调用轨迹不符 submit=%d lookup=%d keys=%v",
					a.submitCalls, a.lookupCalls, a.keys)
			}
		})
	}
}
