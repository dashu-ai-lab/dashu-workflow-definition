package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const testID = "12345678-1234-4123-8123-123456789abc"

// 只验证入口：任何请求走到仓储就应失败，确保负例不触发业务副作用。
type rejectAuthority struct {
	trace application.Trace
}

func (a *rejectAuthority) Authenticate(ctx context.Context, token string) (application.Caller, error) {
	a.trace = application.TraceFrom(ctx)
	switch token {
	case "unavailable":
		return application.Caller{}, domain.ErrAuthUnavailable
	case "valid":
		return application.Caller{Scope: domain.Scope{Tenant: "t", Environment: "e"}, Ref: "bff"}, nil
	default:
		return application.Caller{}, domain.ErrUnauthenticated
	}
}

func (*rejectAuthority) Authorize(context.Context, application.Caller, string, application.Target) error {
	return domain.ErrDenied
}

func TestHTTPRejections(t *testing.T) {
	b := application.Base
	p := b + "/" + testID
	version := p + "/versions/" + testID
	for _, tt := range []struct {
		name, method, path, token, key, tag, payload string
		status, code                                 int
	}{
		{"missing auth", "GET", b, "", "", "", "", 401, 401001},
		{"authority unavailable", "GET", b, "unavailable", "", "", "", 503, 503002},
		{"path format", "GET", b + "/not-uuid", "valid", "", "", "", 400, 400003},
		{"unknown query", "GET", p + "?tenant_id=t", "valid", "", "", "", 400, 400003},
		{"duplicate filter", "GET", b + "?limit=1&limit=2", "valid", "", "", "", 400, 400003},
		{"invalid status", "GET", b + "?status=OTHER", "valid", "", "", "", 400, 400003},
		{"missing create key", "POST", b, "valid", "", "", `{}`, 400, 400002},
		{"unknown create field", "POST", b, "valid", "k", "",
			`{"name":"n","owner_ref":"o","initial_dsl":{},"tenant_id":"t"}`, 400, 400001},
		{"missing create name", "POST", b, "valid", "k", "", `{}`, 400, 400002},
		{"missing save match", "PUT", p + "/draft", "valid", "k", "", `{}`, 400, 400002},
		{"weak tag", "PUT", p + "/draft", "valid", "k", `W/"a"`, `{}`, 400, 400003},
		{"null layout", "PUT", p + "/draft", "valid", "k", `"a"`, `{"dsl":{},"layout":null}`, 400, 400001},
		{"validation forbids key", "POST", p + "/validations", "valid", "k", "", `{}`, 400, 400003},
		{"missing revision", "POST", p + "/validations", "valid", "", "", `{"mode":"DEBUG"}`, 400, 400002},
		{"missing seal purpose", "POST", p + "/versions", "valid", "k", `"a"`, `{"revision":"1"}`, 400, 400002},
		{"invalid purpose filter", "GET", p + "/versions?purpose=RUN", "valid", "", "", "", 400, 400003},
		{"version body", "GET", version, "valid", "", "", `{}`, 400, 400003},
		{"missing publication key", "POST", version + "/publications", "valid", "", "", `{}`, 400, 400002},
		{"missing publication target", "POST", version + "/publications", "valid", "k", "",
			`{"reason":"r"}`, 400, 400002},
		{"operation query", "GET", application.Operations + "/" + testID + "?x=y",
			"valid", "", "", "", 400, 400003},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler{Service: application.Service{Auth: &rejectAuthority{}, ID: staticID}}
			r := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.payload))
			r.Header.Set("Content-Type", "application/json")
			if tt.token != "" {
				r.Header.Set("Authorization", "Bearer "+tt.token)
			}
			if tt.key != "" {
				r.Header.Set("Idempotency-Key", tt.key)
			}
			if tt.tag != "" {
				r.Header.Set("If-Match", tt.tag)
			}
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			assertError(t, w, tt.status, tt.code)
		})
	}
}

func staticID() (string, error) { return testID, nil }

func assertError(t *testing.T, w *httptest.ResponseRecorder, status, code int) {
	t.Helper()
	var e struct {
		Code int             `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	if w.Code != status || e.Code != code || string(e.Data) != "null" {
		t.Fatalf("want %d/%d, got %d: %s", status, code, w.Code, w.Body.String())
	}
	if w.Header().Get("X-Request-ID") != testID || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing common response headers")
	}
}

func TestTraceAtAuthority(t *testing.T) {
	const trace = "11111111111111111111111111111111"
	for _, tt := range []struct{ name, parent, want string }{
		{"valid parent", "00-" + trace + "-2222222222222222-01", "00-" + trace + "-1234567812344123-01"},
		{"zero trace", "00-00000000000000000000000000000000-2222222222222222-01",
			"00-12345678123441238123123456789abc-1234567812344123-00"},
		{"absent", "", "00-12345678123441238123123456789abc-1234567812344123-00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := &rejectAuthority{}
			h := Handler{Service: application.Service{Auth: a, ID: staticID}}
			r := httptest.NewRequest(http.MethodGet, application.Base, nil)
			r.Header.Set("Authorization", "Bearer unavailable")
			r.Header.Set("traceparent", tt.parent)
			r.Header.Set("tracestate", "vendor=unapproved")
			r.Header.Add("X-Request-ID", "first")
			r.Header.Add("X-Request-ID", "second")
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			assertError(t, w, 503, 503002)
			if a.trace.Parent != tt.want || a.trace.State != "" || a.trace.RequestID != testID {
				t.Fatalf("unexpected trace: %+v", a.trace)
			}
		})
	}
}
