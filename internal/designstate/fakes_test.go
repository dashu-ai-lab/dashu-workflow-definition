package designstate

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 测试夹具全部是注入式 Fake，不使用运行时打桩或网络客户端。
var testNow = time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)

func testPrincipal() Principal {
	return Principal{Scope: Scope{Tenant: "tenant-a", Environment: "env-a"},
		Ref: "employee-a", Audience: audienceBFF}
}

func testClock() func() time.Time { return func() time.Time { return testNow } }

func testID() func() string { return func() string { return "op-001" } }

func testAuthority() *fakeAuthority {
	return &fakeAuthority{deny: map[string]bool{}, now: testClock()}
}

type fakeStore struct {
	draft       Snapshot
	versions    map[string]VersionRecord
	replays     map[WriteKey]ReplayRecord
	receipts    map[string]ReceiptRecord
	listCalls   int
	saveCalls   int
	sealCalls   int
	versionRead int
	draftErr    error
	versionErr  error
	replayErr   error
	saveErr     error
	sealErr     error
	raceSeal    bool
}

func newFakeStore(draft Snapshot) *fakeStore {
	return &fakeStore{draft: draft, versions: map[string]VersionRecord{},
		replays: map[WriteKey]ReplayRecord{}, receipts: map[string]ReceiptRecord{}}
}

func (f *fakeStore) Draft(_ context.Context, _ Scope, _ string) (Snapshot, error) {
	return f.draft, f.draftErr
}

func (f *fakeStore) Version(_ context.Context, _ Scope, _ string, id string) (VersionRecord, error) {
	f.versionRead++
	if f.versionErr != nil {
		return VersionRecord{}, f.versionErr
	}
	v, ok := f.versions[id]
	if !ok {
		return VersionRecord{}, domain.ErrVersion
	}
	return v, nil
}

func (f *fakeStore) Versions(_ context.Context, _ Scope, _ string) ([]VersionRecord, error) {
	f.listCalls++
	return nil, nil
}

func (f *fakeStore) Replay(_ context.Context, k WriteKey) (ReplayRecord, bool, error) {
	if f.replayErr != nil {
		return ReplayRecord{}, false, f.replayErr
	}
	res, hit := f.replays[k]
	return res, hit, nil
}

func (f *fakeStore) CommitSave(_ context.Context, k WriteKey, expected, next Snapshot,
	rec SaveRecord) error {
	if f.saveErr != nil {
		return f.saveErr
	}
	if !sameSnapshot(expected, f.draft) {
		return domain.ErrCondition
	}
	f.saveCalls++
	f.draft = next
	f.replays[k] = rec.Replay
	f.receipts[rec.Receipt.ID] = rec.Receipt
	return nil
}

func (f *fakeStore) CommitSeal(_ context.Context, k WriteKey, expected Snapshot, rec SealRecord) error {
	if f.sealErr != nil {
		return f.sealErr
	}
	if !sameSnapshot(expected, f.draft) || f.raceSeal {
		return domain.ErrCondition
	}
	f.sealCalls++
	f.versions[rec.Version.ID] = rec.Version
	f.replays[k] = rec.Replay
	f.receipts[rec.Receipt.ID] = rec.Receipt
	return nil
}

func sameSnapshot(a, b Snapshot) bool {
	return a.Revision == b.Revision && a.ETag == b.ETag && a.Digest == b.Digest &&
		a.DSL.String() == b.DSL.String() && a.Layout.String() == b.Layout.String()
}

type fakeAuthority struct {
	calls   int
	actions []string
	deny    map[string]bool
	failure error
	now     func() time.Time
}

func (f *fakeAuthority) Authorize(_ context.Context, _ Principal, action string, fact Fact) error {
	f.calls++
	f.actions = append(f.actions, action)
	if f.failure != nil {
		return f.failure
	}
	if f.deny[action] {
		return domain.ErrDenied
	}
	if !fact.Expires.IsZero() && f.now != nil && !fact.Expires.After(f.now()) {
		return domain.ErrAuthUnavailable
	}
	return nil
}

type fakeRegistry struct {
	registry domain.Registry
	err      error
	calls    int
}

