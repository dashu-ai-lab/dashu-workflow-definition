package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestFactFrom 验证权威判定归一化：矛盾判定与普通错误都不能确认结果。
func TestFactFrom(t *testing.T) {
	cases := []struct {
		name          string
		in            application.Handoff
		err           error
		wantDecision  string
		wantRef       string
		wantPermanent bool
	}{
		{"确认持久受理", application.Handoff{State: FactConfirmed, Ref: "downstream-001"}, nil,
			FactConfirmed, "downstream-001", false},
		{"确认却缺引用", application.Handoff{State: FactConfirmed}, nil, FactUnknown, "", false},
		{"永久拒绝", application.Handoff{State: FactRejected}, nil, FactRejected, "", true},
		{"拒绝却带引用", application.Handoff{State: FactRejected, Ref: "downstream-001"}, nil,
			FactUnknown, "downstream-001", false},
		{"权威确认未登记", application.Handoff{State: FactAbsent}, nil, FactAbsent, "", false},
		{"缺席却带引用", application.Handoff{State: FactAbsent, Ref: "downstream-001"}, nil,
			FactUnknown, "downstream-001", false},
		{"下游在途", application.Handoff{State: FactPending, Ref: "downstream-001"}, nil,
			FactPending, "downstream-001", false},
		{"未知判定", application.Handoff{State: FactUnknown}, nil, FactUnknown, "", false},
		{"查证失败", application.Handoff{}, domain.ErrUnavailable, FactUnknown, "", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := FactFrom(tt.in, tt.err)
			if got.Decision != tt.wantDecision || got.Ref != tt.wantRef ||
				got.Permanent != tt.wantPermanent || !errors.Is(got.Err, tt.err) {
				t.Fatalf("归一化不符 got=%+v", got)
			}
		})
	}
}

func fullLedger() Ledger {
	return Ledger{KeyValid: true, WindowComplete: true, NoAcceptance: true,
		NoApprovalConsumption: true, NoInflightConsumption: true, WriteAuthorized: true,
		ApprovalBound: true, GenerationMatch: true}
}

// TestNextHandoffStates 验证 7.3 四态机与分别确认：
// 仅 CONFIRMED 给 downstream_ref；UNKNOWN／查证失败／ID 不符不重交。
func TestNextHandoffStates(t *testing.T) {
	all := fullLedger()
	all.MaybeWritten = true
	cases := []struct {
		name       string
		state      string
		fact       Fact
		knownID    string
		ledger     Ledger
		wantState  string
		wantRef    string
		wantSubmit bool
		wantErr    error
	}{
		{name: "确认交接给权威引用", state: StatePending,
			fact:      Fact{Decision: FactConfirmed, Ref: "downstream-001"},
			wantState: StateConfirmed, wantRef: "downstream-001"},
		{name: "已知原 ID 吻合", state: StateReconciling, knownID: "downstream-001",
			fact:      Fact{Decision: FactConfirmed, Ref: "downstream-001"},
			wantState: StateConfirmed, wantRef: "downstream-001"},
		{name: "ID 不符不重交", state: StateReconciling, knownID: "downstream-001",
			fact:      Fact{Decision: FactConfirmed, Ref: "downstream-002"},
			wantState: StateReconciling},
		{name: "下游 UNKNOWN 不重交", state: StatePending,
			fact: Fact{Decision: FactUnknown}, wantState: StateReconciling},
		{name: "查证失败不重交", state: StateReconciling,
			fact:      Fact{Decision: FactUnknown, Err: domain.ErrUnavailable},
			wantState: StateReconciling},
		{name: "下游 PENDING 只记原 ID", state: StateReconciling,
			fact:      Fact{Decision: FactPending, Ref: "downstream-001"},
			wantState: StateReconciling},
		{name: "永久拒绝证据收口", state: StateReconciling,
			fact: Fact{Decision: FactRejected, Permanent: true}, wantState: StateRejected},
		{name: "无永久证据不拒绝", state: StateReconciling,
			fact: Fact{Decision: FactRejected}, wantState: StateReconciling},
		{name: "严格条件齐备才重交", state: StateReconciling,
			fact: Fact{Decision: FactAbsent}, ledger: all,
			wantState: StateReconciling, wantSubmit: true},
		{name: "账本不完整不重交", state: StateReconciling,
			fact:   Fact{Decision: FactAbsent},
			ledger: Ledger{KeyValid: true}, wantState: StateReconciling},
		{name: "已见 ID 后 ABSENT 不重交", state: StateReconciling, knownID: "downstream-001",
			fact: Fact{Decision: FactAbsent}, ledger: all, wantState: StateReconciling},
		{name: "确认后不再重开", state: StateConfirmed,
			fact: Fact{Decision: FactAbsent}, ledger: all, wantState: StateConfirmed},
		{name: "拒绝后不再重开", state: StateRejected,
			fact: Fact{Decision: FactConfirmed, Ref: "downstream-001"}, wantState: StateRejected},
		{name: "未知状态拒绝迁移", state: "SUCCEEDED",
			fact: Fact{Decision: FactConfirmed, Ref: "downstream-001"}, wantErr: domain.ErrState},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			step, err := Next(tt.state, tt.fact, tt.knownID, tt.ledger)
			if !errors.Is(err, tt.wantErr) || step.State != tt.wantState ||
				step.Resubmit != tt.wantSubmit {
				t.Fatalf("迁移不符 step=%+v err=%v", step, err)
			}
			if step.State != StateConfirmed && step.Downstream != nil {
				t.Fatal("非 CONFIRMED 不得披露 downstream_ref")
			}
			if tt.wantRef != "" && (step.Downstream == nil || *step.Downstream != tt.wantRef) {
				t.Fatal("CONFIRMED 必须给出可公开读取的权威引用")
			}
			if tt.fact.Decision == FactPending && step.OriginalID != tt.fact.Ref {
				t.Fatal("下游 PENDING 只记原 ID")
			}
			if !tt.wantSubmit && step.Action == ActionSubmit {
				t.Fatal("不满足严格重交条件不得投递")
			}
		})
	}
}

