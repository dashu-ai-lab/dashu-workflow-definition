package bootstrap_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	_ "github.com/jackc/pgx/v5/stdlib"
)

type authority struct{}

func (authority) Authenticate(_ context.Context, token string) (application.Caller, error) {
	switch token {
	case "bff", "other", "engine", "readonly":
		env := "dev"
		if token == "other" {
			env = "test"
		}
		return application.Caller{
			Scope: domain.Scope{Tenant: "org", Environment: env}, Ref: token, Engine: token == "engine",
		}, nil
	default:
		return application.Caller{}, domain.ErrUnauthenticated
	}
}
func (authority) Authorize(_ context.Context, c application.Caller, action string, t application.Target) error {
	if c.Ref == "readonly" && action != "read-definition" {
		return domain.ErrDenied
	}
	if c.Engine && (action != "read-engine-version" || t.Purpose != "DEBUG") {
		return domain.ErrDenied
	}
	return nil
}

// 测试权威只允许固定派发引用读取 DEBUG，不代表实际治理验权。
func (authority) AuthorizeEngineVersion(_ context.Context, c application.Caller, v domain.VersionSummary) error {
	if c.DispatchGrant != "test-dispatch" || v.Purpose != "DEBUG" {
		return domain.ErrDenied
	}
	return nil
}

func (authority) AuthorizeDebugVersion(_ context.Context, _ application.Caller, _ domain.VersionSummary) error {
	return domain.ErrDenied
}

func (authority) Check(_ context.Context, _ application.Caller, _ string, g domain.Graph) (
	[]domain.Issue, []domain.Dependency, domain.Compatibility, error) {
	return nil, nil, domain.Compatibility{Schema: g.Schema, Registry: "test-only", Major: "1"}, nil
}

type publisher struct {
	key     string
	lookups int
}

func (p *publisher) Submit(_ context.Context, c application.Claim) (application.Handoff, error) {
	p.key = c.Intent.Key
	return application.Handoff{}, context.DeadlineExceeded
}
func (p *publisher) Lookup(_ context.Context, c application.Claim) (application.Handoff, error) {
	p.lookups++
	if p.key != c.Intent.Key {
		return application.Handoff{}, domain.ErrReplay
	}
	return application.Handoff{State: "CONFIRMED", Ref: "authority-operation"}, nil
}

const b = application.Base
const initial = `{"schema_version":"1.0","inputs":{},"outputs":{},"policy":{},"nodes":[` +
	`{"id":"start","type":"start","node_version":"1"},{"id":"end","type":"end","node_version":"1"}],` +
	`"edges":[{"source":"start","target":"end"}]}`

