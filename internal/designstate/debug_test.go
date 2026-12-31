package designstate

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

func debugPrincipal() Principal {
	return Principal{Scope: testPrincipal().Scope, Ref: "task-center",
		Audience: audienceTask, Delegation: "delegation-1"}
}

func admissionPrincipal() Principal {
	return Principal{Scope: testPrincipal().Scope, Ref: "task-center",
		Audience: audienceAdmission, Delegation: "delegation-1"}
}

func debugService() (Service, *fakeStore, *fakeDebug, *fakeAuthority) {
	store := newFakeStore(modernSnapshot())
	auth := testAuthority()
	service, _ := modernService(store, auth)
	debug := newFakeDebug()
	service.Debug = debug
	return service, store, debug, auth
}

func debugVersion(service Service, store *fakeStore, mutate func(*VersionRecord)) {
	version := modernVersionRecord(service)
	if mutate != nil {
		mutate(&version)
	}
	store.versions["ver-1"] = version
}

// 非空 material_refs 与嵌入的材料引用在受理前拒绝；投影只读且不含完整 DSL 或执行权。
func TestProjectDebugScopeBoundary(t *testing.T) {
	for _, tt := range []struct {
		name, audience, purpose, schema string
		scope                           DebugScope
		refs                            []string
		inputs                          map[string]json.RawMessage
		materialSchema, multiTrigger    bool
		want                            error
		kind                            string
	}{
		{name: "整图投影", scope: DebugScope{Kind: "GRAPH"}, kind: "GRAPH"},
		{name: "单节点投影", scope: DebugScope{Kind: "NODE", NodePath: []string{"llm"}},
			kind: "NODE"},
		{name: "非空材料引用受理前被拒", scope: DebugScope{Kind: "GRAPH"},
			refs: []string{"material-1"}, want: domain.ErrInput},
		{name: "输入内嵌材料引用", scope: DebugScope{Kind: "GRAPH"},
			inputs: map[string]json.RawMessage{"q": json.RawMessage(`{"material_ref":"m"}`)},
			want:   domain.ErrInput},
		{name: "需材料的输入", scope: DebugScope{Kind: "GRAPH"},
			materialSchema: true, want: domain.ErrInput},
		{name: "受众不符", audience: audienceBFF, scope: DebugScope{Kind: "GRAPH"},
			want: domain.ErrInput},
		{name: "非 DEBUG 版本", purpose: purposeRC, scope: DebugScope{Kind: "GRAPH"},
			want: domain.ErrState},
		{name: "NODE 不适用于 1.0", schema: schemaLegacy,
			scope: DebugScope{Kind: "NODE", NodePath: []string{"llm"}}, want: domain.ErrInput},
		{name: "多入口整图未指定入口", scope: DebugScope{Kind: "GRAPH"},
			multiTrigger: true, want: domain.ErrInput},
		{name: "未声明独立试运行的节点", scope: DebugScope{Kind: "NODE",
			NodePath: []string{"start"}}, want: domain.ErrInput},
		{name: "非法范围", scope: DebugScope{Kind: "OTHER"}, want: domain.ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, store, debug, auth := debugService()
			debugVersion(service, store, func(v *VersionRecord) {
				if tt.purpose != "" {
					v.Purpose = tt.purpose
				}
				if tt.schema != "" {
					v.Schema = tt.schema
				}
				if tt.materialSchema {
					v.InputSchema = map[string]string{"q": "MATERIAL"}
				}
				if tt.multiTrigger {
					v.Triggers = []string{"start", "llm"}
				}
			})
			p := debugPrincipal()
			if tt.audience != "" {
				p.Audience = tt.audience
			}
			out, err := service.ProjectDebugScope(context.Background(), p,
				DebugRunRequest{Workflow: "wf-1", Version: "ver-1", Scope: tt.scope,
					MaterialRefs: tt.refs, InputValues: tt.inputs})
			if !errors.Is(err, tt.want) {
				t.Fatalf("调试投影判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				if len(tt.refs) != 0 && (store.versionRead != 0 || auth.calls != 0) {
					t.Fatal("材料引用未在受理前拒绝，已读版本或已验权")
				}
				if debug.registerCall != 0 || debug.closeCall != 0 ||
					store.sealCalls != 0 || store.saveCalls != 0 {
					t.Fatal("拒绝的投影创建了任务、快照或门禁")
				}
				return
			}
			assertDebugProjection(t, out, tt.kind)
		})
	}
}

