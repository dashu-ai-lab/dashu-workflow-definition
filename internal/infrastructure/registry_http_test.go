package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type draftPolicyFunc func(context.Context, domain.Scope, string, string, application.Target) error

func (f draftPolicyFunc) AuthorizeDraft(ctx context.Context, scope domain.Scope, employee, action string, target application.Target) error {
	return f(ctx, scope, employee, action, target)
}

func TestDraftIdentitySeparatesPolicyFromSession(t *testing.T) {
	const audience = "workflow-definition-management"
	const bearer = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	token := bearer + ".payload." + bearer
	var calls atomic.Int32
	var response atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var q map[string]string
		if json.NewDecoder(r.Body).Decode(&q) != nil || r.Method != http.MethodPost || r.URL.Path != draftVerificationPath ||
			len(q) != 4 || q["audience"] != audience || q["service_token"] != bearer || q["delegation"] != "payload."+bearer {
			t.Error("wrong verification request")
		}
		w.Header().Set("Content-Type", "application/json")
		switch response.Load() {
		case 1:
			w.WriteHeader(401)
			_, _ = fmt.Fprint(w, `{"code":401001,"message":"invalid","data":null}`)
		case 2:
			_, _ = fmt.Fprint(w, `{"code":0,"message":"success","data":{"audience":"workflow-definition-management","operation":"listWorkflowDefinitions","tenant_id":"tenant","employee_id":"employee","environment_ref":"test"}}`)
		default:
			_, _ = fmt.Fprintf(w, `{"code":0,"message":"success","data":{"audience":"workflow-definition-management","operation":%q,"tenant_id":"tenant","employee_id":"employee","environment_ref":"test"}}`, q["operation"])
		}
	}))
	defer s.Close()
	count := 0
	p := draftPolicyFunc(func(_ context.Context, scope domain.Scope, employee, action string, target application.Target) error {
		count++
		if scope.Tenant != "tenant" || scope.Environment != "test" || employee != "employee" || target.Workflow != "workflow" {
			t.Fatal("policy did not receive verified scope and concrete object")
		}
		switch action {
		case "read-draft":
			return nil
		case "save":
			return domain.ErrDenied
		default:
			return errors.New("policy unavailable")
		}
	})
	a := &DraftIdentity{endpoint: s.URL + draftVerificationPath, client: s.Client(), policy: p}
	ctx := application.WithDraftOperation(context.Background(), "getWorkflowDraft")
	if _, err := a.Authenticate(context.Background(), token); !errors.Is(err, domain.ErrUnauthenticated) || calls.Load() != 0 {
		t.Fatal("unsupported routes must fail before verification", err)
	}
	c, err := a.Authenticate(ctx, token)
	if err != nil || c.Ref != "control-plane-api:employee" || c.Engine || count != 0 {
		t.Fatal("authentication must not imply permissions", c, err)
	}
	target := application.Target{Workflow: "workflow"}
	if err = a.Authorize(ctx, c, "read-draft", target); err != nil {
		t.Fatal(err)
	}
	if err = a.Authorize(ctx, c, "save", target); !errors.Is(err, domain.ErrDenied) || count != 1 {
		t.Fatal("read delegation must never authorize a save", err)
	}
	saveCtx := application.WithDraftOperation(context.Background(), "replaceWorkflowDraft")
	writer, err := a.Authenticate(saveCtx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Authorize(saveCtx, writer, "save", target); !errors.Is(err, domain.ErrDenied) || count != 2 {
		t.Fatal("a valid write delegation still requires a grant", err)
	}
	listCtx := application.WithDraftOperation(context.Background(), "listWorkflowDefinitions")
	lister, err := a.Authenticate(listCtx, token)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Authorize(listCtx, lister, "read-definition", target); !errors.Is(err, domain.ErrAuthUnavailable) {
		t.Fatal("policy outage must not return cached access", err)
	}
	response.Store(1)
	if _, err = a.Authenticate(ctx, token); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatal(err)
	}
	response.Store(2)
	if _, err = a.Authenticate(ctx, token); !errors.Is(err, domain.ErrAuthUnavailable) {
		t.Fatal(err)
	}
}

type testCredential struct {
	failure error
	calls   int
}

func (c *testCredential) ForCapabilities(_ context.Context, caller application.Caller) (string, error) {
	c.calls++
	if caller.Ref != "bff" || caller.Scope.Environment != "dev" {
		return "", domain.ErrDenied
	}
	return "test-token", c.failure
}

func registryCaller() application.Caller {
	return application.Caller{Ref: "bff", Scope: domain.Scope{Tenant: "org", Environment: "dev"}}
}

const startEntry = `{"type":"start","node_version":"1",` +
	`"config_schema":{"type":"object","additionalProperties":false},` +
	`"input_ports":[],"output_ports":[""],"supported_resource_kinds":[],"availability":"AVAILABLE"}`
const endEntry = `{"type":"end","node_version":"1","config_schema":{"type":"object","additionalProperties":false,` +
	`"properties":{"outputs":{"type":"object"}}},"input_ports":[""],"output_ports":[],` +
	`"supported_resource_kinds":[],"availability":"AVAILABLE"}`

func registryResponse(revision, items, cursor string) string {
	return fmt.Sprintf(`{"code":0,"message":"success",`+
		`"data":{"registry_revision":%q,"items":[%s],"next_cursor":%s},`+
		`"optional_new_field":true}`, revision, items, cursor)
}