func (f *fakeRegistry) Snapshot(_ context.Context, _ Principal, _ string) (domain.Registry, error) {
	f.calls++
	return f.registry, f.err
}

type fakeCapabilities struct {
	facts    []CapabilityFact
	err      error
	calls    int
	requests []CapabilityRequest
}

func (f *fakeCapabilities) Batch(_ context.Context, _ Principal,
	reqs []CapabilityRequest) ([]CapabilityFact, error) {
	f.calls++
	f.requests = reqs
	if f.err != nil {
		return nil, f.err
	}
	return f.facts, nil
}

type fakeResources struct {
	facts []ResourceFact
	err   error
	calls int
}

func (f *fakeResources) Confirm(_ context.Context, _ Principal,
	_ []DependencyKey) ([]ResourceFact, error) {
	f.calls++
	return f.facts, f.err
}

type fakeKnowledge struct {
	fact  KnowledgeFact
	err   error
	calls int
}

func (f *fakeKnowledge) Combination(_ context.Context, _ Principal, _ []DependencyKey,
	_ string) (KnowledgeFact, error) {
	f.calls++
	return f.fact, f.err
}

type fakeDebug struct {
	admissions   map[string]Admission
	terminal     TerminalEvidence
	terminalErr  error
	registerCall int
	closeCall    int
}

func newFakeDebug() *fakeDebug { return &fakeDebug{admissions: map[string]Admission{}} }

func (f *fakeDebug) Admission(_ context.Context, _ Principal, id string) (Admission, bool, error) {
	a, ok := f.admissions[id]
	return a, ok, nil
}

func (f *fakeDebug) Register(_ context.Context, _ Principal, a Admission) error {
	f.registerCall++
	f.admissions[a.ID] = a
	return nil
}

func (f *fakeDebug) Close(_ context.Context, _ Principal, a Admission) error {
	f.closeCall++
	f.admissions[a.ID] = a
	return nil
}

func (f *fakeDebug) Terminal(_ context.Context, _ Principal, _ string) (TerminalEvidence, error) {
	return f.terminal, f.terminalErr
}

type fakeReconciliation struct {
	epoch       string
	evidence    PolicyEvidence
	err         error
	verifyCalls int
	epochCalls  int
}

func (f *fakeReconciliation) CurrentEpoch(_ context.Context, _ Principal,
	_, _ string) (string, error) {
	f.epochCalls++
	return f.epoch, f.err
}

func (f *fakeReconciliation) Verify(_ context.Context, _ Principal,
	c Coordination) (PolicyEvidence, error) {
	f.verifyCalls++
	if f.err != nil {
		return PolicyEvidence{}, f.err
	}
	e := f.evidence
	e.Coordination = c
	return e, nil
}

// modernDSL 是 1.1 规范 DSL 的最小合法夹具；布局单独保存且不进入摘要。
const modernDSL = `{"workflow_id":"wf-1","schema_version":"1.1","mode":"WORKFLOW",` +
	`"triggers":[{"node_id":"start"}],"inputs":{"q":{"type":"string"}},"outputs":{},"policy":{},` +
	`"nodes":[{"id":"start","type":"start","node_version":"1","contract_digest":"sha256:aaa"},` +
	`{"id":"llm","type":"llm","node_version":"2","contract_digest":"sha256:bbb",` +
	`"independent_debug":true}],"edges":[{"source":"start","target":"llm"}]}`

const legacyDSL = `{"workflow_id":"wf-1","schema_version":"1.0","inputs":{},"outputs":{},` +
	`"policy":{},"nodes":[{"id":"start","type":"start","node_version":"1"},` +
	`{"id":"end","type":"end","node_version":"1"}],"edges":[{"source":"start","target":"end"}]}`

func modernFacts() []CapabilityFact {
	return []CapabilityFact{
		{Request: CapabilityRequest{Type: "llm", Version: "2", Digest: "sha256:bbb"},
			Handler: "llm-handler", Environment: "env-a", Contract: "sha256:bbb",
			Major: "engine-v2", Available: true,
			InputPorts: []string{""}, OutputPorts: []string{""}},
		{Request: CapabilityRequest{Type: "start", Version: "1", Digest: "sha256:aaa"},
			Handler: "start-handler", Environment: "env-a", Contract: "sha256:aaa",
			Major: "engine-v2", Available: true,
			InputPorts: []string{""}, OutputPorts: []string{""}},
	}
}