func call(h http.Handler, method, path, token, key, tag, payload string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(payload))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if token == "engine" && strings.Contains(path, "/versions/") {
		r.Header.Set("X-Workflow-Dispatch-Grant", "test-dispatch")
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	if tag != "" {
		r.Header.Set("If-Match", tag)
	}
	if payload != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	r.Header.Set("X-Request-ID", "test-request")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d want %d: %s", w.Code, want, w.Body.String())
	}
}
func data[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out struct {
		Data T `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Data
}
func testDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("WORKFLOW_DEFINITION_TEST_DSN")
	if dsn == "" {
		t.Skip("WORKFLOW_DEFINITION_TEST_DSN not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var database string
	if err = db.QueryRow(`SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal(err)
	}
	if database != "dashu_workflow_definition_test" {
		t.Fatal("requires isolated test database")
	}
	// 测试允许重复运行，只在专用测试库的事务数据上做明确清理。
	_, err = db.Exec(`TRUNCATE workflow_definition.definition_operation, workflow_definition.workflow_version,
 workflow_definition.workflow_definition`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestHTTPPostgres(t *testing.T) {
	db := testDB(t)
	pub := &publisher{}
	rt, err := bootstrap.New(db, authority{}, authority{}, pub, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	body := `{"name":" 测试流程 ","owner_ref":"team","initial_dsl":` + initial + `}`
	w := call(rt.Handler, "POST", b, "bff", "create-1", "", body)
	status(t, w, 201)
	original := data[struct {
		Draft domain.Draft `json:"draft"`
	}](t, w).Draft
	id, tag := original.ID, w.Header().Get("ETag")
	path := b + "/" + id
	t.Run("replay and cross-scope reads", func(t *testing.T) {
		replay := call(rt.Handler, "POST", b, "bff", "create-1", "", body)
		status(t, replay, 201)
		if replay.Body.String() != w.Body.String() ||
			replay.Header().Get("Location") != w.Header().Get("Location") {
			t.Fatal("replay changed response")
		}
		for _, tt := range []struct {
			name, uri, user string
			status          int
		}{
			{"no token", path, "", 401},
			{"metadata", path, "readonly", 200},
			{"draft forbidden", path + "/draft", "readonly", 404},
			{"different environments", path, "other", 404},
			{"engine draft", path + "/draft", "engine", 404},
		} {
			t.Run(tt.name, func(t *testing.T) {
				status(t, call(rt.Handler, "GET", tt.uri, tt.user, "", "", ""), tt.status)
			})
		}
	})
	t.Run("concurrent saves and original result", func(t *testing.T) {
		testSaves(t, rt.Handler, path, tag, original.DSL)
	})
	t.Run("seal and recover publication", func(t *testing.T) { testRelease(t, rt, path, original.DSL, db, pub) })
}

func testSaves(t *testing.T, h http.Handler, path, tag string, dsl json.RawMessage) {
	t.Helper()
	payload := `{"dsl":` + string(dsl) + `,"layout":{"viewport":{"x":1e1,"y":0,"zoom":1.00}}}`
	var wg sync.WaitGroup
	var results [2]*httptest.ResponseRecorder
	keys := [2]string{"edit-a", "edit-b"}
	for i, k := range keys {
		wg.Add(1)
		go func(i int, k string) {
			defer wg.Done()
			results[i] = call(h, "PUT", path+"/draft", "bff", k, tag, payload)
		}(i, k)
	}
	wg.Wait()
	n := 0
	for i, out := range results {
		switch out.Code {
		case 200:
			n++
			r := call(h, "PUT", path+"/draft", "bff", keys[i], tag, payload)
			status(t, r, 200)
			if r.Body.String() != out.Body.String() || r.Header().Get("ETag") != out.Header().Get("ETag") {
				t.Fatal("changed replay")
			}
			r = call(h, "PUT", path+"/draft", "bff", keys[i], tag, strings.Replace(payload, "1e1", "11", 1))
			status(t, r, 409)
		case 412:
		default:
			t.Fatalf("unexpected concurrent output: %d %s", out.Code, out.Body.String())
		}
	}
	if n != 1 {
		t.Fatalf("writers succeeded: %d", n)
	}
}

func testRelease(t *testing.T, rt bootstrap.Runtime, path string, dsl json.RawMessage, db *sql.DB, pub *publisher) {
	t.Helper()
	h := rt.Handler
	w := call(h, "GET", path+"/draft", "bff", "", "", "")
	status(t, w, 200)
	tag := w.Header().Get("ETag")
	validated := call(h, "POST", path+"/validations", "bff", "", "", `{"revision":"2","mode":"RELEASE"}`)
	status(t, validated, 200)
	if !data[application.Validation](t, validated).Valid {
		t.Fatal("invalid graph")
	}
	for _, tt := range []struct {
		purpose string
		engine  int
		publish int
	}{
		{"DEBUG", 200, 409}, {"RELEASE_CANDIDATE", 404, 202},
	} {
		t.Run(tt.purpose, func(t *testing.T) {
			b := `{"revision":"2","purpose":"` + tt.purpose + `"}`
			sealed := call(h, "POST", path+"/versions", "bff", tt.purpose, tag, b)
			status(t, sealed, 201)
			replay := call(h, "POST", path+"/versions", "bff", tt.purpose, tag, b)
			status(t, replay, 201)
			if replay.Body.String() != sealed.Body.String() {
				t.Fatal("seal replay mismatch")
			}
			target := sealed.Header().Get("Location")
			version := call(h, "GET", target, "engine", "", "", "")
			status(t, version, tt.engine)
			if tt.engine == 200 {
				v := data[domain.Version](t, version)
				if v.Layout != nil || v.Digest != domain.Digest(dsl) {
					t.Fatal("version snapshot or engine layout incorrect")
				}
			}
			submitted := call(h, "POST", target+"/publications", "bff", "publish-"+tt.purpose, "",
				`{"reason":"受管发布","release_target_ref":"test-target"}`)
			status(t, submitted, tt.publish)
			if tt.publish == 202 {
				checkWorker(t, rt, db, submitted.Header().Get("Location"), pub)
			}
		})
	}
	status(t, call(h, "GET", path+"/versions?limit=1", "bff", "", "", ""), 200)
	status(t, call(h, "GET", b+"?limit=1", "bff", "", "", ""), 200)
}

func checkWorker(t *testing.T, rt bootstrap.Runtime, db *sql.DB, location string, pub *publisher) {
	t.Helper()
	scope := domain.Scope{Tenant: "org", Environment: "dev"}
	now := time.Now()
	rt.Publications.Now = func() time.Time { return now }
	if ok, err := rt.Publications.Process(context.Background(), scope); !ok || err != nil {
		t.Fatalf("submit: %v %v", ok, err)
	}
	pending := call(rt.Handler, "GET", location, "bff", "", "", "")
	status(t, pending, 200)
	if data[domain.Receipt](t, pending).State != "RECONCILING" {
		t.Fatal("timeout treated as terminal")
	}
	now = now.Add(time.Minute)
	if ok, err := rt.Publications.Process(context.Background(), scope); !ok || err != nil {
		t.Fatalf("lookup: %v %v", ok, err)
	}
	confirmed := call(rt.Handler, "GET", location, "bff", "", "", "")
	status(t, confirmed, 200)
	r := data[domain.Receipt](t, confirmed)
	if r.State != "CONFIRMED" || r.Downstream == nil || *r.Downstream != "authority-operation" || pub.lookups != 1 {
		t.Fatal("original downstream key not reconciled")
	}
}