// TestObserveByOriginalKey 验证首次 Submit、后续 Lookup 与同键查证口径。
func TestObserveByOriginalKey(t *testing.T) {
	cases := []struct {
		name        string
		first       bool
		auth        PublicationAuthority
		wantSubmit  int
		wantLookup  int
		wantUnknown bool
	}{
		{name: "首次交接提交", first: true, auth: &fakeAuthority{}, wantSubmit: 1},
		{name: "后续按原键查证", auth: &fakeAuthority{}, wantLookup: 1},
		{name: "权威端口缺失失败关闭", first: true, wantUnknown: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			fact := Observe(context.Background(), testClaim(), tt.auth, tt.first)
			if tt.wantUnknown {
				if fact.Decision != FactUnknown || !errors.Is(fact.Err, domain.ErrUnavailable) {
					t.Fatal("权威缺失须失败关闭为待核对")
				}
				return
			}
			a := tt.auth.(*fakeAuthority)
			if a.submitCalls != tt.wantSubmit || a.lookupCalls != tt.wantLookup ||
				a.keys[0] != testOpID {
				t.Fatal("必须按本域 operation_id 固定键交接或查证")
			}
		})
	}
}

// TestEffectiveNeedsExactSwitch 验证 7.3／7.6：仅确切版本切换且必需入口确认新代次才生效。
func TestEffectiveNeedsExactSwitch(t *testing.T) {
	base := Effect{Version: testVersion, Generation: 7, EntriesConfirmed: true, FirstOpen: true}
	cases := []struct {
		name   string
		mutate func(*Effect)
		want   bool
	}{
		{"全部事实齐备", func(*Effect) {}, true},
		{"持久受理尚无首次 OPEN", func(e *Effect) { e.FirstOpen = false }, false},
		{"必需入口部分同步", func(e *Effect) { e.EntriesConfirmed = false }, false},
		{"旧版本切换", func(e *Effect) { e.Version = "version-000" }, false},
		{"旧代次确认", func(e *Effect) { e.Generation-- }, false},
		{"权威读回失败", func(e *Effect) { e.Err = domain.ErrUnavailable }, false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			e := base
			tt.mutate(&e)
			if got := Effective(e, testMaterial()); got != tt.want {
				t.Fatalf("生效判定不符 got=%v", got)
			}
			if tt.want != Settle(StateConfirmed, e, testMaterial()) {
				t.Fatal("结算口径须与生效判定一致")
			}
			if Settle(StateReconciling, e, testMaterial()) {
				t.Fatal("交接未确认不得提前结算")
			}
		})
	}
}
