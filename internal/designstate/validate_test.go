package designstate

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// mismatchedSnapshot 保留同一套能力事实，只让 DSL 工作流标识给出可定位的 ERROR 问题项。
func mismatchedSnapshot() Snapshot {
	snap := modernSnapshot()
	snap.DSL = json.RawMessage(strings.Replace(modernDSL, `"workflow_id":"wf-1"`,
		`"workflow_id":"other"`, 1))
	snap.Digest, _ = digest([]any{snap.DSL, snap.Layout})
	snap.ETag = snap.tag()
	return snap
}

func sealRequestFor(snap Snapshot) SealRequest {
	return SealRequest{Workflow: "wf-1", Key: "seal-key", IfMatch: snap.ETag,
		Revision: strconv.FormatInt(snap.Revision, 10), Purpose: purposeDebug}
}

// 校验只读：图问题返回 valid:false 且不落盘，依赖故障返回正式依赖错误。
func TestValidateReadOnlyResult(t *testing.T) {
	for _, tt := range []struct {
		name, revision, audience string
		badGraph                 bool
		capsErr, authFailure     error
		want                     error
		valid, issues            bool
	}{
		{name: "合法图的 valid:true", valid: true},
		{name: "未完成图 valid:false", badGraph: true, issues: true},
		{name: "能力回包失败关闭", capsErr: domain.ErrUnavailable, want: domain.ErrUnavailable},
		{name: "权威不可用失败关闭", authFailure: domain.ErrAuthUnavailable,
			want: domain.ErrAuthUnavailable},
		{name: "修订不匹配", revision: "999", want: domain.ErrState},
		{name: "受众不符", audience: audienceEngine, want: domain.ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snap := modernSnapshot()
			if tt.badGraph {
				snap = mismatchedSnapshot()
			}
			store := newFakeStore(snap)
			auth := testAuthority()
			auth.failure = tt.authFailure
			service, caps := modernService(store, auth)
			caps.err = tt.capsErr
			p := testPrincipal()
			if tt.audience != "" {
				p.Audience = tt.audience
			}
			result, err := service.Validate(context.Background(), p,
				ValidationRequest{Workflow: "wf-1", Revision: tt.revision, Mode: modeDebug})
			if !errors.Is(err, tt.want) {
				t.Fatalf("诊断失败语义不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				if result.Valid {
					t.Fatal("依赖或条件故障不得返回 valid:true")
				}
				return
			}
			if result.Valid != tt.valid || (len(result.Issues) != 0) != tt.issues ||
				result.Schema != schemaModern || result.Mode != modeDebug {
				t.Fatalf("只读诊断结果不符：%+v", result)
			}
			for _, item := range result.Issues {
				if item.Severity != "ERROR" || item.Path == "" || item.Message == "" {
					t.Fatalf("问题项缺少 severity/path/message：%+v", item)
				}
			}
			if store.sealCalls != 0 || store.saveCalls != 0 || store.versionRead != 0 ||
				len(store.versions) != 0 || len(store.replays) != 0 {
				t.Fatal("只读诊断写入了版本、草稿或回执")
			}
		})
	}
}

// 封存独立复核后原子写版本与回执；图错误、旧标签、竞态与缺证都失败关闭。
func TestSealVersionIndependentReview(t *testing.T) {
	for _, tt := range []struct {
		name    string
		setup   func(*fakeStore, *Service, *fakeCapabilities, *SealRequest)
		want    error
		success bool
	}{
		{name: "原子写版本与回执", success: true},
		{name: "图错误拒绝封存", setup: func(s *fakeStore, _ *Service, _ *fakeCapabilities,
			req *SealRequest) {
			s.draft = mismatchedSnapshot()
			req.IfMatch = s.draft.ETag
		}, want: domain.ErrState},
		{name: "旧标签拒绝封存", setup: func(_ *fakeStore, _ *Service, _ *fakeCapabilities,
			req *SealRequest) {
			req.IfMatch = `"1-other"`
		}, want: domain.ErrCondition},
		{name: "修订不符", setup: func(_ *fakeStore, _ *Service, _ *fakeCapabilities,
			req *SealRequest) {
			req.Revision = "2"
		}, want: domain.ErrState},
		{name: "能力回包不可用", setup: func(_ *fakeStore, _ *Service, c *fakeCapabilities,
			_ *SealRequest) {
			c.err = domain.ErrUnavailable
		}, want: domain.ErrUnavailable},
		{name: "提交竞态", setup: func(s *fakeStore, _ *Service, _ *fakeCapabilities,
			_ *SealRequest) {
			s.raceSeal = true
		}, want: domain.ErrCondition},
		{name: "企业类别未显式配置", setup: func(_ *fakeStore, _ *Service, _ *fakeCapabilities,
			req *SealRequest) {
			req.EnterpriseCategories = []string{"enterprise"}
		}, want: domain.ErrDenied},
		{name: "企业类别显式配置", setup: func(_ *fakeStore, svc *Service, _ *fakeCapabilities,
			req *SealRequest) {
			svc.ExplicitEnterpriseCategories = map[string]bool{"enterprise": true}
			req.EnterpriseCategories = []string{"enterprise"}
		}, success: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snap := modernSnapshot()
			store := newFakeStore(snap)
			service, caps := modernService(store, testAuthority())
			req := sealRequestFor(snap)
			if tt.setup != nil {
				tt.setup(store, &service, caps, &req)
			}
			out, err := service.SealVersion(context.Background(), testPrincipal(), req)
			if !errors.Is(err, tt.want) {
				t.Fatalf("封存失败语义不符：got %v want %v", err, tt.want)
			}
			if !tt.success {
				if store.sealCalls != 0 || len(store.versions) != 0 {
					t.Fatal("封存被拒仍产生版本或回执")
				}
				return
			}
			if out.Replay.Status != statusCreate || out.Replay.OperationID == "" ||
				store.sealCalls != 1 || len(store.versions) != 1 ||
				store.draft.Revision != snap.Revision || store.saveCalls != 0 {
				t.Fatal("封存未恰好原子写一次版本与回执或改动了草稿")
			}
			version := out.Version
			if version.DefinitionDigest == "" || version.ManifestDigest == "" ||
				len(version.Locks) != 2 || version.InputSchema["q"] != "VALUE" ||
				version.Schema != schemaModern || version.Purpose != purposeDebug {
				t.Fatalf("封存事实缺少规范 DSL、锁、归因或双摘要：%+v", version)
			}
			definition, err := service.definitionDigest(snap.DSL)
			if err != nil || definition != version.DefinitionDigest {
				t.Fatal("definition_digest 未按规范 DSL 计算或包含布局")
			}
			manifest, err := service.versionManifestDigest(version)
			if err != nil || manifest != version.ManifestDigest {
				t.Fatal("manifest_digest 未按锁、清单与归因计算")
			}
		})
	}
}

