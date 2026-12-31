package transport

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// contractHeaderAuth 记录认证端实际看到的上下文事实，不修改仓内既有实现。
type contractHeaderAuth struct {
	caller   application.Caller
	trace    application.Trace
	identity application.RequestIdentity
	calls    int
}

func (a *contractHeaderAuth) Authenticate(ctx context.Context, token string) (application.Caller, error) {
	a.calls++
	a.trace, a.identity = application.TraceFrom(ctx), application.RequestIdentityFrom(ctx)
	if token != "valid" {
		return application.Caller{}, domain.ErrUnauthenticated
	}
	return a.caller, nil
}

func (*contractHeaderAuth) Authorize(context.Context, application.Caller, string, application.Target) error {
	return domain.ErrDenied
}

// contractEnvelopeShape 断言顶层恰为三字段，失败时 data 必须为 null。
func contractEnvelopeShape(t *testing.T, w *httptest.ResponseRecorder, status, code int, null bool) {
	t.Helper()
	var body map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 3 {
		t.Fatalf("信封字段不恰为三个：%s", w.Body.String())
	}
	for _, field := range contractEnvelopeFields {
		if _, ok := body[field]; !ok {
			t.Fatalf("缺少信封字段 %s", field)
		}
	}
	var got int
	if json.Unmarshal(body["code"], &got) != nil || got != code || w.Code != status {
		t.Fatalf("状态或码不符：%d/%d body=%s", w.Code, got, w.Body.String())
	}
	var message string
	if json.Unmarshal(body["message"], &message) != nil || message == "" {
		t.Fatal("缺少可安全展示的错误描述")
	}
	if null && string(body["data"]) != "null" {
		t.Fatal("失败响应 data 必须为 null")
	}
	if w.Header().Get("Content-Type") != jsonContentType {
		t.Fatal("响应媒体类型不符")
	}
}

func TestContractRegisteredErrorCodes(t *testing.T) {
	for _, tt := range []struct{ code, status int }{
		{codeInvalidRequest, 400}, {codeMissingParam, 400}, {codeInvalidParam, 400},
		{codeUnauthenticated, 401}, {codeExpired, 401}, {codeDenied, 403},
		{codeNotFound, 404}, {codeVersion, 404}, {codeState, 409},
		{codeReplay, 409}, {codeCondition, 412}, {codeInternal, 500},
		{codeAuthUnavailable, 503}, {codeUnavailable, 503},
	} {
		t.Run(fmt.Sprint(tt.code), func(t *testing.T) {
			if contractStatusFromCode(tt.code) != tt.status {
				t.Fatal("floor(code/1000) 与实际 HTTP 状态不符")
			}
			found := false
			for _, code := range contractRegisteredCodes {
				found = found || code == tt.code
			}
			if !found {
				t.Fatal("使用了未登记的六位码")
			}
		})
	}
	if len(contractRegisteredCodes) != len(registeredErrors)+2 {
		t.Fatal("14 个已登记码与码表＋兜底不一致")
	}
	declared := map[int]bool{}
	for _, e := range registeredErrors {
		declared[e.code] = true
	}
	for _, code := range contractRegisteredCodes {
		if !declared[code] && code != codeExpired && code != codeInternal {
			t.Fatalf("已登记码集合出现自行编号 %d", code)
		}
	}
}

func TestContractErrorEnvelope(t *testing.T) {
	for _, e := range registeredErrors {
		t.Run(fmt.Sprint(e.code), func(t *testing.T) {
			w := httptest.NewRecorder()
			writeError(w, e.err)
			contractEnvelopeShape(t, w, e.status, e.code, true)
			if contractStatusFromCode(e.code) != e.status || contractCodeOf(e.err) != e.code {
				t.Fatal("错误码与 HTTP 状态分档或哨兵选码不一致")
			}
			if e.status == 401 {
				if !contractChallengeValid(w.Header().Get(wwwAuthenticateHeader)) {
					t.Fatal("401 缺少合法 Bearer 挑战")
				}
			} else if w.Header().Get(wwwAuthenticateHeader) != "" {
				t.Fatal("非 401 不应下发挑战头")
			}
		})
	}
	t.Run("unknown error", func(t *testing.T) {
		w := httptest.NewRecorder()
		writeError(w, context.Canceled)
		contractEnvelopeShape(t, w, 500, codeInternal, true)
	})
	t.Run("success", func(t *testing.T) {
		w := httptest.NewRecorder()
		envelope(w, 200, contractSuccessCode, contractSuccessLabel, map[string]any{"items": []any{}})
		contractEnvelopeShape(t, w, 200, contractSuccessCode, false)
	})
}

func TestContractErrorClassSeparation(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code int
	}{
		{"授权权威不可用", domain.ErrAuthUnavailable, 503002},
		{"已认证但无权", domain.ErrDenied, 403001},
		{"缺条件头", errMissing, 400002},
		{"条件头格式非法", errParam, 400003},
		{"严格解码失败", domain.ErrInput, 400001},
		{"标签不匹配", domain.ErrCondition, 412001},
		{"同键异参", domain.ErrReplay, 409002},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if contractCodeOf(tt.err) != tt.code {
				t.Fatal("错误分档错误")
			}
			w := httptest.NewRecorder()
			writeError(w, tt.err)
			contractEnvelopeShape(t, w, contractStatusFromCode(tt.code), tt.code, true)
		})
	}
}

