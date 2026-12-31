package designstate

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

func reconciliationCoord() Coordination {
	return Coordination{TaskID: "task-1", AttemptID: "attempt-1", RunID: "run-1",
		Epoch: "epoch-1", Workflow: "wf-1", Version: "ver-1"}
}

func reconciliationPrincipal() Principal {
	return Principal{Scope: testPrincipal().Scope, Ref: "task-center",
		Audience: audienceReconcile, VersionView: viewReconciliation}
}

func executionPrincipal() Principal {
	return Principal{Scope: testPrincipal().Scope, Ref: "engine",
		Audience: audienceEngine}
}

func policyEvidence(version VersionRecord) PolicyEvidence {
	return PolicyEvidence{Purpose: version.Purpose,
		DefinitionDigest: version.DefinitionDigest, ManifestDigest: version.ManifestDigest,
		PolicyRevision: "policy-1", CheckedAt: testNow.Add(-time.Minute),
		ExpiresAt: testNow.Add(time.Hour),
		Policies:  []PolicyProjection{{NodePath: []string{"llm"}, FailurePolicy: "FAIL_NODE"}}}
}

func viewService() (Service, *fakeStore, *fakeAuthority) {
	store := newFakeStore(modernSnapshot())
	auth := testAuthority()
	service, _ := modernService(store, auth)
	return service, store, auth
}

