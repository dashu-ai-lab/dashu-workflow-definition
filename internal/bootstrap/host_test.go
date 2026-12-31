package bootstrap_test

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/bootstrap"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// confirmingPublisher 仅用于隔离真库的宿主测试，证明后台循环实际领取；不模拟企业发布生效。
type confirmingPublisher struct{ submitted chan string }

func (p confirmingPublisher) Submit(_ context.Context, c application.Claim) (application.Handoff, error) {
	p.submitted <- c.Intent.Key
	return application.Handoff{State: "CONFIRMED", Ref: "handoff-test"}, nil
}
func (p confirmingPublisher) Lookup(context.Context, application.Claim) (application.Handoff, error) {
	return application.Handoff{}, domain.ErrUnavailable
}

func TestHostRuntimeRole(t *testing.T) {
	admin := testDB(t)
	role := os.Getenv("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE")
	if role == "" {
		t.Skip("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE not set")
	}
	cfg, err := pgx.ParseConfig(os.Getenv("WORKFLOW_DEFINITION_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["role"] = role
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	pub := confirmingPublisher{submitted: make(chan string, 1)}
	for _, tt := range []struct {
		name    string
		runtime bool
		want    error
	}{
		{"migration owner rejected", false, domain.ErrUnavailable},
		{"least privilege role", true, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn := admin
			if tt.runtime {
				conn = db
			}
			rt, err := bootstrap.New(conn, authority{}, authority{}, pub, []byte(strings.Repeat("a", 32)))
			if err != nil {
				t.Fatal(err)
			}
			if err = rt.CheckReady(context.Background()); !errors.Is(err, tt.want) {
				t.Fatalf("readiness: %v", err)
			}
		})
	}
	rt, err := bootstrap.New(db, authority{}, authority{}, pub, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	option := bootstrap.HostOptions{Scopes: []domain.Scope{{Tenant: "org", Environment: "dev"}},
		Poll: 100 * time.Millisecond, Report: func(error) {}}
	go func() { done <- rt.Serve(ctx, listener, option) }()
	client := &http.Client{Timeout: 3 * time.Second}
	base := "http://" + listener.Addr().String()
	resp, err := client.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("host readiness %d", resp.StatusCode)
	}
	assertLivePublish(t, pub, client, base)
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("host shutdown did not complete")
	}
}

func TestHostRejectsPermissionDrift(t *testing.T) {
	admin := testDB(t)
	role := os.Getenv("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE")
	if role == "" {
		t.Skip("WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE not set")
	}
	cfg, err := pgx.ParseConfig(os.Getenv("WORKFLOW_DEFINITION_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["role"] = role
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	rt, err := bootstrap.New(db, authority{}, authority{}, &publisher{}, []byte(strings.Repeat("a", 32)))
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, want error) {
		t.Helper()
		if err := rt.CheckReady(context.Background()); !errors.Is(err, want) {
			t.Fatalf("readiness got %v, want %v", err, want)
		}
	}
	const definition = " ON workflow_definition.workflow_definition"
	const operation = " ON workflow_definition.definition_operation"
	const version = " ON workflow_definition.workflow_version"
	runtime := pgx.Identifier{role}.Sanitize()
	var owner string
	if err := admin.QueryRow(`SELECT current_user`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if role == owner {
		t.Fatal("requires a dedicated runtime role distinct from the migration owner")
	}
	owner = pgx.Identifier{owner}.Sanitize()
	const alterVersionOwner = "ALTER TABLE workflow_definition.workflow_version OWNER TO "
	for _, tt := range []struct{ name, change, restore string }{
		{"extra draft column", "GRANT UPDATE (owner_ref)" + definition,
			"REVOKE UPDATE (owner_ref)" + definition},
		{"extra receipt column", "GRANT UPDATE (receipt_json)" + operation,
			"REVOKE UPDATE (receipt_json)" + operation},
		{"sealed column", "GRANT UPDATE (purpose)" + version, "REVOKE UPDATE (purpose)" + version},
		{"table update", "GRANT UPDATE" + version, "REVOKE UPDATE" + version},
		{"table owner", alterVersionOwner + runtime,
			alterVersionOwner + owner + "; GRANT SELECT, INSERT" + version + " TO " + runtime},
		{"missing draft update", "REVOKE UPDATE (draft_revision)" + definition,
			"GRANT UPDATE (draft_revision)" + definition},
		{"schema owner", "ALTER SCHEMA workflow_definition OWNER TO " + runtime,
			"ALTER SCHEMA workflow_definition OWNER TO " + owner +
				"; GRANT USAGE ON SCHEMA workflow_definition TO " + runtime},
		{"row security bypass", "ALTER ROLE " + runtime + " BYPASSRLS",
			"ALTER ROLE " + runtime + " NOBYPASSRLS"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			change := permissionMutation(tt.change, runtime)
			restore := permissionMutation(tt.restore, runtime)
			if _, err := admin.Exec(change); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if _, err := admin.Exec(restore); err != nil {
					t.Errorf("restore test role grants: %v", err)
				}
			})
			check(t, domain.ErrUnavailable)
		})
		check(t, nil)
	}
}

