package transport

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/infrastructure"
)

type debugPolicyFixture struct {
	decision error
	calls    atomic.Int32
}

func (p *debugPolicyFixture) AuthorizeDebugRead(ctx context.Context, s domain.Scope, employee string,
	v domain.VersionSummary) error {
	p.calls.Add(1)
	if application.DebugObjectProofFrom(ctx) != debugWireToken {
		return domain.ErrAuthUnavailable
	}
	if s.Tenant != "tenant" || s.Environment != "env" || employee != "employee" || v.Workflow != testID ||
		v.ID != testID || v.Purpose != "DEBUG" || v.Digest != "definition-digest" ||
		v.ManifestDigest != "manifest-digest" {
		return domain.ErrDenied
	}
	return p.decision
}

type strictDebugBase struct{ versionAuth }

func (a *strictDebugBase) Authenticate(ctx context.Context, token string) (application.Caller, error) {
	if token != "engine" && token != "governance" {
		return application.Caller{}, domain.ErrUnauthenticated
	}
	return a.versionAuth.Authenticate(ctx, token)
}

func debugClientCert(t *testing.T, pool *x509.CertPool, serial int64) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: time.Now().Add(-time.Minute),
		NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool.AddCert(leaf)
	pin := sha256.Sum256(der)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, hex.EncodeToString(pin[:])
}

func debugTLSClient(t *testing.T, s *httptest.Server, cert tls.Certificate) *http.Client {
	t.Helper()
	transport := s.Client().Transport.(*http.Transport).Clone()
	transport.TLSClientConfig.Certificates = []tls.Certificate{cert}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

const debugWireToken = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA.payload.BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"

func debugIdentityResponse(t *testing.T, mode string, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var in map[string]string
		if r.URL.Path != "/internal/v1/identity/workflow-debug-credential-verifications" ||
			r.Method != http.MethodPost ||
			json.NewDecoder(r.Body).Decode(&in) != nil || len(in) != 4 || in["credential"] != debugWireToken ||
			in["audience"] != "workflow-definition-debug" || in["workflow_id"] != testID {
			t.Error("wrong identity verification request")
		}
		w.Header().Set("Content-Type", "application/json")
		if mode == "revoked" || in["version_id"] != testID {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"code":403001,"message":"denied","data":null}`)
			return
		}
		if mode == "down" {
			w.WriteHeader(503)
			_, _ = io.WriteString(w, `{"code":503002,"message":"unavailable","data":null}`)
			return
		}
		p := map[string]string{"service": "governance", "audience": "workflow-definition-debug",
			"employee_id": "employee", "tenant_id": "tenant", "environment_ref": "env",
			"workflow_id": testID, "version_id": testID}
		if mode == "wrongScope" {
			p["audience"] = "taskBff"
		}
		if mode == "wrongVersion" {
			p["version_id"] = "other"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": p})
	}))
	t.Cleanup(s.Close)
	return s
}

func TestDebugIdentityRouteTLS(t *testing.T) {
	for _, tc := range []struct {
		name, mode, path, purpose, token   string
		wrongPeer, grant                   bool
		policy                             error
		status, identityCalls, policyCalls int
	}{
		{"有效调试", "", "", "DEBUG", debugWireToken, false, false, nil, 200, 1, 1},
		{"原会话撤销", "revoked", "", "DEBUG", debugWireToken, false, false, nil, 403, 1, 0},
		{"身份权威故障", "down", "", "DEBUG", debugWireToken, false, false, nil, 503, 1, 0},
		{"身份回显错受众", "wrongScope", "", "DEBUG", debugWireToken, false, false, nil, 503, 1, 0},
		{"身份回显错版本", "wrongVersion", "", "DEBUG", debugWireToken, false, false, nil, 503, 1, 0},
		{"错误直接证书", "", "", "DEBUG", debugWireToken, true, false, nil, 401, 0, 0},
		{"通用认证自报治理", "", "", "DEBUG", "governance", true, false, nil, 401, 0, 0},
		{"治理不可读草稿", "", "/draft", "DEBUG", debugWireToken, false, false, nil, 401, 0, 0},
		{"治理不可列表", "", "/versions", "DEBUG", debugWireToken, false, false, nil, 401, 0, 0},
		{"治理错版本路径", "", "/versions/10000000-0000-4000-8000-000000000099", "DEBUG",
			debugWireToken, false, false, nil, 403, 1, 0},
		{"治理不可附加查询", "", "/versions/" + testID + "?latest=true", "DEBUG",
			debugWireToken, false, false, nil, 401, 0, 0},
		{"治理不可带派发", "", "", "DEBUG", debugWireToken, false, true, nil, 400, 1, 0},
		{"非 DEBUG 版本", "", "", "RELEASE_CANDIDATE", debugWireToken, false, false, nil, 404, 1, 0},
		{"对象权限撤销", "", "", "DEBUG", debugWireToken, false, false, domain.ErrDenied, 404, 1, 1},
		{"对象权威故障", "", "", "DEBUG", debugWireToken, false, false, domain.ErrUnavailable, 503, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			policy := &debugPolicyFixture{decision: tc.policy}
			identity := debugIdentityResponse(t, tc.mode, &calls)
			pool := x509.NewCertPool()
			gov, pin := debugClientCert(t, pool, 1)
			other, _ := debugClientCert(t, pool, 2)
			base := &strictDebugBase{}
			auth, err := infrastructure.NewDebugIdentity(identity.URL, pin, identity.Client(), base, base, policy)
			if err != nil {
				t.Fatal(err)
			}
			h := Handler{Service: application.Service{Store: &versionStore{purpose: tc.purpose},
				Auth: auth, ID: staticID}}
			s := httptest.NewUnstartedServer(h.New())
			s.TLS = &tls.Config{MinVersion: tls.VersionTLS13,
				ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
			s.StartTLS()
			t.Cleanup(s.Close)
			cert := gov
			if tc.wrongPeer {
				cert = other
			}
			path := tc.path
			if path == "" {
				path = "/versions/" + testID
			}
			checkDebugRoute(t, debugTLSClient(t, s, cert), s.URL+application.Base+"/"+testID+path,
				tc.token, pin, tc.grant, tc.status)
			if calls.Load() != int32(tc.identityCalls) || policy.calls.Load() != int32(tc.policyCalls) {
				t.Fatalf("wrong authorization path: identity=%d policy=%d", calls.Load(), policy.calls.Load())
			}
		})
	}
}

func checkDebugRoute(t *testing.T, client *http.Client, url, token, pin string, grant bool, status int) {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+token)
	// 伪造的转发证书头不能替代真实 TLS 客户端证书。
	r.Header.Set("X-Client-Cert-SHA256", pin)
	if grant {
		r.Header.Set("X-Workflow-Dispatch-Grant", "grant")
	}
	resp, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Data map[string]json.RawMessage }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != status {
		t.Fatalf("unexpected response status=%d want=%d decode=%v", resp.StatusCode, status, err)
	}
	if status == 200 {
		if len(out.Data) != 2 || out.Data["version"] == nil || out.Data["dependency_manifest"] == nil ||
			strings.Contains(string(out.Data["version"]), `"dsl"`) {
			t.Fatal("projection leaked or invalid")
		}
	} else if out.Data != nil {
		t.Fatal("unauthorized response leaked data")
	}
}