// 对账专用视图只回双摘要与稳定策略；旧纪元、过期证据与凭据混传都失败关闭。
func TestReconciliationViewIsolation(t *testing.T) {
	for _, tt := range []struct {
		name, audience, view, delegation, dispatch, epoch string
		expires                                           time.Time
		digestMismatch                                    bool
		noPort                                            bool
		authFailure                                       error
		want                                              error
	}{
		{name: "专用视图在线核验"},
		{name: "缺视图头", view: "", want: domain.ErrInput},
		{name: "受众不符", audience: audienceBFF, want: domain.ErrInput},
		{name: "员工委托混传", delegation: "delegation-1", want: domain.ErrInput},
		{name: "执行凭据混传", dispatch: "grant", want: domain.ErrInput},
		{name: "旧纪元缓存", epoch: "epoch-0", want: domain.ErrAuthUnavailable},
		{name: "证据到期", expires: testNow.Add(-time.Minute), want: domain.ErrAuthUnavailable},
		{name: "双摘要不符", digestMismatch: true, want: domain.ErrAuthUnavailable},
		{name: "资格证据端口缺失", noPort: true, want: domain.ErrAuthUnavailable},
		{name: "现时验权不可用", authFailure: domain.ErrAuthUnavailable,
			want: domain.ErrAuthUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, store, auth := viewService()
			version := modernVersionRecord(service)
			store.versions["ver-1"] = version
			evidence := policyEvidence(version)
			if !tt.expires.IsZero() {
				evidence.ExpiresAt = tt.expires
			}
			if tt.digestMismatch {
				evidence.DefinitionDigest = "sha256:other"
			}
			epoch := tt.epoch
			if epoch == "" {
				epoch = "epoch-1"
			}
			reconciliation := &fakeReconciliation{epoch: epoch, evidence: evidence}
			if tt.noPort {
				service.Reconciliation = nil
			} else {
				service.Reconciliation = reconciliation
			}
			auth.failure = tt.authFailure
			p := reconciliationPrincipal()
			if tt.audience != "" {
				p.Audience = tt.audience
			}
			if tt.view != "" || tt.name == "缺视图头" {
				p.VersionView = tt.view
			}
			p.Delegation, p.DispatchGrant = tt.delegation, tt.dispatch
			req := ReconciliationRequest{Coordination: reconciliationCoord(),
				View: viewReconciliation}
			out, err := service.ReconciliationView(context.Background(), p, req)
			if !errors.Is(err, tt.want) {
				t.Fatalf("对账视图判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			assertReconciliationEnvelope(t, out, req, version, evidence)
			if auth.calls < 2 || reconciliation.epochCalls != 1 || reconciliation.verifyCalls != 1 {
				t.Fatal("未先取当前纪元、在线资格并重新验权")
			}
		})
	}
}

// assertReconciliationEnvelope 核对专用视图只回双摘要、稳定策略与六坐标。
func assertReconciliationEnvelope(t *testing.T, out ReconciliationEnvelope,
	req ReconciliationRequest, version VersionRecord, evidence PolicyEvidence) {
	t.Helper()
	if out.TaskID != req.TaskID || out.AttemptID != req.AttemptID ||
		out.RunID != req.RunID || out.ExecutionEpoch != req.Epoch ||
		out.Workflow != req.Workflow || out.Version != req.Version ||
		out.DefinitionDigest != version.DefinitionDigest ||
		out.ManifestDigest != version.ManifestDigest ||
		out.PolicySchema != evidence.PolicyRevision || len(out.Policies) != 1 ||
		!out.ExpiresAt.Equal(evidence.ExpiresAt) {
		t.Fatalf("对账视图正文不符：%+v", out)
	}
	typ := reflect.TypeOf(ReconciliationEnvelope{})
	for _, field := range []string{"DSL", "Layout", "ExecutionGrant"} {
		if _, ok := typ.FieldByName(field); ok {
			t.Fatal("对账视图不应返回完整 DSL、布局或执行权")
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil || strings.Contains(string(encoded), `"dsl"`) ||
		strings.Contains(string(encoded), `"layout"`) {
		t.Fatal("对账视图正文回显了 DSL 或布局")
	}
}

// EXECUTION_READ/VERSION 现时读权与对账视图隔离；旧纪元、版本缺失与摘要漂移都拒绝。
func TestExecutionVersionReadIsolation(t *testing.T) {
	for _, tt := range []struct {
		name, epoch, view, delegation string
		noVersion, digestDrift        bool
		authFailure                   error
		want                          error
	}{
		{name: "现时执行读权"},
		{name: "对账视图头混传", view: viewReconciliation, want: domain.ErrInput},
		{name: "员工委托混传", delegation: "delegation-1", want: domain.ErrInput},
		{name: "旧纪元缓存", epoch: "epoch-0", want: domain.ErrAuthUnavailable},
		{name: "版本不存在", noVersion: true, want: domain.ErrVersion},
		{name: "双摘要漂移", digestDrift: true, want: domain.ErrState},
		{name: "现时验权不可用", authFailure: domain.ErrAuthUnavailable,
			want: domain.ErrAuthUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, store, auth := viewService()
			version := modernVersionRecord(service)
			if tt.digestDrift {
				version.DefinitionDigest = "sha256:other"
			}
			if !tt.noVersion {
				store.versions["ver-1"] = version
			}
			epoch := tt.epoch
			if epoch == "" {
				epoch = "epoch-1"
			}
			reconciliation := &fakeReconciliation{epoch: epoch,
				evidence: policyEvidence(version)}
			service.Reconciliation = reconciliation
			auth.failure = tt.authFailure
			p := executionPrincipal()
			p.VersionView, p.Delegation = tt.view, tt.delegation
			out, err := service.ExecutionVersionRead(context.Background(), p,
				ExecutionRequest{Coordination: reconciliationCoord()})
			if !errors.Is(err, tt.want) {
				t.Fatalf("执行读权判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if out.ID != version.ID || out.Workflow != version.Workflow ||
				out.DSLSchemaVersion != schemaModern || out.Epoch != "epoch-1" ||
				out.DefinitionDigest != version.DefinitionDigest ||
				out.ManifestDigest != version.ManifestDigest ||
				string(out.DSL) != string(version.DSL) || len(out.ComponentLocks) != 2 {
				t.Fatalf("执行读回不符：%+v", out)
			}
			if _, ok := reflect.TypeOf(ExecutionVersion{}).FieldByName("Layout"); ok {
				t.Fatal("执行读回不得包含布局")
			}
		})
	}
}
