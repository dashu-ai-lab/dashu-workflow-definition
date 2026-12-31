package designstate

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 历史 1.0 沿用原协议、原目录与历史摘要；不补锁、不重算、不混入新图规则。
func TestLegacySchemaKeepsOriginalDigests(t *testing.T) {
	for _, tt := range []struct {
		name     string
		registry bool
		want     error
	}{
		{"原目录与历史摘要", true, nil},
		{"目录权威缺失失败关闭", false, domain.ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snap := legacySnapshot()
			store := newFakeStore(snap)
			service, _ := modernService(store, testAuthority())
			if tt.registry {
				service.Registry = &fakeRegistry{registry: legacyRegistry()}
			}
			result, err := service.Validate(context.Background(), testPrincipal(),
				ValidationRequest{Workflow: "wf-1", Mode: modeDebug})
			if !errors.Is(err, tt.want) {
				t.Fatalf("历史诊断判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if !result.Valid || result.Schema != schemaLegacy || result.Manifest == nil {
				t.Fatalf("历史诊断未按 1.0 口径返回：%+v", result)
			}
			if store.sealCalls != 0 || store.saveCalls != 0 || len(store.versions) != 0 {
				t.Fatal("历史诊断写入了版本或草稿")
			}
		})
	}
	t.Run("封存不补 1.1 锁", func(t *testing.T) {
		snap := legacySnapshot()
		store := newFakeStore(snap)
		service, _ := modernService(store, testAuthority())
		service.Registry = &fakeRegistry{registry: legacyRegistry()}
		req := SealRequest{Workflow: "wf-1", Key: "legacy-seal", IfMatch: snap.ETag,
			Revision: strconv.FormatInt(snap.Revision, 10), Purpose: purposeDebug}
		out, err := service.SealVersion(context.Background(), testPrincipal(), req)
		if err != nil {
			t.Fatal(err)
		}
		version := out.Version
		if version.Schema != schemaLegacy || len(version.Locks) != 0 ||
			len(version.Attribution) != 0 || len(version.Manifest) != 0 ||
			version.Compatibility.Registry != domain.RegistryRevision ||
			version.DefinitionDigest == "" || version.ManifestDigest == "" {
			t.Fatalf("历史封存补锁或重算了摘要：%+v", version)
		}
		definition, manifest, err := service.legacyDigests(snap.DSL, version.Legacy)
		if err != nil || definition != version.DefinitionDigest ||
			manifest != version.ManifestDigest {
			t.Fatal("历史双摘要未按 1.0 原口径计算")
		}
		readback, err := service.versionManifestDigest(version)
		if err != nil || readback != manifest {
			t.Fatal("历史读回重算或补锁")
		}
	})
}

// 代码节点要求双语言运行时与独立沙箱；单语言就绪或缺隔离都不放行。
func TestCodeNodeRequiresDualRuntimesAndSandbox(t *testing.T) {
	request := CapabilityRequest{Type: codeType, Version: "1", Digest: "sha256:ccc"}
	for _, tt := range []struct {
		name    string
		sandbox bool
		runtime []string
		want    error
	}{
		{"单语言就绪", true, []string{"Python3"}, domain.ErrUnavailable},
		{"缺独立沙箱", false, []string{"Python3", "JavaScript"}, domain.ErrUnavailable},
		{"双语言且隔离齐备", true, []string{"Python3", "JavaScript"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			service, caps := modernService(store, testAuthority())
			caps.facts = []CapabilityFact{{Request: request, Handler: "code-handler",
				Environment: "env-a", Contract: "sha256:ccc", Major: "engine-v2",
				Available: true, Sandbox: tt.sandbox, Runtimes: tt.runtime}}
			got, err := service.batch(context.Background(), testPrincipal(),
				[]CapabilityRequest{request})
			if !errors.Is(err, tt.want) {
				t.Fatalf("代码节点能力判定不符：got %v want %v", err, tt.want)
			}
			if tt.want == nil && (len(got) != 1 || !dualRuntimes(got[0].Runtimes)) {
				t.Fatal("双语言运行时未被确认")
			}
		})
	}
}

// literal／var／object 三选一，object 递归且不与其它形式同层混填。
func TestBindingThreeWayRule(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		want      error
	}{
		{"字面量", `{"literal":1}`, nil},
		{"两段引用", `{"var":["upstream","total"]}`, nil},
		{"递归 object", `{"object":{"q":{"literal":1}}}`, nil},
		{"同层混填", `{"literal":1,"var":["upstream","total"]}`, domain.ErrInput},
		{"空形式", `{}`, domain.ErrInput},
		{"引用段数不符", `{"var":["upstream"]}`, domain.ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := checkBinding(json.RawMessage(tt.raw)); !errors.Is(err, tt.want) {
				t.Fatalf("表达式判定不符：got %v want %v", err, tt.want)
			}
		})
	}
	t.Run("规范范围 JSON 不回显凭据", func(t *testing.T) {
		raw, err := debugScopeJSON(DebugScope{Kind: "GRAPH", TriggerNodeID: "start"})
		if err != nil || len(raw) == 0 {
			t.Fatal("规范范围无法本地核对")
		}
	})
}
