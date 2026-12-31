package designstate

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 版本选择优先：已知确切版本不先列版本、不写草稿，诊断不作为封存凭据。
func TestSelectVersionPriority(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*fakeStore, Principal) Principal
		selection VersionSelection
		want      error
	}{
		{name: "确切版本直接读详情", selection: VersionSelection{Workflow: "wf-1", Version: "ver-1",
			Purpose: purposeDebug}},
		{name: "仅诊断无确切版本被拒", selection: VersionSelection{Workflow: "wf-1",
			Diagnostic: &ValidationResult{Valid: true}}, want: domain.ErrInput},
		{name: "环境不匹配被拒", mutate: func(s *fakeStore, _ Principal) Principal {
			v := s.versions["ver-1"]
			v.Environment = "env-b"
			s.versions["ver-1"] = v
			return testPrincipal()
		}, selection: VersionSelection{Workflow: "wf-1", Version: "ver-1"}, want: domain.ErrState},
		{name: "执行受众不得借用设计态读取", mutate: func(_ *fakeStore, _ Principal) Principal {
			p := testPrincipal()
			p.Audience = audienceEngine
			return p
		}, selection: VersionSelection{Workflow: "wf-1", Version: "ver-1"}, want: domain.ErrInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			auth := testAuthority()
			service, _ := modernService(store, auth)
			store.versions["ver-1"] = modernVersionRecord(service)
			p := testPrincipal()
			if tc.mutate != nil {
				p = tc.mutate(store, p)
			}
			v, err := service.SelectVersion(context.Background(), p, tc.selection)
			if !errors.Is(err, tc.want) {
				t.Fatalf("错误不符：got %v want %v", err, tc.want)
			}
			if tc.want != nil {
				return
			}
			if v.ID != "ver-1" || store.listCalls != 0 || store.saveCalls != 0 || store.sealCalls != 0 {
				t.Fatalf("版本选择触发了列版本或写入：%+v", store)
			}
		})
	}
}

// 200 valid:true 诊断不被复用为封存凭据；发布准备另按确切版本与现时授权核对。
func TestPrepareReleaseNotDiagnosticCredential(t *testing.T) {
	cases := []struct {
		name      string
		selection VersionSelection
		failure   error
		want      error
	}{
		{name: "只有 valid:true 诊断", selection: VersionSelection{Workflow: "wf-1",
			Diagnostic: &ValidationResult{Valid: true}}, want: domain.ErrInput},
		{name: "诊断加版本但权威未知", selection: VersionSelection{Workflow: "wf-1",
			Version: "ver-1", Diagnostic: &ValidationResult{Valid: true}},
			failure: domain.ErrAuthUnavailable, want: domain.ErrAuthUnavailable},
		{name: "诊断无效不影响按版本核对", selection: VersionSelection{Workflow: "wf-1",
			Version: "ver-1", Diagnostic: &ValidationResult{Valid: false}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			auth := testAuthority()
			auth.failure = tc.failure
			service, _ := modernService(store, auth)
			store.versions["ver-1"] = modernVersionRecord(service)
			v, err := service.PrepareRelease(context.Background(), testPrincipal(), tc.selection)
			if !errors.Is(err, tc.want) {
				t.Fatalf("错误不符：got %v want %v", err, tc.want)
			}
			if tc.want == nil && (v.ID != "ver-1" || store.listCalls != 0) {
				t.Fatalf("发布准备未走确切版本详情：%+v", v)
			}
			if tc.want != nil && auth.calls == 0 {
				t.Fatal("发布准备未做现时授权核对")
			}
		})
	}
}

