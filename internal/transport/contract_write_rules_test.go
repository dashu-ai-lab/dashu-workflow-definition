package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const contractSaveDSL = `{"schema_version":"1.0","workflow_id":"` + testID + `",` +
	`"inputs":{},"outputs":{},"policy":{},"nodes":[],"edges":[]}`

var (
	contractSaveBodyA = `{"dsl":` + contractSaveDSL + `,"layout":{}}`
	contractSaveBodyB = `{"dsl":` + contractSaveDSL +
		`,"layout":{"viewport":{"x":1,"y":1,"zoom":1}}}`
	contractWriteReplay = application.Replay{Status: 200,
		Data: json.RawMessage(`{"revision":"1"}`), ETag: `"1-d"`,
		Location: defs + "/" + testID + "/draft"}
)

// contractWriteStore 用注入式 Fake 复现事务内「原键核对 → 新写 ETag」顺序。
type contractWriteStore struct {
	application.Repository
	events                 []string
	draft                  domain.Draft
	replay                 application.Replay
	digest                 string
	hit, unknown, trustHit bool
	updates                int
}

func (s *contractWriteStore) Transact(_ context.Context, k application.WriteKey,
	fn func(application.Tx) (application.Replay, error)) (application.Replay, error) {
	s.events = append(s.events, orderReplay)
	if s.hit {
		if !s.trustHit && s.digest != k.Digest {
			return application.Replay{}, domain.ErrReplay
		}
		return s.replay, nil
	}
	if s.unknown {
		// 模拟提交已成功但响应丢失：只保留原键、原摘要与原回执。
		s.unknown, s.hit, s.digest, s.replay = false, true, k.Digest, contractWriteReplay
		return application.Replay{}, domain.ErrUnavailable
	}
	out, err := fn(contractWriteTx{store: s})
	if err != nil {
		return application.Replay{}, err
	}
	s.hit, s.digest, s.replay = true, k.Digest, out
	return out, nil
}

type contractWriteTx struct {
	application.Tx
	store *contractWriteStore
}

func (tx contractWriteTx) Draft(context.Context, domain.Scope, string) (domain.Draft, error) {
	tx.store.events = append(tx.store.events, orderETag)
	return tx.store.draft, nil
}

func (tx contractWriteTx) UpdateDraft(context.Context, domain.Scope, string, domain.Draft) error {
	tx.store.updates++
	return nil
}

func (tx contractWriteTx) Record(context.Context, application.WriteKey, domain.Receipt,
	application.Replay, *application.Intent) error {
	return nil
}

type contractWriteAuth struct {
	events   *[]string
	decision error
}

func (*contractWriteAuth) Authenticate(context.Context, string) (application.Caller, error) {
	return application.Caller{Scope: domain.Scope{Tenant: "tenant", Environment: "env"}, Ref: "bff"}, nil
}

func (a *contractWriteAuth) Authorize(context.Context, application.Caller, string, application.Target) error {
	*a.events = append(*a.events, orderAuthorize)
	return a.decision
}

func contractWriteDraft() domain.Draft {
	return domain.Draft{Summary: domain.Summary{ID: testID, Status: "ACTIVE"},
		DSL: json.RawMessage(contractSaveDSL), Layout: json.RawMessage(`{}`),
		Revision: 1, Digest: "d"}
}

func contractWriteHandler(store *contractWriteStore, decision error) Handler {
	return Handler{Service: application.Service{
		Store: store, Auth: &contractWriteAuth{events: &store.events, decision: decision},
		Now: func() time.Time { return time.Unix(0, 0) }, ID: staticID,
	}}
}

func contractSaveRequest(h Handler, key, tag, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("PUT", defs+"/"+testID+"/draft", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer valid")
	r.Header.Set("Content-Type", jsonContentType)
	r.Header.Set("Idempotency-Key", key)
	r.Header.Set("If-Match", tag)
	w := httptest.NewRecorder()
	h.New().ServeHTTP(w, r)
	return w
}

func TestContractWriteOrder(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		decision               error
		hit, unknown, trustHit bool
		events                 []string
		status, code, updates  int
	}{
		{"新写顺序", nil, false, false, false,
			[]string{orderAuthorize, orderReplay, orderETag}, 200, 0, 1},
		{"原键重放", nil, true, false, true,
			[]string{orderAuthorize, orderReplay}, 200, 0, 0},
		{"先验权失败", domain.ErrAuthUnavailable, false, false, false,
			[]string{orderAuthorize}, 503, 503002, 0},
		{"结果未知", nil, false, true, false,
			[]string{orderAuthorize, orderReplay}, 503, 503003, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &contractWriteStore{draft: contractWriteDraft(), hit: tt.hit, unknown: tt.unknown,
				trustHit: tt.trustHit, replay: contractWriteReplay}
			h := contractWriteHandler(store, tt.decision)
			w := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
			contractEnvelopeShape(t, w, tt.status, tt.code, tt.code != 0)
			if !reflect.DeepEqual(store.events, tt.events) || store.updates != tt.updates {
				t.Fatalf("写顺序或修订推进错误：%+v updates=%d", store.events, store.updates)
			}
		})
	}
}

