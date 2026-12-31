package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

var resourceTestTime = time.Date(2026, time.December, 22, 12, 0, 0, 0, time.UTC)

func testResourceGraph(actions ...string) domain.Graph {
	g := domain.Graph{ID: "workflow-1"}
	for _, action := range actions {
		n := domain.Node{Type: "mcp_tool"}
		n.Resource = &struct {
			ID      string `json:"resource_id"`
			Version string `json:"version"`
			Action  string `json:"action"`
		}{ID: "resource-1", Version: "version-1", Action: action}
		g.Nodes = append(g.Nodes, n)
	}
	return g
}

func testResourceCaller() Caller {
	return Caller{Ref: "bff:employee-1", Scope: domain.Scope{Tenant: "tenant", Environment: "test"}}
}

func goodResourceEvidence(c ResourceCheck) ResourceEvidence {
	target := c.Target
	return ResourceEvidence{Check: c, Decision: ResourceAllowed, Active: true, Sealed: true,
		PolicyRevision: "revision-1", ValidUntil: resourceTestTime.Add(time.Minute),
		Dependency: domain.Dependency{Resource: target.Resource, Version: target.Version,
			Action: target.Action, Interface: "sha256:" + strings.Repeat("a", 64)}}
}

func fixedResourceTime() time.Time { return resourceTestTime }

func TestResourceEvidenceBinding(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ResourceEvidence)
		want   error
	}{
		{"完整证据", nil, nil},
		{"错租户", func(e *ResourceEvidence) { e.Check.Scope.Tenant = "other" }, domain.ErrUnavailable},
		{"错环境", func(e *ResourceEvidence) { e.Check.Scope.Environment = "prod" }, domain.ErrUnavailable},
		{"错原员工", func(e *ResourceEvidence) { e.Check.Caller = "bff:other" }, domain.ErrUnavailable},
		{"错工作流", func(e *ResourceEvidence) { e.Check.Workflow = "other" }, domain.ErrUnavailable},
		{"调试证据不能用于正式模式", func(e *ResourceEvidence) { e.Check.Mode = "DEBUG" }, domain.ErrUnavailable},
		{"错资源类型", func(e *ResourceEvidence) { e.Check.Target.Kind = "OTHER" }, domain.ErrUnavailable},
		{"错版本", func(e *ResourceEvidence) { e.Dependency.Version = "other" }, domain.ErrUnavailable},
		{"错动作", func(e *ResourceEvidence) { e.Dependency.Action = "write" }, domain.ErrUnavailable},
		{"未封存", func(e *ResourceEvidence) { e.Sealed = false }, domain.ErrUnavailable},
		{"资源非活动", func(e *ResourceEvidence) { e.Active = false }, domain.ErrUnavailable},
		{"缺接口摘要", func(e *ResourceEvidence) { e.Dependency.Interface = "" }, domain.ErrUnavailable},
		{"错误摘要", func(e *ResourceEvidence) { e.Dependency.Interface = "bad" }, domain.ErrUnavailable},
		{"过期", func(e *ResourceEvidence) { e.ValidUntil = resourceTestTime }, domain.ErrUnavailable},
		{"缺策略修订", func(e *ResourceEvidence) { e.PolicyRevision = "" }, domain.ErrUnavailable},
		{"明确拒绝", func(e *ResourceEvidence) { e.Decision = ResourceDenied }, domain.ErrDenied},
		{"事实未知", func(e *ResourceEvidence) { e.Decision = ResourceUndetermined }, domain.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(_ context.Context, check ResourceCheck) (ResourceEvidence, error) {
				e := goodResourceEvidence(check)
				if tc.change != nil {
					tc.change(&e)
				}
				return e, nil
			}
			manifest, err := CheckResourceManifest(context.Background(), testResourceCaller(), "RELEASE",
				testResourceGraph("read"), read, fixedResourceTime)
			if !errors.Is(err, tc.want) || (err == nil && len(manifest) != 1) || (err != nil && manifest != nil) {
				t.Fatalf("清单 %v，错误 %v，预期错误 %v", manifest, err, tc.want)
			}
		})
	}
}

func TestResourceManifestNoPartialAllow(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"合并同引用并排序", nil},
		{"后项撤权", domain.ErrDenied},
		{"前项在组合期间过期", domain.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock, calls := resourceTestTime, 0
			read := func(_ context.Context, check ResourceCheck) (ResourceEvidence, error) {
				calls++
				e := goodResourceEvidence(check)
				if calls == 2 && tc.want == domain.ErrDenied {
					e.Decision = ResourceDenied
				}
				if calls == 2 && tc.want == domain.ErrUnavailable {
					clock = resourceTestTime.Add(time.Minute)
					e.ValidUntil = clock.Add(time.Minute)
				}
				return e, nil
			}
			manifest, err := CheckResourceManifest(context.Background(), testResourceCaller(), "DEBUG",
				testResourceGraph("z-read", "z-read", "a-read"), read, func() time.Time { return clock })
			if !errors.Is(err, tc.want) || calls != 2 {
				t.Fatalf("清单 %v，调用 %d，错误 %v", manifest, calls, err)
			}
			if err != nil && manifest != nil || err == nil &&
				(len(manifest) != 2 || manifest[0].Action != "a-read" || manifest[1].Action != "z-read") {
				t.Fatalf("清单未完整排序或泄露部分许可: %v", manifest)
			}
		})
	}
}

func TestResourceManifestDependencyFailure(t *testing.T) {
	for _, name := range []string{"权威报错", "取消后迟到的许可"} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			read := func(_ context.Context, check ResourceCheck) (ResourceEvidence, error) {
				if name == "权威报错" {
					return goodResourceEvidence(check), errors.New("authority down")
				}
				cancel()
				return goodResourceEvidence(check), nil
			}
			manifest, err := CheckResourceManifest(ctx, testResourceCaller(), "DEBUG",
				testResourceGraph("read"), read, fixedResourceTime)
			if !errors.Is(err, domain.ErrUnavailable) || manifest != nil {
				t.Fatalf("清单 %v，错误 %v", manifest, err)
			}
		})
	}
}

func TestResourceManifestGate(t *testing.T) {
	c, empty, node := testResourceCaller(), testResourceGraph(), testResourceGraph("read")
	engine := c
	engine.Engine = true
	for _, tc := range []struct {
		name   string
		caller Caller
		graph  domain.Graph
		want   error
	}{
		{"基础图不依赖资源权威", c, empty, nil},
		{"缺资源权威", c, node, domain.ErrUnavailable},
		{"Engine 身份不走设计态证据", engine, node, domain.ErrDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest, err := CheckResourceManifest(context.Background(), tc.caller, "DEBUG", tc.graph, nil, fixedResourceTime)
			if !errors.Is(err, tc.want) || (err == nil && (manifest == nil || len(manifest) != 0)) {
				t.Fatalf("清单 %v，错误 %v，预期 %v", manifest, err, tc.want)
			}
		})
	}
}
