package bootstrap

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// addressOnlyListener 不绑定外部网卡，仅检查传输策略。真实 HTTP 监听在隔离宿主测试验证。
type addressOnlyListener struct {
	net.Listener
	addr net.Addr
}

func (l addressOnlyListener) Addr() net.Addr { return l.addr }

func TestListenerSecurity(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	for _, tt := range []struct {
		name, ip string
		config   *tls.Config
		want     error
	}{
		{"loopback", "127.0.0.1", nil, nil},
		{"non-loopback plain", "192.0.2.1", nil, domain.ErrDenied},
		{"missing tls cert", "192.0.2.1", &tls.Config{}, domain.ErrInput},
		{"configured TLS", "192.0.2.1", server.TLS, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := addressOnlyListener{addr: &net.TCPAddr{IP: net.ParseIP(tt.ip)}}
			_, err := secureListener(l, tt.config)
			if !errors.Is(err, tt.want) {
				t.Fatalf("listener decision: %v", err)
			}
		})
	}
}

func TestManagedDraftControlPeer(t *testing.T) {
	leaf := &x509.Certificate{Raw: []byte("test certificate identity")}
	pin := sha256.Sum256(leaf.Raw)
	tls13 := &tls.ConnectionState{Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	unverified := *tls13
	unverified.VerifiedChains = nil
	other := *tls13
	other.PeerCertificates = []*x509.Certificate{{Raw: []byte("another service")}}
	old := *tls13
	old.Version = tls.VersionTLS12
	for _, tc := range []struct {
		name, addr, path string
		state            *tls.ConnectionState
		want             int
	}{
		{"trusted", "127.0.0.1:1000", "/draft", tls13, 204},
		{"no TLS", "127.0.0.1:1000", "/draft", nil, 403},
		{"older TLS", "127.0.0.1:1000", "/draft", &old, 403},
		{"no verified chain", "127.0.0.1:1000", "/draft", &unverified, 403},
		{"wrong pinned client", "127.0.0.1:1000", "/draft", &other, 403},
		{"not loopback", "192.0.2.1:1000", "/draft", tls13, 403},
		{"noncanonical", "127.0.0.1:1000", "/%64raft", tls13, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := draftControlPeer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }), pin)
			q := httptest.NewRequest("GET", tc.path, nil)
			q.TLS, q.RemoteAddr = tc.state, tc.addr
			q.Header.Set("X-Forwarded-For", "127.0.0.1")
			w := httptest.NewRecorder()
			n.ServeHTTP(w, q)
			if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal(w.Code)
			}
		})
	}
}

func TestHostOptions(t *testing.T) {
	scope := domain.Scope{Tenant: "org", Environment: "dev"}
	for _, tt := range []struct {
		name   string
		scopes []domain.Scope
		poll   time.Duration
		valid  bool
	}{
		{"explicit scope", []domain.Scope{scope}, time.Second, true},
		{"missing scope", nil, time.Second, false},
		{"duplicate scope", []domain.Scope{scope, scope}, time.Second, false},
		{"busy loop", []domain.Scope{scope}, 0, false},
		{"invalid scope", []domain.Scope{{Tenant: " ", Environment: "dev"}}, time.Second, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := HostOptions{Scopes: tt.scopes, Poll: tt.poll, Report: func(error) {}}
			if validHost(o) != tt.valid {
				t.Fatal("invalid host options decision")
			}
		})
	}
}