// 同键重放只返回原 201，不新增版本、不改变草稿状态。
func TestSealVersionSameKeyReplay(t *testing.T) {
	snap := modernSnapshot()
	store := newFakeStore(snap)
	service, _ := modernService(store, testAuthority())
	req := sealRequestFor(snap)
	first, err := service.SealVersion(context.Background(), testPrincipal(), req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.SealVersion(context.Background(), testPrincipal(), req)
	if err != nil || second.Replay.Status != first.Replay.Status ||
		second.Replay.OperationID != first.Replay.OperationID ||
		string(second.Replay.Body) != string(first.Replay.Body) {
		t.Fatalf("同键重放未返回原 201：%v %+v", err, second.Replay)
	}
	if store.sealCalls != 1 || len(store.versions) != 1 || store.draft.Revision != snap.Revision {
		t.Fatal("同键重放新增了版本或改动草稿状态")
	}
}

// 去重后依赖 100 项通过、101 项给出 ERROR 并拒绝封存。
func TestDependencyLimitRejectsSeal(t *testing.T) {
	for _, tt := range []struct {
		name  string
		count int
		fail  bool
	}{
		{"上限内", maxDependencies, false},
		{"超上限", maxDependencies + 1, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			items := make([]ManifestItem, 0, tt.count)
			for i := 0; i < tt.count; i++ {
				items = append(items, ManifestItem{DependencyKey: DependencyKey{
					Kind: kindResource, Resource: "r" + strconv.Itoa(i), Version: "1"}})
			}
			issues := dependencyLimitIssues(SealedManifest{Schema: schemaModern, Manifest: items})
			if (len(issues) != 0) != tt.fail || hasError(issues) != tt.fail {
				t.Fatalf("依赖上限问题项不符：%+v", issues)
			}
		})
	}
}

// 静态多库组合缺知识域资格证据时登记 GATE_PENDING 并失败关闭。
func TestStaticCombinationEvidenceGate(t *testing.T) {
	keys := []DependencyKey{
		{Kind: kindResource, Resource: "r1", Version: "1"},
		{Kind: kindResource, Resource: "r2", Version: "1"},
	}
	plan := Plan{Schema: schemaModern, Nodes: []PlanNode{{Type: knowledgeType, Keys: keys}}}
	for _, tt := range []struct {
		name      string
		knowledge *fakeKnowledge
		want      error
		notes     int
	}{
		{"缺组合资格证据", &fakeKnowledge{}, domain.ErrAuthUnavailable, 1},
		{"权威缺失", nil, domain.ErrAuthUnavailable, 1},
		{"资格证据齐备", &fakeKnowledge{fact: KnowledgeFact{Environment: "env-a",
			Eligible: true, Publisher: "knowledge", Expires: testNow.Add(time.Hour),
			Versions: keys}}, nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			service, _ := modernService(store, testAuthority())
			if tt.knowledge != nil {
				service.Knowledge = tt.knowledge
			} else {
				service.Knowledge = nil
			}
			ev := Evaluation{Plan: plan}
			err := service.confirmKnowledge(context.Background(), testPrincipal(), &ev)
			if !errors.Is(err, tt.want) || len(ev.GateNotes) != tt.notes {
				t.Fatalf("组合资格门禁不符：got %v notes=%+v", err, ev.GateNotes)
			}
			for _, note := range ev.GateNotes {
				if note.Category != "STATIC_MULTI_LIBRARY_COMBINATION" || note.Reason == "" {
					t.Fatalf("缺证项未按 GATE_PENDING 登记：%+v", note)
				}
			}
		})
	}
}