// 固定编辑快照与强 If-Match：并发修改返回 412001 语义并保留本地改动。
func TestSaveDraftStrongIfMatch(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(*fakeStore)
		local    string
		want     error
		advanced bool
	}{
		{name: "无改动不推进修订", local: modernDSL},
		{name: "有改动按强标签保存", local: changedDSL(), advanced: true},
		{name: "并发推进后旧标签冲突", mutate: func(s *fakeStore) {
			s.draft.Revision++
			s.draft.ETag = s.draft.tag()
		}, local: changedDSL(), want: domain.ErrCondition},
		{name: "归档草稿保存被拒", mutate: func(s *fakeStore) {
			s.draft.Status = "ARCHIVED"
		}, local: changedDSL(), want: domain.ErrState},
		{name: "提交时竞态", mutate: func(s *fakeStore) {
			s.saveErr = domain.ErrCondition
		}, local: changedDSL(), want: domain.ErrCondition},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			if tc.mutate != nil {
				tc.mutate(store)
			}
			service, _ := modernService(store, testAuthority())
			base := modernSnapshot()
			req := SaveRequest{Workflow: "wf-1", Key: "save-key", IfMatch: base.ETag,
				Session: EditSession{Base: base, DSL: json.RawMessage(tc.local),
					Layout: json.RawMessage(`{}`)}}
			out, err := service.SaveDraft(context.Background(), testPrincipal(), req)
			want := tc.want
			if !errors.Is(err, want) {
				t.Fatalf("错误不符：got %v want %v", err, want)
			}
			if errors.Is(err, domain.ErrCondition) && len(out.LocalChanges) == 0 {
				t.Fatal("并发冲突未保留本地改动")
			}
			if tc.advanced && (store.saveCalls != 1 || store.draft.Revision != base.Revision+1) {
				t.Fatal("保存未恰好推进一次修订")
			}
			if store.sealCalls != 0 || len(store.versions) != 0 {
				t.Fatal("保存路径生成了版本")
			}
		})
	}
}

func changedDSL() string {
	return `{"workflow_id":"wf-1","schema_version":"1.1","mode":"CHATFLOW",` +
		`"triggers":[{"node_id":"start"}],"inputs":{},"outputs":{},"policy":{},` +
		`"nodes":[{"id":"start","type":"start","node_version":"1","contract_digest":"sha256:aaa"}],` +
		`"edges":[]}`
}

// 丢回执先验当前权限，再按有效原键同参查证，不重复推进修订或生成版本。
func TestRecoverSaveOriginalKey(t *testing.T) {
	cases := []struct {
		name    string
		hit     bool
		failure error
		params  string
		want    error
	}{
		{name: "原键同参命中原回执", hit: true, params: changedDSL()},
		{name: "同键异参不得回放", hit: true, params: modernDSL, want: domain.ErrUnavailable},
		{name: "查无记录显式待核对", params: changedDSL(), want: domain.ErrUnavailable},
		{name: "现时授权未知先被拒", failure: domain.ErrAuthUnavailable, hit: true,
			params: changedDSL(), want: domain.ErrAuthUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore(modernSnapshot())
			auth := testAuthority()
			service, _ := modernService(store, auth)
			base := modernSnapshot()
			req := SaveRequest{Workflow: "wf-1", Key: "save-key", IfMatch: base.ETag,
				Session: EditSession{Base: base, DSL: json.RawMessage(changedDSL()),
					Layout: json.RawMessage(`{}`)}}
			if tc.hit {
				out, err := service.SaveDraft(context.Background(), testPrincipal(), req)
				if err != nil || out.Replay.Status != statusOK {
					t.Fatalf("准备原回执失败：%v", err)
				}
			}
			// 权威不可用模拟的是恢复时刻，原回执准备阶段仍需健康权威。
			auth.failure = tc.failure
			revision := store.draft.Revision
			store.saveCalls = 0
			req.Session.DSL = json.RawMessage(tc.params)
			out, err := service.RecoverSave(context.Background(), testPrincipal(), req)
			if !errors.Is(err, tc.want) {
				t.Fatalf("错误不符：got %v want %v", err, tc.want)
			}
			if tc.want == nil && out.Replay.Status != statusOK {
				t.Fatal("未返回原保存回执")
			}
			if store.saveCalls != 0 || len(store.versions) != 0 || store.draft.Revision != revision {
				t.Fatal("恢复路径重复推进修订或生成版本")
			}
		})
	}
}
