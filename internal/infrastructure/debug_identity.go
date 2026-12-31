package infrastructure

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const debugIdentityAudience = "workflow-definition-debug"
const debugIdentityPath = "/internal/v1/identity/workflow-debug-credential-verifications"

var debugIdentityUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// DebugIdentity 将 Governance 专用验真分支接到既有鉴权端口，不重新实现 BFF 或 Engine 身份。
// 固定入站 Governance 证书，出站使用 Definition 自身证书连接 Identity。
// 仅允许确切 DEBUG 版本的投影读取；普通授权与 Engine 专用验权不因加入此分支而变化。
type DebugIdentity struct {
	base     application.Authority
	engine   application.EngineVersionAuthority
	policy   application.DebugVersionPolicy
	peer     string
	endpoint string
	client   http.Client
}

// NewDebugIdentity 要求调用方同时装配原鉴权、Engine 专用端口和独立调试策略。
// 不能仅靠实现方法的类型断言让缺失 Engine 或调试权限的生产宿主通过就绪检查。
// HTTP 客户端由部署传入受信 Identity CA 和 Definition mTLS 证书；拒绝重定向和 Cookie 转发。
func NewDebugIdentity(origin, governancePin string, client *http.Client, base application.Authority,
	engine application.EngineVersionAuthority, policy application.DebugVersionPolicy) (*DebugIdentity, error) {
	u, err := url.Parse(origin)
	pin, pinErr := hex.DecodeString(governancePin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/") ||
		pinErr != nil || len(pin) != sha256.Size || client == nil || !debugPresent(base) ||
		!debugPresent(engine) || !debugPresent(policy) {
		return nil, domain.ErrAuthUnavailable
	}
	u.Path = debugIdentityPath
	c := *client
	c.Jar, c.Timeout = nil, 5*time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &DebugIdentity{base: base, engine: engine, policy: policy, peer: hex.EncodeToString(pin),
		endpoint: u.String(), client: c}, nil
}

// debugPresent 拒绝接口内的带类型 nil，避免生产装配表面完整、首次调用即崩溃。
func debugPresent(v any) bool {
	if v == nil {
		return false
	}
	switch p := reflect.ValueOf(v); p.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return !p.IsNil()
	}
	return true
}

// Authenticate 以直接 TLS 证书而不是 Bearer 格式区分治理分支。
// Governance 客户端若访问非精确版本路由直接拒绝，不能回退到通用认证。
// 其他客户端沿用原认证，任何自称 Governance 的返回值均不能替代本专用验真。
func (a *DebugIdentity) Authenticate(ctx context.Context, token string) (application.Caller, error) {
	m := application.RequestIdentityFrom(ctx)
	if m.PeerSHA256 != a.peer {
		c, err := a.base.Authenticate(ctx, token)
		if err != nil {
			return application.Caller{}, err
		}
		if c.Governance {
			return application.Caller{}, domain.ErrUnauthenticated
		}
		return c, nil
	}
	if !debugIdentityUUID.MatchString(m.Workflow) || !debugIdentityUUID.MatchString(m.Version) ||
		len(token) > 4096 || !draftCredentialPattern.MatchString(token) {
		return application.Caller{}, domain.ErrUnauthenticated
	}
	return a.verify(ctx, token, m)
}