// permissionMutation 为固定测试语句补上已转义的角色名，不改变测试库之外的角色。
func permissionMutation(stmt, role string) string {
	switch {
	case strings.HasPrefix(stmt, "GRANT "):
		return stmt + " TO " + role
	case strings.HasPrefix(stmt, "REVOKE "):
		return stmt + " FROM " + role
	default:
		return stmt
	}
}

func assertLivePublish(t *testing.T, pub confirmingPublisher, client *http.Client, base string) {
	t.Helper()
	// 业务请求通过真实回环 HTTP，而不是直接调用 bootstrap.Handler。
	body := `{"name":"宿主测试","owner_ref":"team","initial_dsl":` + initial + `}`
	w, err := makeRequest(client, "POST", base+b, "host-create", "", body)
	if err != nil {
		t.Fatal(err)
	}
	if w.StatusCode != 201 {
		w.Body.Close()
		t.Fatalf("create %d", w.StatusCode)
	}
	path := strings.TrimSuffix(w.Header.Get("Location"), "/draft")
	tag := w.Header.Get("ETag")
	w.Body.Close()
	w, err = makeRequest(client, "POST", base+path+"/versions", "host-seal", tag,
		`{"revision":"1","purpose":"RELEASE_CANDIDATE"}`)
	if err != nil {
		t.Fatal(err)
	}
	if w.StatusCode != 201 {
		w.Body.Close()
		t.Fatalf("seal %d", w.StatusCode)
	}
	path = w.Header.Get("Location")
	w.Body.Close()
	w, err = makeRequest(client, "POST", base+path+"/publications", "host-publish", "",
		`{"reason":"宿主验证","release_target_ref":"test-target"}`)
	if err != nil {
		t.Fatal(err)
	}
	if w.StatusCode != 202 {
		w.Body.Close()
		t.Fatalf("publish %d", w.StatusCode)
	}
	location := base + w.Header.Get("Location")
	w.Body.Close()
	select {
	case key := <-pub.submitted:
		if key == "" {
			t.Fatal("missing stable downstream key")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publication loop did not claim")
	}
	awaitReceipt(t, client, location)
}

// awaitReceipt 等待真实 SQL 提交完成；不把测试发布端的 Submit 返回等同于本域持久确认。
func awaitReceipt(t *testing.T, client *http.Client, location string) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		w, err := makeRequest(client, "GET", location, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Data domain.Receipt `json:"data"`
		}
		err = json.NewDecoder(w.Body).Decode(&out)
		w.Body.Close()
		if w.StatusCode != 200 || err != nil {
			t.Fatalf("receipt failed: %d %v", w.StatusCode, err)
		}
		if out.Data.State == "CONFIRMED" {
			if out.Data.Downstream == nil || *out.Data.Downstream != "handoff-test" {
				t.Fatal("wrong handoff reference")
			}
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("receipt not confirmed")
		case <-ticker.C:
		}
	}
}

func makeRequest(client *http.Client, method, path, key, tag, body string) (*http.Response, error) {
	r, err := http.NewRequest(method, path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Authorization", "Bearer bff")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", key)
	if tag != "" {
		r.Header.Set("If-Match", tag)
	}
	return client.Do(r)
}
