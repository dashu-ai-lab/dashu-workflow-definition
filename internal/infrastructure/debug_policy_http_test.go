package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type debugObjectCredentialFunc func(context.Context, string, domain.Scope, string, string, string) (string, error)

func (f debugObjectCredentialFunc) ForDebugObject(ctx context.Context, original string, s domain.Scope, e, w, v string) (string, error) {
	return f(ctx, original, s, e, w, v)
}

func TestDebugPolicyRequiresOriginalProof(t *testing.T) {
	proof := strings.Repeat("a", 43) + ".test." + strings.Repeat("b", 43)
	calls := 0
	c := debugObjectCredentialFunc(func(_ context.Context, got string, _ domain.Scope, _, _, _ string) (string, error) {
		calls++
		return got, nil // 模拟错误装配将原委托直接作为下一跳凭据。
	})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("不得向权威透传原凭据") }))
	defer s.Close()
	a, err := NewDebugPolicyHTTP(s.URL, s.Client(), c)
	if err != nil {
		t.Fatal(err)
	}
	v := domain.VersionSummary{Workflow: "10000000-0000-4000-8000-000000000001", ID: "10000000-0000-4000-8000-000000000002", Purpose: "DEBUG",
		Digest: "sha256:" + strings.Repeat("a", 64), ManifestDigest: "sha256:" + strings.Repeat("b", 64)}
	for _, ctx := range []context.Context{context.Background(), application.WithDebugObjectProof(context.Background(), proof)} {
		if err := a.AuthorizeDebugRead(ctx, domain.Scope{Tenant: "tenant", Environment: "test"}, "employee", v); !errors.Is(err, domain.ErrAuthUnavailable) {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal("缺原委托时不得调用签发权威")
	}
}

func TestDebugObjectIdentityExchangeWire(t *testing.T) {
	const wID = "10000000-0000-4000-8000-000000000001"
	const vID = "10000000-0000-4000-8000-000000000002"
	original := strings.Repeat("a", 43) + ".test." + strings.Repeat("b", 43)
	derived := strings.Repeat("c", 43) + ".test." + strings.Repeat("d", 43)
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"success", 200, `{"code":0,"message":"success","data":{"credential":"` + derived + `"}}`, nil},
		{"revoked", 403, `{"code":403001,"message":"denied","data":null}`, domain.ErrDenied},
		{"unchanged", 200, `{"code":0,"message":"success","data":{"credential":"` + original + `"}}`, domain.ErrAuthUnavailable},
		{"redirect", 307, ``, domain.ErrAuthUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]string
				if r.Method != "POST" || r.URL.Path != debugObjectIdentityIssuePath || r.Header.Get("Authorization") != "" ||
					json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 4 || body["audience"] != debugObjectIdentityAudience ||
					body["workflow_id"] != wID || body["version_id"] != vID || body["credential"] != original {
					t.Error("交换请求不符合专用线规")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Location", "/must-not-follow")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer s.Close()
			a, err := NewDebugObjectIdentityHTTP(s.URL, s.Client())
			if err != nil {
				t.Fatal(err)
			}
			got, err := a.ForDebugObject(context.Background(), original, domain.Scope{Tenant: "tenant", Environment: "test"}, "employee", wID, vID)
			if !errors.Is(err, tc.want) || (tc.want == nil && got != derived) || (tc.want != nil && got != "") {
				t.Fatalf("交换结果不符合预期: %v", err)
			}
		})
	}
}