func legacyRegistry() domain.Registry {
	closed := `{"type":"object","additionalProperties":false}`
	outputs := `{"type":"object","additionalProperties":false,"properties":{"outputs":{"type":"object"}}}`
	return domain.Registry{Revision: "workflow-local-v1", Items: []domain.Capability{
		{Type: "start", Version: "1", Config: json.RawMessage(closed), Inputs: []string{},
			Outputs: []string{""}, ResourceKinds: []string{}, Availability: "AVAILABLE"},
		{Type: "end", Version: "1", Config: json.RawMessage(outputs), Inputs: []string{""},
			Outputs: []string{}, ResourceKinds: []string{}, Availability: "AVAILABLE"},
	}}
}

// modernSnapshot 固定 1.1 编辑快照；强标签由修订与摘要共同生成。
func modernSnapshot() Snapshot {
	s := Snapshot{Workflow: "wf-1", Revision: 3, Status: stateActive,
		DSL: json.RawMessage(modernDSL), Layout: json.RawMessage(`{}`), Schema: schemaModern, Next: 1}
	s.Digest, _ = digest([]any{s.DSL, s.Layout})
	s.ETag = s.tag()
	return s
}

func legacySnapshot() Snapshot {
	s := Snapshot{Workflow: "wf-1", Revision: 2, Status: stateActive,
		DSL: json.RawMessage(legacyDSL), Layout: json.RawMessage(`{}`), Schema: schemaLegacy, Next: 1}
	s.Digest, _ = digest([]any{s.DSL, s.Layout})
	s.ETag = s.tag()
	return s
}

// modernService 装配最小可用的注入端口；缺任一权威时规则失败关闭。
func modernService(store *fakeStore, auth *fakeAuthority) (Service, *fakeCapabilities) {
	caps := &fakeCapabilities{facts: modernFacts()}
	return Service{Store: store, Authority: auth, Capabilities: caps,
		Resources: &fakeResources{}, Knowledge: &fakeKnowledge{}, Debug: newFakeDebug(),
		Now: testClock(), NewID: testID()}, caps
}

// TestFakes 校验注入式夹具的固定时间、稳定主体与强标签假设不随用例漂移。
func TestFakes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		check func() bool
	}{
		{"固定时钟", func() bool { return testClock()().Equal(testNow) }},
		{"稳定操作标识", func() bool { return testID()() == "op-001" }},
		{"固定主体与作用域", func() bool {
			p := testPrincipal()
			return p.Ref == "employee-a" && p.Scope.Tenant == "tenant-a" &&
				p.Scope.Environment == "env-a"
		}},
		{"现代快照强标签", func() bool { return modernSnapshot().ETag == modernSnapshot().tag() }},
		{"权威默认放行", func() bool {
			return testAuthority().Authorize(context.Background(), testPrincipal(),
				"action", Fact{}) == nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.check() {
				t.Fatal("测试夹具不满足固定快照与稳定主体假设")
			}
		})
	}
}

// modernVersionRecord 生成可读回的 1.1 封存版本事实。
func modernVersionRecord(s Service) VersionRecord {
	snap := modernSnapshot()
	ev, err := s.evaluate(context.Background(), testPrincipal(), snap, modeDebug)
	if err != nil {
		panic(err)
	}
	return VersionRecord{Workflow: snap.Workflow, ID: "ver-1", Purpose: purposeDebug,
		Environment: "env-a", Number: 1, SourceRevision: snap.Revision,
		DefinitionDigest: ev.DefinitionDigest, ManifestDigest: ev.ManifestDigest,
		DSL: snap.DSL, Layout: snap.Layout, Schema: schemaModern,
		Locks: ev.Manifest.Locks, Attribution: ev.Manifest.Attribution,
		Manifest: ev.Manifest.Manifest, Triggers: ev.Plan.Triggers,
		InputSchema: map[string]string{"q": "VALUE"}, Created: testNow}
}
