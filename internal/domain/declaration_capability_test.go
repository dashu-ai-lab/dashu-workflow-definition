package domain

import (
	"errors"
	"slices"
	"testing"
)

// capabilityAuthorityFake 只按注入的回包与隔离结论复验批查规则，不发起网络调用。
type capabilityAuthorityFake struct {
	reply    []CapabilityReplyItem
	failure  error
	isolated bool
	isoErr   error
	nodes    []string
}

func (f *capabilityAuthorityFake) Query(_ []CapabilityQueryItem) ([]CapabilityReplyItem, error) {
	return f.reply, f.failure
}

func (f *capabilityAuthorityFake) Isolated(nodeID string) (bool, error) {
	f.nodes = append(f.nodes, nodeID)
	return f.isolated, f.isoErr
}

func capabilityQuery() []CapabilityQueryItem {
	return []CapabilityQueryItem{
		{Type: "llm", NodeVersion: "2", ContractDigest: "sha256:bbb",
			SandboxRequired: false, NodeID: "n1"},
		{Type: "code", NodeVersion: "1", ContractDigest: "sha256:aaa",
			SandboxRequired: true, NodeID: "n2"},
	}
}

func capabilityPassReply() []CapabilityReplyItem {
	return []CapabilityReplyItem{
		{Type: "llm", NodeVersion: "2", ContractDigest: "sha256:bbb",
			Verdict: capabilityVerdictPass, Sandbox: capabilityNotApply},
		{Type: "code", NodeVersion: "1", ContractDigest: "sha256:aaa",
			Verdict: capabilityVerdictPass, Sandbox: capabilityVerdictPass},
	}
}

// 去重键恰为类型、版本与摘要三元组，保持首次出现顺序；缺项直接拒绝。
func TestDeduplicateCapabilityQuery(t *testing.T) {
	for _, tt := range []struct {
		name  string
		items []CapabilityQueryItem
		want  int
		err   error
	}{
		{"三元组去重", append(capabilityQuery(), capabilityQuery()[0]), 2, nil},
		{"缺类型", []CapabilityQueryItem{{NodeVersion: "1", ContractDigest: "d", NodeID: "n"}},
			0, ErrInput},
		{"缺节点标识", []CapabilityQueryItem{{Type: "llm", NodeVersion: "1",
			ContractDigest: "d"}}, 0, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DeduplicateCapabilityQuery(tt.items)
			if !errors.Is(err, tt.err) || len(got) != tt.want {
				t.Fatalf("去重判定不符：got %d %v want %d %v", len(got), err, tt.want, tt.err)
			}
			if tt.err == nil && got[0].NodeID != "n1" {
				t.Fatal("去重未保持首次出现顺序")
			}
		})
	}
}

// 缺项、重复、错序、非法枚举与沙箱类别不符一律收敛为依赖哨兵。
func TestCheckCapabilityBatchFailsClosed(t *testing.T) {
	for _, tt := range []struct {
		name      string
		authority *capabilityAuthorityFake
		want      error
	}{
		{"权威缺失", nil, ErrAuthUnavailable},
		{"权威回包错误", &capabilityAuthorityFake{failure: ErrUnavailable}, ErrUnavailable},
		{"回包缺项", &capabilityAuthorityFake{reply: capabilityPassReply()[:1]}, ErrUnavailable},
		{"回包错序", &capabilityAuthorityFake{reply: []CapabilityReplyItem{
			capabilityPassReply()[1], capabilityPassReply()[0]}}, ErrUnavailable},
		{"回包重复", &capabilityAuthorityFake{reply: []CapabilityReplyItem{
			capabilityPassReply()[0], capabilityPassReply()[0]}}, ErrUnavailable},
		{"非法 verdict", &capabilityAuthorityFake{reply: []CapabilityReplyItem{
			{Type: "llm", NodeVersion: "2", ContractDigest: "sha256:bbb", Verdict: "MAYBE",
				Sandbox: capabilityNotApply}, capabilityPassReply()[1]}}, ErrUnavailable},
		{"沙箱类别不符", &capabilityAuthorityFake{reply: []CapabilityReplyItem{
			capabilityPassReply()[0], {Type: "code", NodeVersion: "1",
				ContractDigest: "sha256:aaa", Verdict: capabilityVerdictPass,
				Sandbox: capabilityNotApply}}}, ErrUnavailable},
		{"沙箱未隔离", &capabilityAuthorityFake{reply: capabilityPassReply()}, ErrUnavailable},
		{"沙箱结论未知", &capabilityAuthorityFake{reply: capabilityPassReply(),
			isolated: true, isoErr: ErrAuthUnavailable}, ErrAuthUnavailable},
		{"双项吻合且沙箱就绪", &capabilityAuthorityFake{reply: capabilityPassReply(),
			isolated: true}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var authority CapabilityBatchAuthority
			if tt.authority != nil {
				authority = tt.authority
			}
			reply, err := CheckCapabilityBatch(capabilityQuery(), authority)
			if !errors.Is(err, tt.want) {
				t.Fatalf("批查判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if len(reply) != 2 || !slices.Equal(tt.authority.nodes, []string{"n2"}) {
				t.Fatalf("批查未按去重请求返回或未按节点尝试独立沙箱：%+v", tt.authority.nodes)
			}
		})
	}
}