func TestContractCommonHeadersAndForgedIdentity(t *testing.T) {
	for _, tt := range []struct {
		name, method, path, token, payload string
		headers                            map[string]string
		status, code                       int
	}{
		{"缺凭据", "GET", defs, "", "", nil, 401, 401001},
		{"无效凭据", "GET", defs, "bad", "", nil, 401, 401001},
		{"伪造服务身份头", "GET", defs, "valid", "",
			map[string]string{"X-Service-Identity": "platform-maintenance",
				"X-Client-Cert-SHA256": "forged"}, 403, 403001},
		{"请求体身份字段", "POST", defs, "valid",
			`{"name":"n","owner_ref":"o","initial_dsl":{},"tenant_id":"t"}`,
			map[string]string{"Idempotency-Key": "k", "Content-Type": jsonContentType}, 400, 400001},
		{"未列查询参数", "GET", defs + "?tenant_id=t", "valid", "", nil, 400, 400003},
		{"非规范 UUID", "GET", defs + "/AAAAAAAA-0000-4000-8000-000000000001", "valid",
			"", nil, 400, 400003},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &contractHeaderAuth{caller: application.Caller{
				Scope: domain.Scope{Tenant: "tenant", Environment: "env"}, Ref: "bff"}}
			h := Handler{Service: application.Service{Auth: a, ID: staticID},
				CursorKey: []byte(strings.Repeat("k", 32))}
			r := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.payload))
			if tt.token != "" {
				r.Header.Set("Authorization", "Bearer "+tt.token)
			}
			for k, v := range tt.headers {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			contractEnvelopeShape(t, w, tt.status, tt.code, true)
			for _, name := range contractCommonHeaders {
				if w.Header().Get(name) == "" {
					t.Fatalf("缺少公共响应头 %s", name)
				}
			}
			if w.Header().Get("Cache-Control") != cacheControlNoStore {
				t.Fatal("所有读写必须默认 no-store")
			}
			if tt.status == 401 && !contractChallengeValid(w.Header().Get(wwwAuthenticateHeader)) {
				t.Fatal("401 两分支必带挑战头")
			}
			if a.calls == 1 && a.identity != (application.RequestIdentity{}) {
				t.Fatal("代理裸身份头被采信")
			}
			if a.calls == 1 && (a.caller.Scope.Tenant != "tenant" ||
				a.caller.Scope.Environment != "env") {
				t.Fatal("tenant_id／environment_ref 未由受信上下文决定")
			}
		})
	}
}

func TestContractRequestIDAndTraceRebuild(t *testing.T) {
	const traceID = "11111111111111111111111111111111"
	for _, tt := range []struct {
		name       string
		requestIDs []string
		parent     string
		wantID     string
		wantParent string
	}{
		{"伪造请求号", []string{"untrusted"}, "", "untrusted",
			"00-12345678123441238123123456789abc-1234567812344123-00"},
		{"重复请求号", []string{"first", "second"}, "", testID,
			"00-12345678123441238123123456789abc-1234567812344123-00"},
		{"无效请求号", []string{"bad id!"}, "", testID,
			"00-12345678123441238123123456789abc-1234567812344123-00"},
		{"无追踪父链", nil, "", testID,
			"00-12345678123441238123123456789abc-1234567812344123-00"},
		{"有效追踪父链", nil, "00-" + traceID + "-2222222222222222-01", testID,
			"00-" + traceID + "-1234567812344123-01"},
		{"无效追踪父链", nil, "00-" + traceID + "-short-01", testID,
			"00-12345678123441238123123456789abc-1234567812344123-00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &rejectAuthority{}
			h := Handler{Service: application.Service{Auth: a, ID: staticID}}
			r := httptest.NewRequest("GET", defs, nil)
			r.Header.Set("Authorization", "Bearer unavailable")
			r.Header.Set("tracestate", "vendor=unapproved")
			for _, id := range tt.requestIDs {
				r.Header.Add(requestIDHeader, id)
			}
			if tt.parent != "" {
				r.Header.Set(traceParentHeader, tt.parent)
			}
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			contractEnvelopeShape(t, w, 503, 503002, true)
			if w.Header().Get(requestIDHeader) != tt.wantID ||
				a.trace.RequestID != tt.wantID || a.trace.Parent != tt.wantParent ||
				a.trace.State != "" || w.Header().Get("Cache-Control") != cacheControlNoStore {
				t.Fatalf("请求号或追踪上下文未按要求重建：%+v", a.trace)
			}
		})
	}
}

func TestContractNoPlainTextError(t *testing.T) {
	files, err := fs.Glob(os.DirFS("."), "*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		t.Run(name, func(t *testing.T) {
			if strings.HasSuffix(name, "_test.go") {
				return
			}
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "http.Error(") {
				t.Fatal("传输层出现纯文本 http.Error")
			}
		})
	}
}
