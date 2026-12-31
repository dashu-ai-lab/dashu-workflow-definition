package infrastructure

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

type publicationCredentialsFake struct {
	actions []string
	fail    string
}

func (f *publicationCredentialsFake) ForPublication(_ context.Context, _ application.Claim, action string) (
	string, string, error) {
	f.actions = append(f.actions, action)
	if f.fail == action {
		return "", "", domain.ErrDenied
	}
	return "service-" + action, "employee-" + action, nil
}

func testPublicationClaim() application.Claim {
	version := "version-1"
	digest := "sha256:" + strings.Repeat("a", 64)
	return application.Claim{Scope: domain.Scope{Tenant: "tenant", Environment: "test"}, Caller: "bff:employee",
		Receipt: domain.Receipt{ID: "op-1", Workflow: "workflow-1", Version: &version, Kind: "PUBLISH"},
		Intent:  application.Intent{Target: "target-revision-1", Key: "op-1", Definition: digest, Manifest: digest}}
}

func publicationResponse(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": data})
}

func TestPublicationSubmitHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		confirmed    bool
		calls        int
	}{
		{"合法计划与受理", "", true, 2},
		{"解析回显错版本", "target", false, 1},
		{"提交重新签发失败", "credential", false, 1},
		{"批准不一致", "approval", false, 2},
		{"错操作地址", "location", false, 2},
		{"消费未知", "unknown", false, 2},
		{"拒绝重定向", "redirect", false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim := testPublicationClaim()
			calls := 0
			creds := &publicationCredentialsFake{}
			if tc.change == "credential" {
				creds.fail = "submit"
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || r.Method != "POST" {
					t.Errorf("invalid request method or body: %v", err)
				}
				if r.URL.Path == resolvePublicationPath {
					if r.Header.Get("Authorization") != "Bearer service-resolve" ||
						r.Header.Get("X-Task-Delegation") != "employee-resolve" ||
						r.Header.Get("Idempotency-Key") != "" {
						t.Error("resolve credentials mismatch")
					}
					if len(body) != 5 || body["release_target_ref"] != claim.Intent.Target {
						t.Error("bad target")
					}
					if tc.change == "redirect" {
						http.Redirect(w, r, "/unexpected", 307)
						return
					}
					if tc.change == "target" {
						body["version_id"] = "wrong"
					}
					body["binding_id"], body["approval_id"] = "binding-1", "approval-1"
					body["input_digest"], body["expected_generation"] = claim.Intent.Manifest, 3
					publicationResponse(w, 200, body)
					return
				}
				if r.URL.Path != "/internal/v1/bindings/binding-1/operations" ||
					r.Header.Get("Authorization") != "Bearer service-submit" ||
					r.Header.Get("X-Task-Delegation") != "employee-submit" ||
					r.Header.Get("Idempotency-Key") != claim.Intent.Key || len(body) != 3 ||
					body["approval_id"] != "approval-1" || body["expected_generation"] != float64(3) {
					t.Error("submit binding mismatch")
				}
				respondAccepted(w, tc.change)
			}))
			defer server.Close()
			client, err := NewPublicationHTTP(server.URL, server.Client(), creds)
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Submit(context.Background(), claim)
			if tc.confirmed != (err == nil && got.State == "CONFIRMED" && got.Ref == "governance-op") ||
				calls != tc.calls {
				t.Fatalf("got %+v, %v; calls=%d", got, err, calls)
			}
		})
	}
}

// respondAccepted 产生可控的受理证据，用于验证客户端拒绝冲突的批准、状态和操作地址。
func respondAccepted(w http.ResponseWriter, change string) {
	approval, state := "approval-1", "QUEUED"
	location := "/internal/v1/operations/governance-op"
	switch change {
	case "approval":
		approval = "wrong"
	case "unknown":
		state = "AUTHORIZING"
	case "location":
		location = "/internal/v1/operations/wrong"
	}
	w.Header().Set("Location", location)
	publicationResponse(w, 202, map[string]any{"operation_id": "governance-op", "approval_id": approval,
		"state": state, "status": state, "receipts": []any{}})
}

func TestPublicationLookupHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, data, want string
		status           int
	}{
		{"权威未登记", `{"decision":"ABSENT","operation_id":null}`, "ABSENT", 200},
		{"接受", `{"decision":"ACCEPTED","operation_id":"gov-op"}`, "CONFIRMED", 200},
		{"终止", `{"decision":"NOT_ACCEPTED","operation_id":null}`, "REJECTED", 200},
		{"待查证", `{"decision":"UNKNOWN","operation_id":null}`, "UNKNOWN", 200},
		{"普通404", `{"decision":"ABSENT","operation_id":null}`, "", 404},
		{"矛盾未登记", `{"decision":"ABSENT","operation_id":"gov-op"}`, "", 200},
		{"缺操作引用字段", `{"decision":"ABSENT"}`, "", 200},
		{"重复字段", `{"decision":"UNKNOWN","decision":"ABSENT","operation_id":null}`, "", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claim := testPublicationClaim()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]any
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
					t.Error(err)
				}
				if r.URL.Path != lookupPublicationPath || in["downstream_key"] != claim.Intent.Key || len(in) != 6 ||
					r.Header.Get("Authorization") != "Bearer service-lookup" || r.Header.Get("Idempotency-Key") != "" {
					t.Error("lookup binding mismatch")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = fmt.Fprintf(w, `{"code":0,"message":"success","data":%s}`, tc.data)
			}))
			defer server.Close()
			client, err := NewPublicationHTTP(server.URL, server.Client(), &publicationCredentialsFake{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Lookup(context.Background(), claim)
			if (tc.want == "") != (err != nil) || got.State != tc.want {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}