func TestDebugPolicyHTTP(t *testing.T) {
	now := time.Now().UTC()
	scope := domain.Scope{Tenant: "tenant", Environment: "test"}
	v := domain.VersionSummary{Workflow: "10000000-0000-4000-8000-000000000001", ID: "10000000-0000-4000-8000-000000000002", Purpose: "DEBUG",
		Digest: "sha256:" + strings.Repeat("a", 64), ManifestDigest: "sha256:" + strings.Repeat("b", 64)}
	in := debugObjectInput{debugObjectAction, v.Workflow, v.ID, v.Digest, v.ManifestDigest}
	for _, tc := range []struct {
		name         string
		change       func(*debugObjectEvidence)
		status, code int
		want         error
	}{
		{"确切许可", nil, 200, 0, nil},
		{"错租户", func(e *debugObjectEvidence) { e.Tenant = "other" }, 200, 0, domain.ErrDenied},
		{"错环境", func(e *debugObjectEvidence) { e.Environment = "other" }, 200, 0, domain.ErrDenied},
		{"错员工", func(e *debugObjectEvidence) { e.Employee = "other" }, 200, 0, domain.ErrDenied},
		{"错版本", func(e *debugObjectEvidence) { e.Version = e.Workflow }, 200, 0, domain.ErrDenied},
		{"错动作", func(e *debugObjectEvidence) { e.Action = "VERSION_READ" }, 200, 0, domain.ErrDenied},
		{"错定义摘要", func(e *debugObjectEvidence) { e.Definition = e.Manifest }, 200, 0, domain.ErrDenied},
		{"错清单摘要", func(e *debugObjectEvidence) { e.Manifest = e.Definition }, 200, 0, domain.ErrDenied},
		{"无策略修订", func(e *debugObjectEvidence) { e.Policy = "" }, 200, 0, domain.ErrAuthUnavailable},
		{"旧允许证据", func(e *debugObjectEvidence) { e.CheckedAt = now.Add(-time.Minute) }, 200, 0, domain.ErrAuthUnavailable},
		{"过期", func(e *debugObjectEvidence) { e.ExpiresAt = now }, 200, 0, domain.ErrAuthUnavailable},
		{"超期", func(e *debugObjectEvidence) { e.ExpiresAt = now.Add(time.Minute) }, 200, 0, domain.ErrAuthUnavailable},
		{"撤权", nil, 403, 403001, domain.ErrDenied},
		{"普通404", nil, 404, 404001, domain.ErrAuthUnavailable},
		{"权威不可用", nil, 503, 503003, domain.ErrAuthUnavailable},
		{"禁止重定向", nil, 307, 0, domain.ErrAuthUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := debugObjectEvidence{debugObjectInput: in, Tenant: scope.Tenant, Environment: scope.Environment, Employee: "employee",
				Policy: "policy-1", CheckedAt: now, ExpiresAt: now.Add(20 * time.Second)}
			if tc.change != nil {
				tc.change(&e)
			}
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != debugObjectPath || r.Header.Get("Authorization") != "Bearer test-only" ||
					r.Header.Get("X-Task-Delegation") != "" || r.Header.Get("Idempotency-Key") != "" {
					t.Error("wrong request")
				}
				var got debugObjectInput
				d := json.NewDecoder(r.Body)
				d.DisallowUnknownFields()
				if err := d.Decode(&got); err != nil || got != in {
					t.Errorf("bad target %+v %v", got, err)
				}
				if tc.status == 307 {
					http.Redirect(w, r, "/wrong", 307)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				box := map[string]any{"code": tc.code, "message": "success", "data": nil}
				if tc.status == 200 {
					box["data"] = e
				}
				if err := json.NewEncoder(w).Encode(box); err != nil {
					t.Error(err)
				}
			}))
			defer s.Close()
			original := strings.Repeat("a", 43) + ".test." + strings.Repeat("b", 43)
			c := debugObjectCredentialFunc(func(_ context.Context, proof string, got domain.Scope, employee, w, vID string) (string, error) {
				if proof != original || got != scope || employee != "employee" || w != v.Workflow || vID != v.ID {
					t.Fatal("credential binding mismatch")
				}
				return "test-only", nil
			})
			client, err := NewDebugPolicyHTTP(s.URL, s.Client(), c)
			if err != nil {
				t.Fatal(err)
			}
			client.now = func() time.Time { return now }
			ctx := application.WithDebugObjectProof(context.Background(), original)
			if err := client.AuthorizeDebugRead(ctx, scope, "employee", v); !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
		})
	}
}
