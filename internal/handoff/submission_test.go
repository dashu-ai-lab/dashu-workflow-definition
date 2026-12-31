package handoff

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// TestSubmitBoundary 验证 7.2：有权提交、串行门禁、同事务登记三项事实、
// operation_id 固定下游键、双摘要固化、202 只表示意图受理。
func TestSubmitBoundary(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*Submission)
		life      Lifecycle
		ledgerErr error
		claim     func() application.Claim
		wantErr   error
		wantRegs  int
	}{
		{name: "有权发布员提交", wantRegs: 1},
		{name: "迁入归档门禁已阻断", life: Lifecycle{Blocked: true}, wantErr: domain.ErrState},
		{name: "门禁权威不可用", life: Lifecycle{Err: domain.ErrUnavailable},
			wantErr: domain.ErrUnavailable},
		{name: "门禁授权权威不可用", life: Lifecycle{Err: domain.ErrAuthUnavailable},
			wantErr: domain.ErrAuthUnavailable},
		{name: "缺发布员主体", mutate: func(s *Submission) { s.Caller = "" },
			wantErr: domain.ErrInput},
		{name: "缺提交原因", mutate: func(s *Submission) { s.Reason = "" },
			wantErr: domain.ErrInput},
		{name: "缺员工提交键", mutate: func(s *Submission) { s.IdempotencyKey = "" },
			wantErr: domain.ErrInput},
		{name: "缺租户环境", mutate: func(s *Submission) { s.Scope.Environment = "" },
			wantErr: domain.ErrInput},
		{name: "操作 ID 不合法", mutate: func(s *Submission) { s.OperationID = "bad/id" },
			wantErr: domain.ErrInput},
		{name: "定义摘要缺失", mutate: func(s *Submission) { s.Plan.Material.Definition = "" },
			wantErr: domain.ErrCondition},
		{name: "清单摘要缺失", mutate: func(s *Submission) { s.Plan.Material.Manifest = "" },
			wantErr: domain.ErrCondition},
		{name: "走通用写入口", mutate: func(s *Submission) { s.Plan.Entry = EntryGeneric },
			wantErr: domain.ErrState},
		{name: "待重新核对审批", mutate: func(s *Submission) { s.Plan.Recheck = true },
			wantErr: domain.ErrState},
		{name: "事务登记失败", ledgerErr: domain.ErrUnavailable, wantErr: domain.ErrUnavailable,
			wantRegs: 1},
		{name: "事务回执换键", claim: func() application.Claim {
			c := testClaim()
			c.Intent.Key = "employee-submit-key"
			return c
		}, wantErr: domain.ErrReplay, wantRegs: 1},
		{name: "事务回执改原材料", claim: func() application.Claim {
			c := testClaim()
			c.Intent.Definition = "sha256:cccc"
			return c
		}, wantErr: domain.ErrReplay, wantRegs: 1},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			sub := testSubmission(testPlan())
			if tt.mutate != nil {
				tt.mutate(&sub)
			}
			gate := &fakeGate{life: tt.life}
			ledger := &fakeLedger{err: tt.ledgerErr}
			if tt.claim != nil {
				ledger.claim = tt.claim()
			}
			got, err := Submit(context.Background(), sub, gate, ledger)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("错误不符 err=%v want=%v", err, tt.wantErr)
			}
			if len(ledger.registrations) != tt.wantRegs {
				t.Fatalf("登记次数不符 n=%d want=%d", len(ledger.registrations), tt.wantRegs)
			}
			if tt.wantErr == nil {
				checkAccepted(t, got, ledger)
			}
		})
	}
}

func checkAccepted(t *testing.T, got Accepted, ledger *fakeLedger) {
	t.Helper()
	if got.Status != StatusAccepted || got.Meaning != MeaningAccepted ||
		got.State != StatePending || got.OperationID != testOpID || got.ExternalCall ||
		got.DownstreamAccepted() || got.Effective() {
		t.Fatal("202 只表示本域意图受理，不得宣称发布域受理或生效")
	}
	reg := ledger.registrations[0]
	if !reg.InFlight || !reg.Original || reg.MaybeWritten {
		t.Fatal("同事务须登记意图、在途与原意图，可能已写入标记留待首次交接前")
	}
	if reg.Intent.Key != testOpID || reg.Intent.Key == "employee-submit-key" ||
		reg.Receipt.ID != testOpID || reg.Receipt.Kind != KindPublish {
		t.Fatal("下游键必须是本域 operation_id，不能是员工提交键")
	}
	if reg.Intent.Definition != testDigest || reg.Intent.Manifest != testManifest ||
		reg.Intent.Target != testTarget {
		t.Fatal("双摘要与原材料须在事务内固化")
	}
	if DownstreamKey(application.Claim{Intent: reg.Intent}) != testOpID {
		t.Fatal("固定下游键读取不符")
	}
	// 登记事实与意图都不得保存员工令牌或短期委托。
	for _, typ := range []reflect.Type{reflect.TypeOf(reg), reflect.TypeOf(reg.Intent)} {
		for i := 0; i < typ.NumField(); i++ {
			name := strings.ToLower(typ.Field(i).Name)
			if strings.Contains(name, "token") || strings.Contains(name, "delegation") ||
				strings.Contains(name, "credential") {
				t.Fatalf("登记事实不得保存凭据字段 %s", typ.Field(i).Name)
			}
		}
	}
}

// TestSubmitExternalCallOutsideTransaction 验证外部调用不在受理事务内。
func TestSubmitExternalCallOutsideTransaction(t *testing.T) {
	auth := &fakeAuthority{}
	got, err := Submit(context.Background(), testSubmission(testPlan()), &fakeGate{}, &fakeLedger{})
	if err != nil || got.ExternalCall || auth.submitCalls != 0 || auth.lookupCalls != 0 {
		t.Fatalf("受理事务不得发起外部调用 err=%v external=%v", err, got.ExternalCall)
	}
	var _ PublicationAuthority = auth
}

// TestSubmitNilPorts 验证端口缺失时失败关闭，不产生登记。
func TestSubmitNilPorts(t *testing.T) {
	cases := []struct {
		name   string
		gate   LifecycleGate
		ledger IntentLedger
	}{
		{"缺串行门禁", nil, &fakeLedger{}},
		{"缺事务登记", &fakeGate{}, nil},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Submit(context.Background(), testSubmission(testPlan()), tt.gate, tt.ledger)
			if !errors.Is(err, domain.ErrInput) {
				t.Fatalf("端口缺失须失败关闭 err=%v", err)
			}
		})
	}
}