// 历史五类目录内容与修订不变，新类型不混入旧实例。
func TestCheckLegacyCatalogIsolation(t *testing.T) {
	items := []Capability{}
	for _, kind := range legacyCapabilityTypes {
		items = append(items, Capability{Type: kind})
	}
	drifted := append([]Capability{}, items...)
	drifted[0] = Capability{Type: "code"}
	for _, tt := range []struct {
		name     string
		registry Registry
		want     error
	}{
		{"原五类目录", Registry{Revision: RegistryRevision, Items: items}, nil},
		{"修订漂移", Registry{Revision: "other", Items: items}, ErrUnavailable},
		{"混入新类型", Registry{Revision: RegistryRevision, Items: drifted}, ErrUnavailable},
		{"目录缺项", Registry{Revision: RegistryRevision, Items: items[:1]}, ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckLegacyCatalog(tt.registry); !errors.Is(err, tt.want) {
				t.Fatalf("旧目录判定不符：got %v want %v", err, tt.want)
			}
		})
	}
}

func validBoundary() GraphBoundary {
	return GraphBoundary{SchemaVersion: dslSchemaV11, Mode: "WORKFLOW",
		Triggers: []Trigger{{NodeID: "n1"}},
		Nodes: []BoundaryNode{{ID: "n1", Type: "llm", NodeVersion: "2",
			ContractDigest: "sha256:bbb"}}}
}

// 模式、入口、规模、深度、跨层直连与契约摘要给 ERROR 问题项并拒绝封存。
func TestCheckGraphBoundaryRejectsOverlimits(t *testing.T) {
	for _, tt := range []struct {
		name    string
		mutate  func(*GraphBoundary)
		failing bool
	}{
		{"合规最小图", func(*GraphBoundary) {}, false},
		{"非法模式", func(g *GraphBoundary) { g.Mode = "CHAT" }, true},
		{"缺触发入口", func(g *GraphBoundary) { g.Triggers = nil }, true},
		{"入口不在图内", func(g *GraphBoundary) {
			g.Triggers = []Trigger{{NodeID: "other"}}
		}, true},
		{"缺契约摘要", func(g *GraphBoundary) { g.Nodes[0].ContractDigest = "" }, true},
		{"跨层直连", func(g *GraphBoundary) {
			g.Nodes = append(g.Nodes, BoundaryNode{ID: "n2", Type: "llm",
				NodeVersion: "2", ContractDigest: "sha256:aaa", Layer: 1})
			g.Edges = []BoundaryEdge{{Source: "n1", Target: "n2", TargetLayer: 1}}
			g.ContainerOwnerAllowed = true
		}, true},
		{"容器未开放", func(g *GraphBoundary) { g.Nodes[0].Layer = 1 }, true},
		{"深度越界", func(g *GraphBoundary) {
			g.Nodes[0].Layer = maxGraphDepth
			g.ContainerOwnerAllowed = true
		}, true},
		{"节点越界", func(g *GraphBoundary) {
			for i := 0; i < maxGraphNodes; i++ {
				g.Nodes = append(g.Nodes, BoundaryNode{ID: "x", Type: "llm",
					NodeVersion: "2", ContractDigest: "sha256:aaa"})
			}
		}, true},
		{"边越界", func(g *GraphBoundary) {
			for i := 0; i <= maxGraphEdges; i++ {
				g.Edges = append(g.Edges, BoundaryEdge{Source: "n1", Target: "n1"})
			}
		}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graph := validBoundary()
			tt.mutate(&graph)
			issues := CheckGraphBoundary(graph)
			if (len(issues) != 0) != tt.failing {
				t.Fatalf("边界问题项不符：%+v", issues)
			}
			for _, issue := range issues {
				if issue.Severity != "ERROR" || issue.Path == "" || issue.Message == "" {
					t.Fatal("问题项缺少严重级别、路径或固定诊断")
				}
			}
			if !tt.failing && RequireSeal(issues) != nil {
				t.Fatal("合规图不应被拒绝封存")
			}
			if tt.failing && !errors.Is(RequireSeal(issues), ErrState) {
				t.Fatal("有 ERROR 问题项时未拒绝封存")
			}
		})
	}
}

// 合规多根触发器每次只选一个确定入口，不接受任意覆盖。
func TestSelectTriggerSingleEntrypoint(t *testing.T) {
	graph := validBoundary()
	for _, tt := range []struct {
		name, chosen, want string
		multi              bool
		failing            bool
	}{
		{"单入口", "", "n1", false, false},
		{"多入口取其一", "n1", "n1", true, false},
		{"未登记的入口", "other", "", true, true},
		{"多入口未指定", "", "", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := graph
			if tt.multi {
				g.Triggers = append(g.Triggers, Trigger{NodeID: "n2"})
			}
			got, err := SelectTrigger(g, tt.chosen)
			if (err != nil) != tt.failing || got != tt.want {
				t.Fatalf("入口选择不符：got %q %v", got, err)
			}
		})
	}
	t.Run("无入口", func(t *testing.T) {
		if _, err := SelectTrigger(GraphBoundary{}, ""); !errors.Is(err, ErrInput) {
			t.Fatal("无触发入口不应给出运行入口")
		}
	})
}
