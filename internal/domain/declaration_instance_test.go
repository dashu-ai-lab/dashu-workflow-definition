package domain

import (
	"encoding/json"
	"errors"
	"testing"
)

const instanceFixture = `{"id":"n1","type":"llm","node_version":"2",` +
	`"resource_ref":{"resource_id":"res-1","version":""}}`

// instanceAuthorityFake 只记录现时验权调用与锁定引用，不缓存上一次结论。
type instanceAuthorityFake struct {
	ref     InstanceRef
	calls   int
	failure error
}

func (f *instanceAuthorityFake) Verify(ref InstanceRef) error {
	f.calls++
	f.ref = ref
	return f.failure
}

// 表达式在 literal／var／object 中三选一，object 只按声明开放递归组装。
func TestCheckExpressionThreeWay(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		allow     bool
		want      error
	}{
		{"字面量", `{"literal":1}`, false, nil},
		{"两段上游引用", `{"var":["upstream","total"]}`, false, nil},
		{"object 未开放", `{"object":{"q":{"literal":1}}}`, false, ErrInput},
		{"object 已开放", `{"object":{"q":{"literal":1}}}`, true, nil},
		{"三选一被破坏", `{"literal":1,"var":["upstream","total"]}`, true, ErrInput},
		{"引用段数不符", `{"var":["upstream"]}`, false, ErrInput},
		{"未知形式", `{"script":"return 1"}`, true, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckExpression(json.RawMessage(tt.raw), tt.allow); !errors.Is(err, tt.want) {
				t.Fatalf("表达式判定不符：got %v want %v", err, tt.want)
			}
		})
	}
}

// 能力标志只由已登记规则键推导，不从类型名猜测。
func TestProfileFromDeclarationRules(t *testing.T) {
	for _, tt := range []struct {
		name    string
		decl    Declaration
		want    error
		allowed bool
	}{
		{"缺类型与版本", Declaration{}, ErrInput, false},
		{"未登记规则键", Declaration{Type: "llm", NodeVersion: "2"}, nil, false},
		{"已登记容器规则", Declaration{Type: "llm", NodeVersion: "2",
			Rules: []string{"subgraph_container", "object_expression"}}, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			profile, err := ProfileFromDeclaration(tt.decl)
			if !errors.Is(err, tt.want) {
				t.Fatalf("声明映射不符：got %v want %v", err, tt.want)
			}
			if tt.want == nil && (profile.ContainerAllowed || profile.ObjectAllowed) != tt.allowed {
				t.Fatal("能力标志未按已登记规则键推导")
			}
		})
	}
}

// 保存允许版本暂缺，封存锁精确版本并现时验权；未知扩展与伪造输出都拒绝。
func TestCheckInstancePhasePrecision(t *testing.T) {
	profile := InstanceProfile{Type: "llm", NodeVersion: "2"}
	sealed := `{"id":"n1","type":"llm","node_version":"2",` +
		`"resource_ref":{"resource_id":"res-1","version":"1"}}`
	for _, tt := range []struct {
		name, node, phase string
		profile           InstanceProfile
		authority         *instanceAuthorityFake
		want              error
		version           string
	}{
		{"保存暂缺版本", instanceFixture, phaseSave, profile, nil, nil, ""},
		{"封存缺版本被拒", instanceFixture, phaseSeal, profile, &instanceAuthorityFake{}, ErrInput, ""},
		{"封存锁精确版本并验权", sealed, phaseSeal, profile, &instanceAuthorityFake{}, nil, "1"},
		{"封存验权失败", sealed, phaseSeal, profile,
			&instanceAuthorityFake{failure: ErrDenied}, ErrDenied, ""},
		{"未知阶段", instanceFixture, "PUBLISH", profile, nil, ErrInput, ""},
		{"未知扩展字段", `{"id":"n1","type":"llm","node_version":"2","extra":1}`,
			phaseSave, profile, nil, ErrInput, ""},
		{"伪造 outputs", `{"id":"n1","type":"llm","node_version":"2","outputs":{}}`,
			phaseSave, profile, nil, ErrInput, ""},
		{"两类引用混填", `{"id":"n1","type":"llm","node_version":"2",` +
			`"resource_ref":{"resource_id":"res-1","version":""},` +
			`"tool_action_ref":{"resource_id":"res-2","version":"1","action":"run"}}`,
			phaseSave, profile, nil, ErrInput, ""},
		{"表达式三选一被破坏", `{"id":"n1","type":"llm","node_version":"2",` +
			`"inputs":{"q":{"literal":1,"var":["a","b"]}}}`,
			phaseSave, profile, nil, ErrInput, ""},
		{"超时超受管上限", `{"id":"n1","type":"llm","node_version":"2","timeout_ms":30001}`,
			phaseSave, InstanceProfile{Type: "llm", NodeVersion: "2", TimeoutAllowed: true},
			nil, ErrInput, ""},
		{"错误策略重试被拒", `{"id":"n1","type":"llm","node_version":"2",` +
			`"error_policy":{"strategy":"FAIL_NODE","retry":true}}`,
			phaseSave, InstanceProfile{Type: "llm", NodeVersion: "2", ErrorPolicyAllowed: true},
			nil, ErrInput, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var authority InstanceAuthority
			if tt.authority != nil {
				authority = tt.authority
			}
			summary, err := CheckInstance(json.RawMessage(tt.node), tt.profile, tt.phase, authority)
			if !errors.Is(err, tt.want) {
				t.Fatalf("实例判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if summary.Ref.Version != tt.version || summary.Digest == "" {
				t.Fatal("封存摘要未锁定精确引用")
			}
			if tt.phase == phaseSeal && (tt.authority.calls != 1 ||
				tt.authority.ref.ResourceID != "res-1") {
				t.Fatal("封存现时验权未按原锁定引用执行")
			}
		})
	}
	t.Run("无权威重验失败关闭", func(t *testing.T) {
		if err := RecheckInstance(InstanceSummary{Ref: InstanceRef{ResourceID: "res-1"}},
			nil); !errors.Is(err, ErrDenied) {
			t.Fatal("权威缺失时重验应失败关闭")
		}
	})
	t.Run("执行前按原引用重验", func(t *testing.T) {
		auth := &instanceAuthorityFake{}
		summary, err := CheckInstance(json.RawMessage(sealed), profile, phaseSeal, auth)
		if err != nil {
			t.Fatal(err)
		}
		if err := RecheckInstance(summary, auth); err != nil || auth.calls != 2 ||
			auth.ref.Version != "1" {
			t.Fatal("执行前重验未使用同一锁定引用")
		}
	})
}

