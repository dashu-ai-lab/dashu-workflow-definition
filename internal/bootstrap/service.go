// Package bootstrap 只装配应用、数据库及经批准的外部适配器，不代替企业权威。
package bootstrap

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/infrastructure"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/transport"

	"go.opentelemetry.io/otel/trace"
)

// Runtime 区分 HTTP 调用入口与可由部署调度的发布恢复用例。
type Runtime struct {
	Handler      http.Handler
	Publications application.PublicationWorker
	database     *sql.DB
	serving      *atomic.Bool
	// authorityReady 仅生产宿主显式提供；检查真实权威及部署凭据，不替代逐次业务鉴权。
	authorityReady func(context.Context) error
}

// ProductionAuthorities 必须包含全部正式服务端口，版本授权不能由通用对象授权代替。
// Ready 检查实际拥有者、目录凭据、资源权限、原员工委托和治理发布链路。
type ProductionAuthorities struct {
	Auth      application.Authority
	Validator application.ValidationAuthority
	Publisher application.PublicationAuthority
	Ready     func(context.Context) error
}

// NewProductionObserved 是生产命令唯一装配入口。拒绝缺少专用版本授权、带类型 nil 或未配置追踪。
// 原隔离草稿入口保持独立，不因全量生产端口加入而扩大授权范围。
func NewProductionObserved(db *sql.DB, a ProductionAuthorities, cursorKey []byte,
	provider trace.TracerProvider) (Runtime, error) {
	engine, engineOK := a.Auth.(application.EngineVersionAuthority)
	debug, debugOK := a.Auth.(application.DebugVersionAuthority)
	if !engineOK || !debugOK || !presentAuthority(engine) || !presentAuthority(debug) ||
		!presentAuthority(a.Validator) || !presentAuthority(a.Publisher) || a.Ready == nil ||
		!presentAuthority(provider) {
		return Runtime{}, domain.ErrAuthUnavailable
	}
	r, err := NewObserved(db, a.Auth, a.Validator, a.Publisher, cursorKey, provider)
	if err != nil {
		return Runtime{}, err
	}
	r.authorityReady = a.Ready
	return r, nil
}

// presentAuthority 防止部署工厂返回带类型 nil 的接口值，导致启动检查通过后首个调用崩溃。
func presentAuthority(value any) bool {
	if value == nil {
		return false
	}
	r := reflect.ValueOf(value)
	switch r.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan:
		return !r.IsNil()
	default:
		return true
	}
}

// New 拒绝缺失的权威适配与游标密钥，不允许部署成能够绕过鉴权的本地模式。
func New(db *sql.DB, auth application.Authority, validator application.ValidationAuthority,
	publisher application.PublicationAuthority, cursorKey []byte) (Runtime, error) {
	return newRuntime(db, auth, validator, publisher, cursorKey, nil)
}

// NewObserved 装配追踪而不改变任一鉴权端口；导出器的刷新与关闭由调用方负责。
func NewObserved(db *sql.DB, auth application.Authority, validator application.ValidationAuthority,
	publisher application.PublicationAuthority, cursorKey []byte, provider trace.TracerProvider) (Runtime, error) {
	if provider == nil {
		return Runtime{}, domain.ErrUnavailable
	}
	return newRuntime(db, auth, validator, publisher, cursorKey, provider.Tracer("workflow-definition/http-server"))
}

// newRuntime 将可选的观测能力限制在传输入口，不影响业务服务授权结果。
func newRuntime(db *sql.DB, auth application.Authority, validator application.ValidationAuthority,
	publisher application.PublicationAuthority, cursorKey []byte, tracer trace.Tracer) (Runtime, error) {
	if db == nil || auth == nil || validator == nil || publisher == nil || len(cursorKey) < 32 {
		return Runtime{}, domain.ErrUnavailable
	}
	store := infrastructure.Postgres{DB: db}
	service := application.Service{Store: store, Auth: auth, Validator: validator, ID: UUID, Now: time.Now}
	h := transport.Handler{Service: service, CursorKey: append([]byte(nil), cursorKey...), Tracer: tracer}
	worker := application.PublicationWorker{Store: store, Authority: publisher, Now: time.Now}
	return Runtime{Handler: h.New(), Publications: worker, database: db, serving: &atomic.Bool{}}, nil
}

// ManagedDraftAPI 只装配隔离的 W1 草稿切片，不提供默认监听或回退策略。
// 部署方必须提供对象级决策权威、控制面证书固定值与游标密钥，否则拒绝装配。
func ManagedDraftAPI(ctx context.Context, db *sql.DB, identityOrigin string, identityCA []byte,
	identityClient tls.Certificate, controlPeerPin string, policy application.DraftPolicy,
	cursorKey []byte) (http.Handler, error) {
	pin, err := hex.DecodeString(controlPeerPin)
	if err != nil || len(pin) != sha256.Size || len(cursorKey) < 32 {
		return nil, domain.ErrAuthUnavailable
	}
	auth, err := infrastructure.NewDraftIdentity(identityOrigin, identityCA, identityClient, policy)
	if err != nil {
		return nil, err
	}
	if err := (Runtime{database: db}).CheckReady(ctx); err != nil {
		return nil, err
	}
	svc := application.Service{Store: infrastructure.Postgres{DB: db}, Auth: auth, ID: UUID, Now: time.Now}
	next := (transport.Handler{Service: svc, CursorKey: append([]byte(nil), cursorKey...)}).NewDrafts()
	return draftControlPeer(next, [sha256.Size]byte(pin)), nil
}

// draftControlPeer 仅放行回环 TLS 1.3 且对端证书指纹匹配固定值的控制面调用。
// 拒绝转义或含反斜杠的路径，防止代理路径规范化差异绕过路由级鉴权。
func draftControlPeer(next http.Handler, pin [sha256.Size]byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !net.ParseIP(host).IsLoopback() || r.TLS == nil || r.TLS.Version != tls.VersionTLS13 ||
			len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 ||
			sha256.Sum256(r.TLS.PeerCertificates[0].Raw) != pin {
			http.Error(w, "service peer denied", http.StatusForbidden)
			return
		}
		if r.URL.EscapedPath() != r.URL.Path || path.Clean(r.URL.Path) != r.URL.Path ||
			strings.Contains(r.URL.Path, "\\") {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// UUID 随机分配服务标识，不能由请求参数预测或跨域充当授权凭证。
func UUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}
