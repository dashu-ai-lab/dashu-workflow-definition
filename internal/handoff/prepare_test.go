package handoff

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// prepareCase 表示 7.1 的一类输入与期望结论，供表驱动用例复验。
type prepareCase struct {
	name        string
	mutate      func(*fakeAuthorities)
	wantErr     error
	wantCheck   bool
	wantSubmit  bool
	wantDetails int
	wantInputs  int
}

// prepareCases 汇总正常准备、无引用、变化重核与权威不可用分支。
func prepareCases() []prepareCase {
	return []prepareCase{
		{name: "正常准备", wantSubmit: true, wantDetails: 1, wantInputs: 1},
		{name: "原输入未披露引用", mutate: func(a *fakeAuthorities) { a.target = "" },
			wantErr: domain.ErrInput, wantDetails: 1, wantInputs: 1},
		{name: "引用字符不合法", mutate: func(a *fakeAuthorities) { a.target = "bad/target" },
			wantErr: domain.ErrInput, wantDetails: 1, wantInputs: 1},
		{name: "引用含空白不拼装", mutate: func(a *fakeAuthorities) { a.target = " " + testTarget },
			wantErr: domain.ErrInput, wantDetails: 1, wantInputs: 1},
		{name: "材料变化重核",
			mutate:  func(a *fakeAuthorities) { a.bound.Material.Definition = "sha256:cccc" },
			wantErr: domain.ErrCondition, wantCheck: true, wantDetails: 1, wantInputs: 1},
		{name: "目标变化重核", mutate: func(a *fakeAuthorities) { a.bound.Target = "other-target" },
			wantErr: domain.ErrCondition, wantCheck: true, wantDetails: 1, wantInputs: 1},
		{name: "代次变化重核", mutate: func(a *fakeAuthorities) { a.bound.Material.Generation++ },
			wantErr: domain.ErrCondition, wantCheck: true, wantDetails: 1, wantInputs: 1},
		{name: "权限代次变化重核", mutate: func(a *fakeAuthorities) { a.perm.Generation++ },
			wantErr: domain.ErrCondition, wantCheck: true, wantDetails: 1, wantInputs: 1},
		{name: "无权不提交", mutate: func(a *fakeAuthorities) { a.perm.Allowed = false },
			wantErr: domain.ErrDenied, wantDetails: 1, wantInputs: 1},
		{name: "非候选版本不重新取引用",
			mutate:  func(a *fakeAuthorities) { a.detail.Purpose = "DEBUG" },
			wantErr: domain.ErrState, wantDetails: 1},
		{name: "版本详情权威不可用",
			mutate:  func(a *fakeAuthorities) { a.detailErr = domain.ErrUnavailable },
			wantErr: domain.ErrUnavailable, wantDetails: 1},
		{name: "原输入读回权威不可用",
			mutate:  func(a *fakeAuthorities) { a.targetErr = domain.ErrAuthUnavailable },
			wantErr: domain.ErrAuthUnavailable, wantDetails: 1, wantInputs: 1},
		{name: "批准绑定权威不可用",
			mutate:  func(a *fakeAuthorities) { a.boundErr = domain.ErrUnavailable },
			wantErr: domain.ErrUnavailable, wantDetails: 1, wantInputs: 1},
		{name: "在线判权权威不可用",
			mutate:  func(a *fakeAuthorities) { a.permErr = domain.ErrAuthUnavailable },
			wantErr: domain.ErrAuthUnavailable, wantDetails: 1, wantInputs: 1},
	}
}

// TestPrepareTargetSource 验证 7.1：确切版本单次读回、原引用只读回、
// 无有效引用不提交不拼装不走通用写入口、变化重新核对审批。
func TestPrepareTargetSource(t *testing.T) {
	for _, tt := range prepareCases() {
		t.Run(tt.name, func(t *testing.T) {
			checkPrepareCase(t, tt)
		})
	}
}

// checkPrepareCase 逐项断言准备结论、读回次数与失败关闭语义。
func checkPrepareCase(t *testing.T, tt prepareCase) {
	t.Helper()
	a := goodAuthorities()
	if tt.mutate != nil {
		tt.mutate(a)
	}
	plan, err := Prepare(context.Background(), testScope, testWorkflow, testVersion,
		testApproval, Authorities{Inputs: a, Versions: a, Approval: a, Policy: a})
	if !errors.Is(err, tt.wantErr) {
		t.Fatalf("错误不符 err=%v want=%v", err, tt.wantErr)
	}
	if a.detailCalls != tt.wantDetails || a.inputCalls != tt.wantInputs {
		t.Fatalf("读回次数不符 detail=%d inputs=%d", a.detailCalls, a.inputCalls)
	}
	if tt.wantErr != nil && !tt.wantCheck && (plan.Eligible || plan.Entry != "" || MaySubmit(plan)) {
		t.Fatal("失败场景不得给出可提交计划或通用写入口")
	}
	if tt.wantCheck && (!plan.Recheck || plan.Eligible || plan.Entry == EntryGeneric) {
		t.Fatal("变化场景须重新核对审批且不沿用旧绑定")
	}
	if tt.wantSubmit && (plan.Target != testTarget || plan.Entry != EntryPublication || !MaySubmit(plan)) {
		t.Fatal("正常计划必须只取原引用并走唯一写入口")
	}
	// 无有效引用或变化重核时不得发起本域提交、不登记在途。
	if !tt.wantSubmit {
		gate, ledger := &fakeGate{}, &fakeLedger{}
		_, err := Submit(context.Background(), testSubmission(plan), gate, ledger)
		if !errors.Is(err, domain.ErrState) || ledger.registrations != nil {
			t.Fatalf("无引用不得提交或登记在途 err=%v n=%d", err, len(ledger.registrations))
		}
	}
}

// TestPrepareMissingPorts 验证缺任一权威时失败关闭，且不重新取引用。
func TestPrepareMissingPorts(t *testing.T) {
	a := goodAuthorities()
	cases := []struct {
		name string
		in   Authorities
	}{
		{"缺原输入读回", Authorities{Versions: a, Approval: a, Policy: a}},
		{"缺版本详情", Authorities{Inputs: a, Approval: a, Policy: a}},
		{"缺批准绑定", Authorities{Inputs: a, Versions: a, Policy: a}},
		{"缺在线判权", Authorities{Inputs: a, Versions: a, Approval: a}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Prepare(context.Background(), testScope, testWorkflow, testVersion,
				testApproval, tt.in)
			if !errors.Is(err, domain.ErrUnavailable) || a.detailCalls != 0 {
				t.Fatalf("缺端口须失败关闭 err=%v detailCalls=%d", err, a.detailCalls)
			}
		})
	}
}

// TestOnDraftEditKeepsPendingVersion 验证草稿编辑不改变待审确切版本与批准绑定。
func TestOnDraftEditKeepsPendingVersion(t *testing.T) {
	cases := []struct {
		name     string
		revision int64
	}{
		{"首次编辑", 2},
		{"多次编辑", 9},
		{"并发推进", 42},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			plan := testPlan()
			got := OnDraftEdit(plan, tt.revision)
			if !reflect.DeepEqual(got, plan) || got.Material.Version != testVersion ||
				got.Target != testTarget {
				t.Fatal("草稿编辑不得改写待审版本、原引用或批准绑定")
			}
		})
	}
}

func testSubmission(plan Plan) Submission {
	return Submission{Scope: testScope, Caller: "publisher-subject-ref", OperationID: testOpID,
		IdempotencyKey: "employee-submit-key", Reason: "按批准计划发布", Plan: plan}
}
