package handoff

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

func initialRecord() GateRecord {
	r := admissionRecord()
	r.State = ""
	return r
}

func verifiedOutcome() Outcome {
	return Outcome{Verified: true, Permanent: true, CoordinatesMatch: true}
}

// admissionCase 表示 7.5 的一类门禁请求与期望结论。
type admissionCase struct {
	name    string
	initial GateRecord
	mutate  func(*Admission)
	life    Lifecycle
	outcome Outcome
	wantErr error
	want    string
}

// admissionCases 汇总 OPEN、CLOSED、证据不符、未知与迟到分支。
func admissionCases() []admissionCase {
	return []admissionCase{
		{name: "OPEN 登记在途", initial: initialRecord(), want: GateOpen},
		{name: "OPEN 阶段原键不符", initial: initialRecord(),
			mutate:  func(r *Admission) { r.Key = "other-open-key" },
			wantErr: domain.ErrReplay},
		{name: "OPEN 坐标不符", initial: initialRecord(),
			mutate:  func(r *Admission) { r.Version = "version-000" },
			wantErr: domain.ErrReplay},
		{name: "OPEN 缺业务坐标", initial: initialRecord(),
			mutate:  func(r *Admission) { r.Definition = "" },
			wantErr: domain.ErrReplay},
		{name: "OPEN 未知阶段", initial: initialRecord(),
			mutate:  func(r *Admission) { r.Phase = "UNKNOWN" },
			wantErr: domain.ErrReplay},
		{name: "OPEN 生命周期门禁阻断", initial: initialRecord(),
			life: Lifecycle{Blocked: true}, wantErr: domain.ErrState},
		{name: "OPEN 门禁权威不可用", initial: initialRecord(),
			life: Lifecycle{Err: domain.ErrUnavailable}, wantErr: domain.ErrUnavailable},
		{name: "纯停用不得重新激活", initial: initialRecord(),
			mutate:  func(r *Admission) { r.Phase = PhasePureStop },
			wantErr: domain.ErrState},
		{name: "CLOSED 凭永久拒绝证据", initial: admissionRecord(),
			mutate: func(r *Admission) {
				*r = closeRequest()
			}, outcome: verifiedOutcome(), want: GateClosed},
		{name: "CLOSED 关闭键不符", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest(); r.Key = testOpenKey },
			outcome: verifiedOutcome(), wantErr: domain.ErrReplay, want: GateOpen},
		{name: "CLOSED 缺证据", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest(); r.Evidence = "" },
			outcome: verifiedOutcome(), wantErr: domain.ErrReplay, want: GateOpen},
		{name: "CLOSED 坐标不符", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest(); r.Binding = "other-binding" },
			outcome: verifiedOutcome(), wantErr: domain.ErrReplay, want: GateOpen},
		{name: "CLOSED 证据未核实", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest() },
			outcome: Outcome{CoordinatesMatch: true, Permanent: true},
			wantErr: domain.ErrState, want: GateOpen},
		{name: "CLOSED 坐标不吻合", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest() },
			outcome: Outcome{Verified: true, Permanent: true},
			wantErr: domain.ErrState, want: GateOpen},
		{name: "CLOSED 非权威终态", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest() },
			outcome: Outcome{Verified: true, CoordinatesMatch: true},
			wantErr: domain.ErrState, want: GateOpen},
		{name: "CLOSED 权威读回未知", initial: admissionRecord(),
			mutate:  func(r *Admission) { *r = closeRequest() },
			outcome: Outcome{Err: domain.ErrUnavailable},
			wantErr: domain.ErrUnavailable, want: GateOpen},
		{name: "已 CLOSED 阻止迟到 OPEN", initial: GateRecord{ID: "admission-001",
			State: GateClosed, OpenKey: testOpenKey, CloseKey: testCloseKey,
			Coordinates: admissionCoordinates()},
			wantErr: domain.ErrState, want: GateClosed},
	}
}

// TestUpdateAdmissionGate 验证 7.5 的 OPEN／CLOSED 门禁、证据回读与失败关闭。
func TestUpdateAdmissionGate(t *testing.T) {
	for _, tt := range admissionCases() {
		t.Run(tt.name, func(t *testing.T) {
			checkAdmissionCase(t, tt)
		})
	}
}

// checkAdmissionCase 断言错误语义与门禁状态，失败时原门禁必须保留。
func checkAdmissionCase(t *testing.T, tt admissionCase) {
	t.Helper()
	req := openRequest()
	if tt.mutate != nil {
		tt.mutate(&req)
	}
	store := &fakeGateStore{record: tt.initial}
	got, err := UpdateAdmission(context.Background(), store, req, tt.outcome, tt.life)
	if !errors.Is(err, tt.wantErr) {
		t.Fatalf("错误不符 err=%v want=%v", err, tt.wantErr)
	}
	want := tt.want
	if want == "" {
		want = tt.initial.State
	}
	if got.State != want || store.record.State != want {
		t.Fatalf("门禁状态不符 got=%s store=%s want=%s", got.State, store.record.State, want)
	}
	if tt.wantErr != nil && store.record.State != tt.initial.State {
		t.Fatal("坐标或证据不符或未知时须保留原门禁")
	}
}