// 超时结果未知时只按原调用标识对账，不自动重发。
func TestReconcileTimeout(t *testing.T) {
	for _, tt := range []struct {
		name, original, observed string
		want                     error
	}{
		{"同一调用标识", "attempt-1", " attempt-1 ", nil},
		{"标识不符", "attempt-1", "attempt-2", ErrCondition},
		{"原标识缺失", "", "attempt-1", ErrInput},
		{"观察标识缺失", "attempt-1", "", ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := ReconcileTimeout(tt.original, tt.observed); !errors.Is(err, tt.want) {
				t.Fatalf("超时对账不符：got %v want %v", err, tt.want)
			}
		})
	}
}

// 动态出口按配置生成，重复或非法标识不返回部分端口集合。
func TestGenerateDynamicOutlets(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		profile      InstanceProfile
		want         []string
		wantErr      error
	}{
		{"未开启动态出口", `{}`, InstanceProfile{}, nil, nil},
		{"classifier 的 classes", `{"classes":[{"id":"c1"}]}`,
			InstanceProfile{Type: "classifier", DynamicOutlets: true}, []string{"c1"}, nil},
		{"条件扩展的 cases 与 else", `{"cases":[{"id":"yes"}]}`,
			InstanceProfile{Type: "if_else", DynamicOutlets: true}, []string{"yes", "else"}, nil},
		{"重复标识", `{"cases":[{"id":"yes"},{"id":"yes"}]}`,
			InstanceProfile{Type: "if_else", DynamicOutlets: true}, nil, ErrInput},
		{"非法标识", `{"cases":[{"id":"bad id"}]}`,
			InstanceProfile{Type: "if_else", DynamicOutlets: true}, nil, ErrInput},
		{"非对象配置", `[]`, InstanceProfile{Type: "if_else", DynamicOutlets: true}, nil, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := GenerateDynamicOutlets(tt.profile,
				InstanceNode{ID: "n1", Config: json.RawMessage(tt.config)})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("动态出口判定不符：got %v want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("动态出口不符：got %v want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("动态出口顺序不符：got %v want %v", got, tt.want)
				}
			}
		})
	}
}

// 控制边拒绝未知端口、重复边与回环，问题项只给稳定路径。
func TestCheckInstanceEdgesRejectsInvalidGraph(t *testing.T) {
	profiles := map[string]InstanceProfile{
		"a": {Type: "a", Ports: DeclarationPorts{Out: []DeclarationPort{{Key: ""}},
			In: []DeclarationPort{{Key: ""}}}},
		"b": {Type: "b", Ports: DeclarationPorts{Out: []DeclarationPort{{Key: ""}},
			In: []DeclarationPort{{Key: ""}}}},
	}
	nodes := []InstanceNode{{ID: "a"}, {ID: "b"}}
	profileOf := func(id string) (InstanceProfile, error) {
		p, ok := profiles[id]
		if !ok {
			return InstanceProfile{}, ErrInput
		}
		return p, nil
	}
	for _, tt := range []struct {
		name      string
		edges     []Edge
		failIndex bool
	}{
		{"合法控制边", []Edge{{Source: "a", Target: "b"}}, false},
		{"重复边", []Edge{{Source: "a", Target: "b"}, {Source: "a", Target: "b"}}, true},
		{"未知端口", []Edge{{Source: "a", Target: "b", SourcePort: "other"}}, true},
		{"端点不可判定", []Edge{{Source: "a", Target: "missing"}}, true},
		{"非回环图回边", []Edge{{Source: "a", Target: "b"}, {Source: "b", Target: "a"}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issues := CheckInstanceEdges(nodes, tt.edges, profileOf)
			if (len(issues) != 0) != tt.failIndex {
				t.Fatalf("控制边问题项不符：%+v", issues)
			}
			for _, issue := range issues {
				if issue.Severity != "ERROR" || issue.Path == "" {
					t.Fatal("问题项未给出严重级别与稳定路径")
				}
			}
		})
	}
	t.Run("声明不可判定立即收敛", func(t *testing.T) {
		issues := CheckInstanceEdges([]InstanceNode{{ID: "unknown"}}, nil, profileOf)
		if len(issues) != 1 || issues[0].Path != "/nodes" {
			t.Fatalf("声明不可判定未失败关闭：%+v", issues)
		}
	})
}
