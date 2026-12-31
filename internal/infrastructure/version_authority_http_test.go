package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type versionCredentialsFunc func(context.Context, domain.Scope) (string, error)

func (f versionCredentialsFunc) ForVersionRead(ctx context.Context, scope domain.Scope) (string, error) {
	return f(ctx, scope)
}

func TestEngineVersionHTTP(t *testing.T) {
	now := time.Now().UTC()
	evidence := versionReadEvidence{
		Grant: "grant-A", Subject: "engine-A", Workflow: "workflow-A", Version: "version-A",
		Task: "task-A", Attempt: "attempt-A", Policy: "policy-A", Purpose: "DEBUG",
		Digest: "def-A", Manifest: "manifest-A", CheckedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	caller := application.Caller{Engine: true, Scope: domain.Scope{Tenant: "tenant-A", Environment: "dev"},
		Ref: evidence.Subject, DispatchGrant: evidence.Grant}
	v := domain.VersionSummary{Workflow: evidence.Workflow, ID: evidence.Version, Purpose: evidence.Purpose,
		Digest: evidence.Digest, ManifestDigest: evidence.Manifest}
	for _, tt := range []struct {
		name   string
		status int
		code   int
		change func(*versionReadEvidence)
		want   error
	}{
		{"绑定一致", 200, 0, nil, nil},
		{"版本错误", 200, 0, func(e *versionReadEvidence) { e.Version = "another" }, domain.ErrDenied},
		{"调用方错误", 200, 0, func(e *versionReadEvidence) { e.Subject = "another" }, domain.ErrDenied},
		{"定义摘要漂移", 200, 0, func(e *versionReadEvidence) { e.Digest = "another" }, domain.ErrDenied},
		{"清单摘要漂移", 200, 0, func(e *versionReadEvidence) { e.Manifest = "another" }, domain.ErrDenied},
		{"失效", 200, 0, func(e *versionReadEvidence) {
			e.ExpiresAt, e.CheckedAt = now, now.Add(-time.Minute)
		}, domain.ErrDenied},
		{"缺少当前尝试", 200, 0, func(e *versionReadEvidence) { e.Attempt = "" }, domain.ErrAuthUnavailable},
		{"旧允许证据", 200, 0, func(e *versionReadEvidence) {
			e.CheckedAt = now.Add(-time.Minute)
		}, domain.ErrAuthUnavailable},
		{"撤权", 403, 403001, nil, domain.ErrDenied},
		{"隐去对象", 404, 404001, nil, domain.ErrDenied},
		{"普通未找到", 404, 404002, nil, domain.ErrAuthUnavailable},
		{"治理权威故障", 503, 503003, nil, domain.ErrUnavailable},
		{"禁止重定向", 307, 0, nil, domain.ErrAuthUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			data := evidence
			if tt.change != nil {
				tt.change(&data)
			}
			input := versionReadInput{"VERSION_READ", caller.DispatchGrant, caller.Ref, v.Workflow, v.ID}
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveVersionEvidence(t, w, r, input, data, tt.status, tt.code)
			})
			upstream := httptest.NewTLSServer(h)
			defer upstream.Close()
			credentials := func(_ context.Context, got domain.Scope) (string, error) {
				if got != caller.Scope {
					return "", domain.ErrDenied
				}
				return "governance-test-only", nil
			}
			client, err := NewEngineVersionHTTP(upstream.URL, upstream.Client(),
				versionCredentialsFunc(credentials))
			if err != nil {
				t.Fatal(err)
			}
			client.now = func() time.Time { return now }
			err = client.AuthorizeEngineVersion(context.Background(), caller, v)
			if !errors.Is(err, tt.want) {
				t.Fatalf("授权结果 = %v；期望 %v", err, tt.want)
			}
		})
	}
}

func TestReleaseCandidateVersionRead(t *testing.T) {
	now := time.Now().UTC()
	caller := application.Caller{Engine: true, Ref: "engine-A", DispatchGrant: "grant-A",
		Scope: domain.Scope{Tenant: "tenant-A", Environment: "production-test"}}
	v := domain.VersionSummary{Workflow: "workflow-A", ID: "version-A", Purpose: "RELEASE_CANDIDATE",
		Digest: "def-A", ManifestDigest: "manifest-A"}
	for _, tc := range []struct {
		purpose string
		want    error
	}{
		{"RELEASE", nil}, {"RELEASE_CANDIDATE", domain.ErrDenied}, {"DEBUG", domain.ErrDenied},
	} {
		t.Run(tc.purpose, func(t *testing.T) {
			data := versionReadEvidence{
				Grant: caller.DispatchGrant, Subject: caller.Ref, Workflow: v.Workflow, Version: v.ID,
				Task: "task-A", Attempt: "attempt-A", Policy: "policy-A", Purpose: tc.purpose,
				Digest: v.Digest, Manifest: v.ManifestDigest,
				CheckedAt: now, ExpiresAt: now.Add(time.Minute),
			}
			input := versionReadInput{"VERSION_READ", caller.DispatchGrant, caller.Ref, v.Workflow, v.ID}
			h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveVersionEvidence(t, w, r, input, data, http.StatusOK, 0)
			})
			upstream := httptest.NewTLSServer(h)
			defer upstream.Close()
			credentials := versionCredentialsFunc(func(context.Context, domain.Scope) (string, error) {
				return "governance-test-only", nil
			})
			client, err := NewEngineVersionHTTP(upstream.URL, upstream.Client(), credentials)
			if err != nil {
				t.Fatal(err)
			}
			client.now = func() time.Time { return now }
			err = client.AuthorizeEngineVersion(context.Background(), caller, v)
			if !errors.Is(err, tc.want) {
				t.Fatalf("发布候选授权结果 = %v；期望 %v", err, tc.want)
			}
		})
	}
}

func serveVersionEvidence(t *testing.T, w http.ResponseWriter, r *http.Request, want versionReadInput,
	data versionReadEvidence, status, code int) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != versionAuthorityPath || r.URL.RawQuery != "" ||
		r.Header.Get("Authorization") != "Bearer governance-test-only" ||
		r.Header.Get("Idempotency-Key") != "" {
		t.Error("VERSION_READ 请求违反线规")
	}
	var got versionReadInput
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&got); err != nil || got != want {
		t.Errorf("VERSION_READ 请求绑定不符：%+v, %v", got, err)
	}
	if status == http.StatusTemporaryRedirect {
		http.Redirect(w, r, "/wrong-target", status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	envelope := map[string]any{"code": code, "message": "success", "data": nil}
	if status == http.StatusOK {
		envelope["data"] = data
	}
	if err := json.NewEncoder(w).Encode(envelope); err != nil {
		t.Error(err)
	}
}