// TestClosedFirstBlocksLateOpen 验证先到 CLOSED 后迟到 OPEN 与关闭后不得重开。
func TestClosedFirstBlocksLateOpen(t *testing.T) {
	cases := []struct {
		name   string
		second Admission
	}{
		{"迟到 OPEN", openRequest()},
		{"CLOSED 同阶段重放", closeRequest()},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeGateStore{record: admissionRecord()}
			got, err := UpdateAdmission(context.Background(), store, closeRequest(),
				verifiedOutcome(), Lifecycle{})
			if err != nil || got.State != GateClosed {
				t.Fatalf("先到 CLOSED 未建立墓碑 err=%v", err)
			}
			after, err := UpdateAdmission(context.Background(), store, tt.second,
				verifiedOutcome(), Lifecycle{})
			if after.State != GateClosed || store.record.State != GateClosed {
				t.Fatal("关闭后不得重开，也不得作为受理依据")
			}
			if tt.second.State == GateOpen && !errors.Is(err, domain.ErrState) {
				t.Fatal("迟到 OPEN 必须返回状态冲突")
			}
			if tt.second.State == GateClosed && err != nil {
				t.Fatal("同阶段重放应返回当前状态")
			}
		})
	}
}

// TestUpdateAdmissionConcurrentSettlement 以并发结算覆盖 CLOSED 与迟到 OPEN 竞争。
func TestUpdateAdmissionConcurrentSettlement(t *testing.T) {
	for round := 0; round < 10; round++ {
		store := &fakeGateStore{record: admissionRecord()}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, errs[0] = UpdateAdmission(context.Background(), store, closeRequest(),
				verifiedOutcome(), Lifecycle{})
		}()
		go func() {
			defer wg.Done()
			_, errs[1] = UpdateAdmission(context.Background(), store, openRequest(),
				verifiedOutcome(), Lifecycle{})
		}()
		wg.Wait()
		if store.record.State != GateClosed {
			t.Fatalf("第 %d 轮竞争出现重开或部分结算 state=%s errs=%v",
				round, store.record.State, errs)
		}
	}
}

// TestAdmissionPhasesAndTargets 验证阶段例外与多目标升序全部许可。
func TestAdmissionPhasesAndTargets(t *testing.T) {
	phases := []struct {
		name string
		in   string
		want bool
	}{
		{"异步提交", PhaseSubmit, true},
		{"重试", PhaseRetry, true},
		{"接管", PhaseTakeover, true},
		{"回滚", PhaseRollback, true},
		{"纯停用例外", PhasePureStop, false},
		{"未知阶段", "UNKNOWN", false},
	}
	for _, tt := range phases {
		t.Run(tt.name, func(t *testing.T) {
			if got := PhaseRequiresOpen(tt.in); got != tt.want {
				t.Fatalf("阶段许可不符 got=%v", got)
			}
		})
	}
	targets := []struct {
		name  string
		in    []string
		gates map[string]GateRecord
		want  bool
	}{
		{"升序且全部许可", []string{"wf-a", "wf-b"},
			map[string]GateRecord{"wf-a": admissionRecord(), "wf-b": admissionRecord()}, true},
		{"未获齐不部分提交", []string{"wf-a", "wf-b"},
			map[string]GateRecord{"wf-a": admissionRecord()}, false},
		{"顺序不符", []string{"wf-b", "wf-a"},
			map[string]GateRecord{"wf-a": admissionRecord(), "wf-b": admissionRecord()}, false},
		{"门禁已关闭", []string{"wf-a"},
			map[string]GateRecord{"wf-a": {ID: "admission-001", State: GateClosed}}, false},
		{"无目标", nil, map[string]GateRecord{}, false},
	}
	for _, tt := range targets {
		t.Run(tt.name, func(t *testing.T) {
			if got := AllTargetsLicensed(tt.in, tt.gates, "admission-001"); got != tt.want {
				t.Fatalf("多目标许可不符 got=%v", got)
			}
			ordered := OrderedTargets(tt.in)
			if len(ordered) != len(tt.in) {
				t.Fatal("排序不得改变目标数量")
			}
			if tt.name == "顺序不符" && !reflect.DeepEqual(ordered, []string{"wf-a", "wf-b"}) {
				t.Fatal("多目标须按工作流 ID 升序登记")
			}
		})
	}
}