func TestRegistryHTTPPagination(t *testing.T) {
	const parent = "00-11111111111111111111111111111111-2222222222222222-01"
	const cursor = "a+b/?&"
	traces := make(chan string, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != capabilitiesPath || r.URL.Query().Get("limit") != "100" ||
			r.Header.Get("Authorization") != "Bearer test-token" ||
			r.Header.Get("X-Request-ID") != "incoming" {
			t.Error("incorrect wire request")
		}
		traces <- r.Header.Get("traceparent")
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = fmt.Fprint(w, registryResponse(domain.RegistryRevision, startEntry, `"`+cursor+`"`))
		case cursor:
			_, _ = fmt.Fprint(w, registryResponse(domain.RegistryRevision, endEntry, `null`))
		default:
			t.Error("cursor not safely encoded")
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	credentials := &testCredential{}
	client, err := NewRegistryHTTP(server.URL, server.Client(), credentials)
	if err != nil {
		t.Fatal(err)
	}
	ctx := application.WithTrace(context.Background(), application.Trace{RequestID: "incoming", Parent: parent})
	r, err := client.Read(ctx, registryCaller())
	if err != nil || len(r.Items) != 2 || r.Revision != domain.RegistryRevision || credentials.calls != 1 {
		t.Fatalf("invalid registry: %v", err)
	}
	a, b := <-traces, <-traces
	if a == b || a == parent || b == parent ||
		!strings.HasPrefix(a, parent[:36]) || !strings.HasPrefix(b, parent[:36]) ||
		!strings.HasSuffix(a, "-01") || !strings.HasSuffix(b, "-01") {
		t.Fatal("each outbound page must use a new span on the incoming trace")
	}
	// 使用实际 HTTP 读回的目录校验基础图，而非用测试 Authority 直接回填 valid=true。
	v := application.RegistryValidator{Reader: client}
	var graph domain.Graph
	raw := `{"schema_version":"1.0","workflow_id":"w","inputs":{},"outputs":{},"policy":{},` +
		`"nodes":[{"id":"s","type":"start","node_version":"1"},{"id":"e","type":"end","node_version":"1"}],` +
		`"edges":[{"source":"s","target":"e"}]}`
	if err = domain.Decode([]byte(raw), &graph); err != nil {
		t.Fatal(err)
	}
	issues, deps, compat, err := v.Check(ctx, registryCaller(), "DEBUG", graph)
	if err != nil || len(issues) != 0 || len(deps) != 0 || compat.Registry != r.Revision || compat.Major != "1" {
		t.Fatalf("registry validation failed: %v %v", issues, err)
	}
}

func TestRegistryHTTPFailure(t *testing.T) {
	for _, tt := range []struct {
		name          string
		first, second string
		status        int
		want          error
	}{
		{
			"revision drift", registryResponse("r1", startEntry, `"next"`),
			registryResponse("r2", endEntry, `null`), 200, domain.ErrUnavailable,
		},
		{
			"duplicate", registryResponse("r1", startEntry, `"next"`),
			registryResponse("r1", startEntry, `null`), 200, domain.ErrUnavailable,
		},
		{
			"cursor loop", registryResponse("r1", startEntry, `"next"`),
			registryResponse("r1", endEntry, `"next"`), 200, domain.ErrUnavailable,
		},
		{
			"missing cursor", `{"code":0,"message":"success","data":{"registry_revision":"r1","items":[]}}`,
			"", 200, domain.ErrUnavailable,
		},
		{
			"unknown status",
			registryResponse("r1", strings.Replace(startEntry, "AVAILABLE", "MAYBE", 1), `null`),
			"", 200, domain.ErrUnavailable,
		},
		{"large body", strings.Repeat("x", registryBodyLimit+1), "", 200, domain.ErrUnavailable},
		{"authority refused", "", "", 403, domain.ErrAuthUnavailable},
		{"unavailable", "", "", 503, domain.ErrUnavailable},
		{"redirect refused", "", "", 302, domain.ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) { testRegistryFailure(t, tt.first, tt.second, tt.status, tt.want) })
	}
}

func testRegistryFailure(t *testing.T, first, second string, status int, want error) {
	t.Helper()
	var redirected atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != capabilitiesPath {
			redirected.Store(true)
			w.WriteHeader(200)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if status == 302 {
			w.Header().Set("Location", "/redirected")
		}
		w.WriteHeader(status)
		if r.URL.Query().Get("cursor") == "" {
			_, _ = fmt.Fprint(w, first)
		} else {
			_, _ = fmt.Fprint(w, second)
		}
	}))
	defer server.Close()
	client, err := NewRegistryHTTP(server.URL, server.Client(), &testCredential{})
	if err != nil {
		t.Fatal(err)
	}
	r, err := client.Read(context.Background(), registryCaller())
	if !errors.Is(err, want) || len(r.Items) != 0 || redirected.Load() {
		t.Fatalf("failed-open: %v", err)
	}
}

func TestRegistryEndpoint(t *testing.T) {
	for _, tt := range []struct {
		name, base string
		valid      bool
	}{
		{"fixed tls", "https://engine.internal:443", true},
		{"plain HTTP", "http://engine.internal", false},
		{"credentials in address", "https://u:p@engine.internal", false},
		{"arbitrary path", "https://engine.internal/other", false},
		{"query in address", "https://engine.internal?target=other", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewRegistryHTTP(tt.base, http.DefaultClient, &testCredential{})
			if (err == nil) != tt.valid {
				t.Fatalf("bad endpoint decision: %v", err)
			}
		})
	}
}