// verify 将实际路由的版本与专用凭据一起交给 Identity 在线验证。
// 不发送自报员工、租户、环境或转发身份头，也不把令牌保存到 Caller 或数据库。
func (a *DebugIdentity) verify(ctx context.Context, token string, material application.RequestIdentity) (
	application.Caller, error) {
	body, err := json.Marshal(map[string]string{"audience": debugIdentityAudience, "credential": token,
		"workflow_id": material.Workflow, "version_id": material.Version})
	if err != nil {
		return application.Caller{}, domain.ErrAuthUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return application.Caller{}, domain.ErrAuthUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := doTraced(&a.client, req, "identity debug verification")
	if err != nil {
		return application.Caller{}, domain.ErrAuthUnavailable
	}
	defer resp.Body.Close()
	return decodeDebugIdentity(resp, material)
}

// decodeDebugIdentity 严格检查 Identity 应答结构、固定服务及受众、确切对象和范围。
// 权威不可用与明确拒绝区分，异常内容不进入日志或对象响应。
func decodeDebugIdentity(resp *http.Response, m application.RequestIdentity) (application.Caller, error) {
	var none application.Caller
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return none, domain.ErrAuthUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	var envelope map[string]json.RawMessage
	if err != nil || len(raw) > 8192 || domain.Decode(raw, &envelope) != nil || len(envelope) != 3 {
		return none, domain.ErrAuthUnavailable
	}
	var code *int
	var message string
	if domain.Decode(envelope["code"], &code) != nil || code == nil ||
		domain.Decode(envelope["message"], &message) != nil || message == "" {
		return none, domain.ErrAuthUnavailable
	}
	if string(envelope["data"]) == "null" {
		switch {
		case resp.StatusCode == 401 && (*code == 401001 || *code == 401002):
			return none, domain.ErrUnauthenticated
		case resp.StatusCode == 403 && *code == 403001:
			return none, domain.ErrDenied
		}
	}
	var p map[string]string
	if resp.StatusCode != 200 || *code != 0 || domain.Decode(envelope["data"], &p) != nil || len(p) != 7 ||
		p["audience"] != debugIdentityAudience || p["service"] != "governance" ||
		p["workflow_id"] != m.Workflow || p["version_id"] != m.Version ||
		!draftIdentityRef.MatchString(p["employee_id"]) || !draftIdentityRef.MatchString(p["tenant_id"]) ||
		!draftIdentityRef.MatchString(p["environment_ref"]) {
		return none, domain.ErrAuthUnavailable
	}
	return application.Caller{Ref: "governance:" + p["employee_id"], Governance: true,
		Scope:                 domain.Scope{Tenant: p["tenant_id"], Environment: p["environment_ref"]},
		VerifiedDebugWorkflow: m.Workflow, VerifiedDebugVersion: m.Version}, nil
}

// Authorize 通用授权永远不能用于治理 DEBUG 投影，保持原调用者行为。
func (a *DebugIdentity) Authorize(ctx context.Context, c application.Caller, action string,
	target application.Target) error {
	if c.Governance || application.RequestIdentityFrom(ctx).PeerSHA256 == a.peer {
		return domain.ErrDenied
	}
	return a.base.Authorize(ctx, c, action, target)
}

func (a *DebugIdentity) AuthorizeEngineVersion(ctx context.Context, c application.Caller,
	v domain.VersionSummary) error {
	if c.Governance || !c.Engine || application.RequestIdentityFrom(ctx).PeerSHA256 == a.peer {
		return domain.ErrDenied
	}
	return a.engine.AuthorizeEngineVersion(ctx, c, v)
}

// AuthorizeDebugVersion 只在身份、路由、实际封存对象全一致后调用实时对象策略。
// 专用策略端口不能被通用对象读权限或本地作者字段代替；未授权不披露版本是否存在。
func (a *DebugIdentity) AuthorizeDebugVersion(ctx context.Context, c application.Caller,
	v domain.VersionSummary) error {
	m := application.RequestIdentityFrom(ctx)
	employee, ok := strings.CutPrefix(c.Ref, "governance:")
	if !ok || !draftIdentityRef.MatchString(employee) || !c.Governance || c.Engine || c.DispatchGrant != "" ||
		m.PeerSHA256 != a.peer || m.Workflow != v.Workflow || m.Version != v.ID || v.Purpose != "DEBUG" ||
		c.VerifiedDebugWorkflow != v.Workflow || c.VerifiedDebugVersion != v.ID ||
		!draftIdentityRef.MatchString(c.Scope.Tenant) || !draftIdentityRef.MatchString(c.Scope.Environment) {
		return domain.ErrDenied
	}
	err := a.policy.AuthorizeDebugRead(ctx, c.Scope, employee, v)
	if err == nil || errors.Is(err, domain.ErrDenied) {
		return err
	}
	return domain.ErrAuthUnavailable
}

var _ application.Authority = (*DebugIdentity)(nil)
var _ application.VersionAuthority = (*DebugIdentity)(nil)
