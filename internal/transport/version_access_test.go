package transport

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 只实现测试需要的读取；其它仓储方法被意外调用即失败。
type versionStore struct {
	application.Repository
	purpose string
	reads   int
}

func (s *versionStore) Version(_ context.Context, scope domain.Scope, id, version string) (domain.Version, error) {
	s.reads++
	if scope.Tenant != "tenant" || scope.Environment != "env" || id != testID || version != testID {
		return domain.Version{}, domain.ErrVersion
	}
	return domain.Version{
		VersionSummary: domain.VersionSummary{Workflow: id, ID: version, Purpose: s.purpose,
			Digest: "definition-digest", ManifestDigest: "manifest-digest"},
		DSL: json.RawMessage(`{"nodes":[]}`), Layout: json.RawMessage(`{"nodes":{}}`),
		Manifest: []domain.Dependency{},
	}, nil
}

type versionAuth struct {
	decision error
	calls    int
}

func (*versionAuth) Authenticate(_ context.Context, token string) (application.Caller, error) {
	return application.Caller{Scope: domain.Scope{Tenant: "tenant", Environment: "env"}, Ref: token,
		Engine: token == "engine", Governance: token == "governance"}, nil
}

// 通用对象授权故意放行，确认跨域主体依然不能使用它读取草稿或回执。
func (*versionAuth) Authorize(context.Context, application.Caller, string, application.Target) error {
	return nil
}

func (a *versionAuth) AuthorizeEngineVersion(_ context.Context, c application.Caller, v domain.VersionSummary) error {
	a.calls++
	if c.Ref != "engine" || c.DispatchGrant != "grant" || v.Digest != "definition-digest" ||
		v.ManifestDigest != "manifest-digest" || v.ID != testID || v.Workflow != testID {
		return domain.ErrDenied
	}
	return a.decision
}

func (a *versionAuth) AuthorizeDebugVersion(_ context.Context, c application.Caller, v domain.VersionSummary) error {
	a.calls++
	if c.Ref != "governance" || v.Purpose != "DEBUG" || c.DispatchGrant != "" {
		return domain.ErrDenied
	}
	return a.decision
}

func TestCrossDomainVersionAccess(t *testing.T) {
	for _, tt := range []struct {
		name, token, purpose, suffix string
		grants                       []string
		decision                     error
		status, reads, calls         int
	}{
		{"engine", "engine", "DEBUG", "", []string{"grant"}, nil, 200, 1, 1},
		{"engine release", "engine", "RELEASE_CANDIDATE", "", []string{"grant"}, nil, 200, 1, 1},
		{"missing grant", "engine", "DEBUG", "", nil, nil, 400, 0, 0},
		{"duplicate grant", "engine", "DEBUG", "", []string{"grant", "grant"}, nil, 400, 0, 0},
		{"bad grant", "engine", "DEBUG", "", []string{"other"}, nil, 404, 1, 1},
		{"revoked", "engine", "DEBUG", "", []string{"grant"}, domain.ErrDenied, 404, 1, 1},
		{"authority down", "engine", "DEBUG", "", []string{"grant"}, domain.ErrAuthUnavailable, 503, 1, 1},
		{"debug projection", "governance", "DEBUG", "", nil, nil, 200, 1, 1},
		{"wrong purpose", "governance", "RELEASE_CANDIDATE", "", nil, nil, 404, 1, 0},
		{"debug revoked", "governance", "DEBUG", "", nil, domain.ErrDenied, 404, 1, 1},
		{"debug with grant", "governance", "DEBUG", "", []string{"grant"}, nil, 400, 0, 0},
		{"bff with grant", "bff", "DEBUG", "", []string{"grant"}, nil, 400, 0, 0},
		{"governance draft", "governance", "DEBUG", "/draft", nil, nil, 404, 0, 0},
		{"engine draft", "engine", "DEBUG", "/draft", nil, nil, 404, 0, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &versionStore{purpose: tt.purpose}
			auth := &versionAuth{decision: tt.decision}
			h := Handler{Service: application.Service{Store: store, Auth: auth, ID: staticID}}
			path := application.Base + "/" + testID
			if tt.suffix == "" {
				path += "/versions/" + testID
			} else {
				path += tt.suffix
			}
			r := httptest.NewRequest("GET", path, nil)
			r.Header.Set("Authorization", "Bearer "+tt.token)
			for _, grant := range tt.grants {
				r.Header.Add("X-Workflow-Dispatch-Grant", grant)
			}
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			if w.Code != tt.status || store.reads != tt.reads || auth.calls != tt.calls {
				t.Fatalf("status=%d reads=%d checks=%d body=%s",
					w.Code, store.reads, auth.calls, w.Body.String())
			}
			assertVersionProjection(t, w, tt.token)
		})
	}
}

// 包装普通认证端口时刻意隐藏专用版本验权方法，验证不能降级到通用许可。
type genericVersionAuth struct{ application.Authority }

func TestVersionAuthorityRequired(t *testing.T) {
	for _, token := range []string{"engine", "governance"} {
		t.Run(token, func(t *testing.T) {
			auth := genericVersionAuth{Authority: &versionAuth{}}
			store := &versionStore{purpose: "DEBUG"}
			h := Handler{Service: application.Service{Store: store, Auth: auth, ID: staticID}}
			r := httptest.NewRequest("GET", application.Base+"/"+testID+"/versions/"+testID, nil)
			r.Header.Set("Authorization", "Bearer "+token)
			if token == "engine" {
				r.Header.Set("X-Workflow-Dispatch-Grant", "grant")
			}
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			assertError(t, w, 503, 503002)
			if store.reads != 0 {
				t.Fatal("缺少专用权威时不应读仓储")
			}
		})
	}
}

func assertVersionProjection(t *testing.T, w *httptest.ResponseRecorder, token string) {
	t.Helper()
	var envelope struct {
		Data map[string]json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 {
		if envelope.Data != nil {
			t.Fatal("失败时泄露数据")
		}
		return
	}
	if envelope.Data["layout"] != nil {
		t.Fatal("泄露布局")
	}
	if token == "governance" {
		if len(envelope.Data) != 2 || envelope.Data["version"] == nil ||
			envelope.Data["dependency_manifest"] == nil {
			t.Fatal("调试投影字段不符")
		}
	} else if envelope.Data["dsl"] == nil {
		t.Fatal("引擎未收到执行定义")
	}
}