func TestContractReplaySameKeyAndConflict(t *testing.T) {
	for _, tt := range []struct {
		name, second string
		code         int
	}{
		{"同键同参原回执", contractSaveBodyA, 0},
		{"同键异参冲突", contractSaveBodyB, 409002},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &contractWriteStore{draft: contractWriteDraft()}
			h := contractWriteHandler(store, nil)
			first := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
			contractEnvelopeShape(t, first, 200, 0, false)
			second := contractSaveRequest(h, "k", `"1-d"`, tt.second)
			if tt.code == 0 {
				contractEnvelopeShape(t, second, 200, 0, false)
				if second.Body.String() != first.Body.String() ||
					second.Header().Get("ETag") != first.Header().Get("ETag") {
					t.Fatal("同键同参未返回原状态、正文与业务响应头")
				}
			} else {
				contractEnvelopeShape(t, second, 409, tt.code, true)
			}
			if store.updates != 1 || len(store.events) != 5 {
				t.Fatalf("重放重复推进修订：updates=%d events=%+v", store.updates, store.events)
			}
		})
	}
}

func TestContractUnknownResultUsesOriginalKey(t *testing.T) {
	store := &contractWriteStore{draft: contractWriteDraft(), unknown: true}
	h := contractWriteHandler(store, nil)
	first := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
	contractEnvelopeShape(t, first, 503, 503003, true)
	second := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
	contractEnvelopeShape(t, second, 200, 0, false)
	if store.updates != 0 || second.Header().Get("ETag") != `"1-d"` {
		t.Fatal("结果未知时换键重做或重复推进修订")
	}
}

func TestContractKeyDomainIsolation(t *testing.T) {
	base := domain.Scope{Tenant: "tenant", Environment: "env"}
	want := contractKeyDomain(base, "employee", "bff-service", keyKindSave)
	for _, tt := range []struct {
		name                    string
		scope                   domain.Scope
		employee, service, kind string
		same                    bool
	}{
		{"换令牌与重启不改键域", base, "employee", "bff-service", keyKindSave, true},
		{"不同员工同键隔离", base, "other-employee", "bff-service", keyKindSave, false},
		{"不同代理服务隔离", base, "employee", "other-service", keyKindSave, false},
		{"不同操作类型隔离", base, "employee", "bff-service", keyKindSeal, false},
		{"不同租户隔离", domain.Scope{Tenant: "other", Environment: "env"},
			"employee", "bff-service", keyKindSave, false},
		{"不同环境隔离", domain.Scope{Tenant: "tenant", Environment: "other"},
			"employee", "bff-service", keyKindSave, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := contractKeyDomain(tt.scope, tt.employee, tt.service, tt.kind)
			if (got == want) != tt.same {
				t.Fatal("幂等键域未按稳定主体与操作类型分域")
			}
		})
	}
	typ := reflect.TypeOf(application.WriteKey{})
	for _, name := range []string{"Token", "TraceParent", "XRequestID", "Session", "Instance"} {
		t.Run(name, func(t *testing.T) {
			if _, ok := typ.FieldByName(name); ok {
				t.Fatal("令牌、追踪头或实例标识进入了键域")
			}
		})
	}
	if contractRequestDigest(def, `"1-d"`, contractSaveBodyA) ==
		contractRequestDigest(def, `"1-d"`, contractSaveBodyB) {
		t.Fatal("规范化摘要未覆盖正文差异")
	}
}

func TestContractTagBindingAndHeaders(t *testing.T) {
	for _, tt := range []struct {
		name, kind, operation string
		allowed               bool
	}{
		{"保存用草稿标签", tagKindDraft, "replaceWorkflowDraft", true},
		{"封存用草稿标签", tagKindDraft, "createWorkflowVersion", true},
		{"迁入用草稿标签", tagKindDraft, "transferWorkflowToSharedSpace", true},
		{"工作流归档用草稿标签", tagKindDraft, "archiveWorkflowDefinition", true},
		{"空间变更用空间标签", tagKindSpace, "updateWorkflowSpace", true},
		{"成员变更用空间标签", tagKindSpace, "updateWorkflowSpaceMemberRole", true},
		{"空间标签不得写草稿", tagKindSpace, "createWorkflowVersion", false},
		{"草稿标签不得写空间", tagKindDraft, "updateWorkflowSpace", false},
		{"未登记操作不给标签", tagKindDraft, "listWorkflowSpaces", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if contractTagKind(tt.operation) == "" &&
				(tt.operation != "listWorkflowSpaces") {
				t.Fatal("标签清单漏登记")
			}
			if contractTagAllowed(tt.kind, tt.operation) != tt.allowed {
				t.Fatal("标签跨类型或对象复用未被拒绝")
			}
		})
	}
	base := contractTagBinding(tagKindDraft, testID, "1")
	for _, tt := range []struct {
		name, kind, id, revision string
		same                     bool
	}{
		{"同类型同对象同修订", tagKindDraft, testID, "1", true},
		{"跨类型", tagKindSpace, testID, "1", false},
		{"跨对象 ID", tagKindDraft, "other", "1", false},
		{"修订推进", tagKindDraft, testID, "2", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if (contractTagBinding(tt.kind, tt.id, tt.revision) == base) != tt.same {
				t.Fatal("强标签未绑定资源类型、对象 ID 与当前修订")
			}
		})
	}
}