// assertDebugProjection 核对范围收敛与投影类型不回显完整 DSL、布局或执行权。
func assertDebugProjection(t *testing.T, out DebugProjection, kind string) {
	t.Helper()
	if out.Scope.Kind != kind || out.Version.ID != "ver-1" ||
		out.DSLSchemaVersion != schemaModern || out.InputSchema["q"] != "VALUE" {
		t.Fatalf("投影范围或版本摘要不符：%+v", out)
	}
	if kind == "GRAPH" && len(out.ComponentLocks) != 2 {
		t.Fatalf("整图投影未返回整版锁：%+v", out.ComponentLocks)
	}
	if kind == "NODE" && (len(out.ComponentLocks) != 1 ||
		!reflect.DeepEqual(out.Scope.NodePath, []string{"llm"})) {
		t.Fatalf("单节点投影未收敛到所选节点：%+v", out)
	}
	typ := reflect.TypeOf(DebugProjection{})
	for _, field := range []string{"DSL", "Layout", "DispatchGrant"} {
		if _, ok := typ.FieldByName(field); ok {
			t.Fatal("投影类型不应包含完整 DSL、布局或执行权")
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil || strings.Contains(string(encoded), `"layout"`) {
		t.Fatal("投影正文不应回显布局")
	}
}

func debugOpenRequest() AdmissionRequest {
	return AdmissionRequest{Workflow: "wf-1", ID: "admission-1", State: stateOpen,
		Version: "ver-1", Key: "open-key", Epoch: "epoch-1",
		Scope: DebugScope{Kind: "GRAPH"}}
}

// OPEN 与 CLOSED 使用同一准入 ID 与独立稳定键；证据不吻合或 202 保留 OPEN。
func TestUpdateDebugAdmissionEvidence(t *testing.T) {
	for _, tt := range []struct {
		name      string
		open      bool
		terminal  TerminalEvidence
		termErr   error
		wantState string
		want      error
		closes    int
	}{
		{"仅登记 OPEN", false, TerminalEvidence{}, nil, stateOpen, nil, 0},
		{"同准入 ID 证据吻合关闭", true, TerminalEvidence{AdmissionID: "admission-1",
			Workflow: "wf-1", Version: "ver-1", Epoch: "epoch-1",
			Scope: scopeSignature(DebugScope{Kind: "GRAPH"}), Terminal: true},
			nil, stateClosed, nil, 1},
		{"坐标不符保留 OPEN", true, TerminalEvidence{AdmissionID: "admission-1",
			Workflow: "wf-1", Version: "ver-1", Epoch: "old-epoch"},
			nil, stateOpen, domain.ErrState, 0},
		{"202 受理不关闭门禁", true, TerminalEvidence{AdmissionID: "admission-1",
			Workflow: "wf-1", Version: "ver-1", Epoch: "epoch-1",
			Scope: scopeSignature(DebugScope{Kind: "GRAPH"}), Accepted: true},
			nil, stateOpen, domain.ErrState, 0},
		{"终态查证失败保留 OPEN", true, TerminalEvidence{}, domain.ErrUnavailable,
			stateOpen, domain.ErrUnavailable, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, _, debug, auth := debugService()
			open := debugOpenRequest()
			current, err := service.UpdateDebugAdmission(context.Background(),
				admissionPrincipal(), open)
			if err != nil || current.State != stateOpen || debug.registerCall != 1 {
				t.Fatalf("登记 OPEN 失败：%v %+v", err, current)
			}
			if !tt.open {
				again, err := service.UpdateDebugAdmission(context.Background(),
					admissionPrincipal(), open)
				if err != nil || again.State != stateOpen || debug.registerCall != 1 {
					t.Fatal("OPEN 重放重复登记了门禁")
				}
				return
			}
			debug.terminal, debug.terminalErr = tt.terminal, tt.termErr
			p := admissionPrincipal()
			p.Delegation = ""
			closed := debugOpenRequest()
			closed.State, closed.Key, closed.EvidenceRef = stateClosed, "close-key", "evidence-1"
			got, err := service.UpdateDebugAdmission(context.Background(), p, closed)
			if !errors.Is(err, tt.want) || debug.closeCall != tt.closes {
				t.Fatalf("关闭判定不符：got %v closes=%d", err, debug.closeCall)
			}
			if got.State != tt.wantState {
				t.Fatalf("门禁状态不符：got %s want %s", got.State, tt.wantState)
			}
			for _, action := range auth.actions {
				if action != actionAdmissionOpen && action != actionAdmissionClose {
					t.Fatal("准入阶段使用了非专用验权动作")
				}
			}
		})
	}
}

// 查无记录按显式待核对收敛，不凭迟到的关闭证据新开门禁。
func TestDebugAdmissionNoRecord(t *testing.T) {
	service, _, _, _ := debugService()
	req := debugOpenRequest()
	req.State, req.Key, req.EvidenceRef = stateClosed, "close-key", "evidence-1"
	p := admissionPrincipal()
	p.Delegation = ""
	_, err := service.UpdateDebugAdmission(context.Background(), p, req)
	if !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("查无记录未按显式待核对收敛：%v", err)
	}
}

// 同一准入 ID 关闭后不得重开，迟到的 OPEN 按状态冲突收敛。
func TestDebugAdmissionNoReopen(t *testing.T) {
	service, _, debug, _ := debugService()
	open := debugOpenRequest()
	if _, err := service.UpdateDebugAdmission(context.Background(),
		admissionPrincipal(), open); err != nil {
		t.Fatal(err)
	}
	debug.terminal = TerminalEvidence{AdmissionID: open.ID, Workflow: open.Workflow,
		Version: open.Version, Epoch: open.Epoch,
		Scope: scopeSignature(open.Scope), Terminal: true}
	p := admissionPrincipal()
	p.Delegation = ""
	closed := open
	closed.State, closed.Key, closed.EvidenceRef = stateClosed, "close-key", "evidence-1"
	if _, err := service.UpdateDebugAdmission(context.Background(), p, closed); err != nil {
		t.Fatal(err)
	}
	_, err := service.UpdateDebugAdmission(context.Background(), admissionPrincipal(), open)
	if !errors.Is(err, domain.ErrState) {
		t.Fatalf("CLOSED 之后被重开：%v", err)
	}
}
