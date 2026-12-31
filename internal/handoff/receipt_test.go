package handoff

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

func testReceipt(kind string) domain.Receipt {
	return domain.Receipt{ID: testOpID, Workflow: testWorkflow, Kind: kind}
}

// TestProjectKindsAndStates 验证 7.6 五类 kind 与四类 state 的可披露边界。
func TestProjectKindsAndStates(t *testing.T) {
	if len(Kinds()) != 5 || len(States()) != 4 || ValidKind("UNKNOWN") || ValidState("SUCCEEDED") {
		t.Fatal("回执枚举必须恰为五类操作与四类交接状态")
	}
	for _, kind := range Kinds() {
		for _, state := range States() {
			t.Run(kind+"/"+state, func(t *testing.T) {
				in := ProjectionInput{Receipt: testReceipt(kind), Handoff: state,
					Downstream: "downstream-001", Material: testMaterial(),
					Reason: ReasonApprovalRejected}
				p, err := Project(in)
				if err != nil {
					t.Fatalf("合法枚举不得拒绝投影 err=%v", err)
				}
				if p.Receipt.State != state || p.Handoff != state {
					t.Fatal("回执须返回本域交接状态")
				}
				if state == StateConfirmed {
					if p.Receipt.Downstream == nil || *p.Receipt.Downstream != "downstream-001" {
						t.Fatal("仅 CONFIRMED 且引用有效才给 downstream_ref")
					}
				} else if p.Receipt.Downstream != nil {
					t.Fatal("非 CONFIRMED 一律 downstream_ref:null")
				}
				if p.FailureReason != "" && !(kind == KindPublish && state == StateRejected) {
					t.Fatal("非 PUBLISH+REJECTED 不返回 failure_reason")
				}
				if kind != KindPublish && p.Effective {
					t.Fatal("其他操作不得显示发布生效")
				}
				if state == StatePending || state == StateReconciling {
					if !p.PendingVerification {
						t.Fatal("在途回执必须显式待核对")
					}
				}
			})
		}
	}
}

// TestProjectFailClosed 验证失败关闭、部分同步不生效、脱敏与权威不可用码语义。
func TestProjectFailClosed(t *testing.T) {
	full := Effect{Version: testVersion, Generation: 7, EntriesConfirmed: true, FirstOpen: true}
	cases := []struct {
		name       string
		mutate     func(*ProjectionInput)
		wantErr    error
		wantCode   int
		wantEff    bool
		wantReason string
	}{
		{name: "确认且权威生效事实齐备", mutate: func(in *ProjectionInput) {
			in.Effect = full
		}, wantEff: true},
		{name: "确认但部分入口同步", mutate: func(in *ProjectionInput) {
			in.Effect = Effect{Version: testVersion, Generation: 7, FirstOpen: true}
		}},
		{name: "持久受理与首次 OPEN 之间", mutate: func(in *ProjectionInput) {
			in.Effect = Effect{Version: testVersion, Generation: 7, EntriesConfirmed: true}
		}},
		{name: "确认却缺权威引用", mutate: func(in *ProjectionInput) {
			in.Downstream = ""
		}, wantErr: domain.ErrUnavailable},
		{name: "确认却引用不合法", mutate: func(in *ProjectionInput) {
			in.Downstream = "bad/ref"
		}, wantErr: domain.ErrUnavailable},
		{name: "授权权威不可用", mutate: func(in *ProjectionInput) {
			in.Err = domain.ErrAuthUnavailable
		}, wantCode: CodeAuthUnavailable},
		{name: "依赖权威不可用", mutate: func(in *ProjectionInput) {
			in.Err = domain.ErrUnavailable
		}, wantCode: CodeDependencyUnavailable},
		{name: "跨层包装沿用原码", mutate: func(in *ProjectionInput) {
			in.Err = fmt.Errorf("查证: %w", domain.ErrUnavailable)
		}, wantCode: CodeDependencyUnavailable},
		{name: "未知原因脱敏为空", mutate: func(in *ProjectionInput) {
			in.Handoff, in.Downstream, in.Reason = StateRejected, "", "employee-private-task-id"
		}},
		{name: "可披露类别不写标识", mutate: func(in *ProjectionInput) {
			in.Handoff, in.Downstream = StateRejected, ""
			in.Reason = ReasonPolicyDenied
		}, wantReason: ReasonPolicyDenied},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			in := ProjectionInput{Receipt: testReceipt(KindPublish), Handoff: StateConfirmed,
				Downstream: "downstream-001", Material: testMaterial(), Effect: full}
			tt.mutate(&in)
			p, err := Project(in)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("错误不符 err=%v want=%v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if p.Code != tt.wantCode || p.Effective != tt.wantEff {
				t.Fatalf("码与生效不符 code=%d effective=%v", p.Code, p.Effective)
			}
			if p.FailureReason != tt.wantReason {
				t.Fatalf("脱敏原因不符 got=%q", p.FailureReason)
			}
			if strings.Contains(p.FailureReason, "employee") ||
				strings.Contains(p.FailureReason, "workflow-001") {
				t.Fatal("脱敏原因不得透出无权任务、人员或资源标识")
			}
			if tt.wantCode != CodeNone && (p.Effective || !p.PendingVerification) {
				t.Fatal("权威不可用须失败关闭且显式待核对")
			}
		})
	}
}

// TestRecoverByOriginalKey 验证已知 ID 只查原操作、原键重放与显式待核对。
func TestRecoverByOriginalKey(t *testing.T) {
	cases := []struct {
		name       string
		knownID    string
		key        string
		authorized bool
		want       string
	}{
		{"已知本域操作 ID", testOpID, "original-key", true, ActionLookup},
		{"已知 ID 但已撤权", testOpID, "original-key", false, ActionLookup},
		{"丢回执按原键原参重放", "", "original-key", true, ActionReplay},
		{"原键失效待核对", "", "bad/key", true, ActionHold},
		{"撤权后不得返回原回执", "", "original-key", false, ActionHold},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got := Recover(tt.knownID, tt.key, tt.authorized)
			if got != tt.want {
				t.Fatalf("恢复动作不符 got=%s want=%s", got, tt.want)
			}
			if ReResolvesTarget(got) || RepeatsApproval(got) {
				t.Fatal("已知 ID 重试不得重取引用或重复消费批准")
			}
		})
	}
}

// TestDefinitionResponsibility 验证职责边界：批准消费与切换不归 Definition。
func TestDefinitionResponsibility(t *testing.T) {
	cases := []struct {
		name   string
		action string
		want   bool
	}{
		{"提交发布意图", "SUBMIT_INTENT", true},
		{"返回权威引用", "RETURN_AUTHORITATIVE_REF", true},
		{"查原操作", "LOOKUP_ORIGINAL_OPERATION", true},
		{"消费批准", "CONSUME_APPROVAL", false},
		{"切换生效绑定", "SWITCH_BINDING", false},
		{"写任务终态", "WRITE_TASK_TERMINAL", false},
		{"代判权", "DELEGATE_AUTHZ", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := DefinitionOwns(tt.action); got != tt.want {
				t.Fatalf("职责边界不符 action=%s got=%v", tt.action, got)
			}
		})
	}
	if got := AuthorityCode(nil); got != CodeNone {
		t.Fatal("无错误不得给出失败码")
	}
}