func TestContractConditionalHeaderClasses(t *testing.T) {
	for _, tt := range []struct {
		name, key, tag string
		extra          []string
		code           int
	}{
		{"缺幂等键", "", `"1-d"`, nil, 400002},
		{"缺 If-Match", "k", "", nil, 400003 - 1},
		{"弱标签", "k", `W/"1-d"`, nil, 400003},
		{"通配符", "k", `*`, nil, 400003},
		{"标签列表", "k", `"1-d", "2-d"`, nil, 400003},
		{"重复标签", "k", `"1-d"`, []string{`"1-d"`}, 400003},
		{"格式合法", "k", `"1-d"`, nil, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("PUT", defs+"/"+testID+"/draft", nil)
			if tt.key != "" {
				r.Header.Set("Idempotency-Key", tt.key)
			}
			if tt.tag != "" {
				r.Header.Add("If-Match", tt.tag)
			}
			for _, v := range tt.extra {
				r.Header.Add("If-Match", v)
			}
			_, tag, err := commandHeaders(r, true)
			if tt.code != 0 {
				w := httptest.NewRecorder()
				writeError(w, err)
				contractEnvelopeShape(t, w, contractStatusFromCode(tt.code), tt.code, true)
				return
			}
			if err != nil || tag != `"1-d"` {
				t.Fatal("合法强标签不应被拒绝")
			}
		})
	}
	t.Run("格式正确但不匹配", func(t *testing.T) {
		if err := contractWriteDraft().Match(`"2-d"`); err != domain.ErrCondition {
			t.Fatal("标签不匹配应返回 412001 而非静默覆盖")
		}
	})
}

func TestContractStrictDecodeAndQuery(t *testing.T) {
	for _, tt := range []struct {
		name, raw string
		code      int
	}{
		{"合法写入", contractSaveBodyA, 0},
		{"未知字段", `{"dsl":{},"layout":{},"tenant_id":"t"}`, 400001},
		{"重复键", `{"dsl":{},"layout":{},"layout":{}}`, 400001},
		{"显式 null", `{"dsl":{},"layout":null}`, 400001},
		{"非法 JSON", `{`, 400001},
		{"尾随 JSON", `{"dsl":{},"layout":{}} {}`, 400001},
		{"缺必填字段", `{"dsl":{}}`, 400002},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := fields[application.Save]([]byte(tt.raw))
			if tt.code == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			w := httptest.NewRecorder()
			writeError(w, err)
			contractEnvelopeShape(t, w, contractStatusFromCode(tt.code), tt.code, true)
		})
	}
	for _, tt := range []struct {
		name, query string
		limit       int
		code        int
	}{
		{"默认 limit", "", contractDefaultLimit, 0},
		{"上限内", "?limit=100", contractMaxLimit, 0},
		{"超上限", "?limit=101", 0, 400003},
		{"零值", "?limit=0", 0, 400003},
		{"非规范整数", "?limit=050", 0, 400003},
		{"重复参数", "?limit=1&limit=2", 0, 400003},
		{"未列参数", "?tenant_id=t", 0, 400003},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", defs+tt.query, nil)
			_, limit, err := page(r, "owner_ref", "status")
			if tt.code != 0 {
				if err != errParam {
					t.Fatalf("未列查询参数或非法 limit 未按 400003 拒绝：%v", err)
				}
				return
			}
			if err != nil || limit != tt.limit {
				t.Fatalf("limit 默认 50／上限 100 不符：%d %v", limit, err)
			}
		})
	}
}

func TestContractOldKeyReplayIgnoresTagAdvance(t *testing.T) {
	advanced := contractWriteDraft()
	advanced.Revision, advanced.Digest = 2, "e"
	store := &contractWriteStore{draft: contractWriteDraft(),
		replay: contractWriteReplay, digest: ""}
	// 先由同键同参数写入登记摘要，再推进他人标签，旧键仍先验权再返回原回执。
	h := contractWriteHandler(store, nil)
	first := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
	store.draft = advanced
	w := contractSaveRequest(h, "k", `"1-d"`, contractSaveBodyA)
	contractEnvelopeShape(t, w, 200, 0, false)
	if store.updates != 1 || w.Header().Get("ETag") != first.Header().Get("ETag") ||
		w.Body.String() != first.Body.String() {
		t.Fatal("标签推进后旧键被改写为 412001 或回放他人回执")
	}
	if fmt.Sprint(store.events) != fmt.Sprint([]string{
		orderAuthorize, orderReplay, orderETag, orderAuthorize, orderReplay}) {
		t.Fatalf("旧键重放未遵守先验权→原键顺序：%+v", store.events)
	}
}
