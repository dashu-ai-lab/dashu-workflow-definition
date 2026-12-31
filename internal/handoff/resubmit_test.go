package handoff

import (
	"errors"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestStrictResubmitConditions 验证 7.4：仅 ABSENT 且严格条件全部齐备才允许同键同参重交。
func TestStrictResubmitConditions(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Ledger)
		fact    Fact
		knownID string
		want    bool
	}{
		{name: "严格条件齐备", fact: Fact{Decision: FactAbsent}, want: true},
		{name: "下游 UNKNOWN 不重交", fact: Fact{Decision: FactUnknown}},
		{name: "查证失败不重交", fact: Fact{Decision: FactAbsent, Err: domain.ErrUnavailable}},
		{name: "已见下游 ID 不重交", fact: Fact{Decision: FactAbsent}, knownID: "downstream-001"},
		{name: "曾取得 ID 不重交", mutate: func(l *Ledger) { l.EverHadID = true },
			fact: Fact{Decision: FactAbsent}},
		{name: "原键失效", mutate: func(l *Ledger) { l.KeyValid = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "账本窗口不完整", mutate: func(l *Ledger) { l.WindowComplete = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "已有受理", mutate: func(l *Ledger) { l.NoAcceptance = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "已消费批准", mutate: func(l *Ledger) { l.NoApprovalConsumption = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "存在在途消费", mutate: func(l *Ledger) { l.NoInflightConsumption = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "写入授权未复验", mutate: func(l *Ledger) { l.WriteAuthorized = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "原批准未复验", mutate: func(l *Ledger) { l.ApprovalBound = false },
			fact: Fact{Decision: FactAbsent}},
		{name: "绑定代次不符", mutate: func(l *Ledger) { l.GenerationMatch = false },
			fact: Fact{Decision: FactAbsent}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			l := fullLedger()
			if tt.mutate != nil {
				tt.mutate(&l)
			}
			if got := MayResubmit(tt.fact, l, tt.knownID); got != tt.want {
				t.Fatalf("重交条件不符 got=%v want=%v", got, tt.want)
			}
			if got := MayResubmit(tt.fact, l, tt.knownID); got != tt.want {
				t.Fatal("重交判定必须是纯规则、可重复")
			}
			step, err := Next(StateReconciling, tt.fact, tt.knownID, l)
			if err != nil || step.Resubmit != tt.want {
				t.Fatalf("状态机重交口径不符 step=%+v err=%v", step, err)
			}
		})
	}
}

// TestTakeoverLookupFirst 验证先持久标记可能已写入、接管先查证且不得改投换键。
func TestTakeoverLookupFirst(t *testing.T) {
	cases := []struct {
		name   string
		ledger Ledger
	}{
		{"初次标记后接管", MarkPossiblyWritten(fullLedger())},
		{"无法证明未尝试时接管", fullLedger()},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			step := Takeover(tt.ledger)
			if step.Action != ActionLookup || !step.LookupOnly || step.Resubmit ||
				step.State != StateReconciling {
				t.Fatalf("接管必须先查证且不投递 step=%+v", step)
			}
			marked := MarkPossiblyWritten(tt.ledger)
			if !marked.MaybeWritten {
				t.Fatal("首次写入前必须持久标记可能已写入")
			}
			hold := hold(Fact{Decision: FactUnknown}, marked)
			if hold.Action != ActionLookup || hold.Resubmit {
				t.Fatal("可能已写入时未知判定只继续查证")
			}
		})
	}
}

// TestSameKeySameMaterial 验证重交必须同键同参，不重解析或换键。
func TestSameKeySameMaterial(t *testing.T) {
	original := testClaim()
	cases := []struct {
		name    string
		mutate  func(*application.Claim)
		wantErr error
	}{
		{"原键原参", func(*application.Claim) {}, nil},
		{"换下游键", func(c *application.Claim) { c.Intent.Key = "other-key" }, domain.ErrReplay},
		{"改目标引用", func(c *application.Claim) { c.Intent.Target = "other-target" }, domain.ErrReplay},
		{"改双摘要", func(c *application.Claim) { c.Intent.Definition = "sha256:cccc" }, domain.ErrReplay},
		{"改操作 ID", func(c *application.Claim) { c.Receipt.ID = "other-op" }, domain.ErrReplay},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			candidate := testClaim()
			tt.mutate(&candidate)
			if err := SameKeySameMaterial(candidate, original); !errors.Is(err, tt.wantErr) {
				t.Fatalf("同键同参判定不符 err=%v", err)
			}
		})
	}
}

// TestDelegationFailureIsNotRejection 验证委托失效或续取失败不构成永久拒绝。
func TestDelegationFailureIsNotRejection(t *testing.T) {
	cases := []struct {
		name string
		in   Delegation
	}{
		{"委托仍有效", Delegation{Valid: true}},
		{"委托失效", Delegation{}},
		{"续取失败", Delegation{Valid: true, RefreshErr: domain.ErrAuthUnavailable}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			step := DelegationOutcome(tt.in)
			if step.State == StateRejected || step.State == StateConfirmed || step.Resubmit ||
				step.Action == ActionSubmit {
				t.Fatalf("委托失效不得收口为拒绝或写入 step=%+v", step)
			}
			if AsyncRecovery() || AsyncDelegationRecoveryEnabled {
				t.Fatal("异步发布委托恢复未联签分支不得启用")
			}
			if !WriteWithInvalidDelegation(tt.in) && tt.in.Valid && tt.in.RefreshErr == nil {
				t.Fatal("有效委托才可能取得写入资格")
			}
			if WriteWithInvalidDelegation(Delegation{}) {
				t.Fatal("失效委托绝不能写入")
			}
		})
	}
}
