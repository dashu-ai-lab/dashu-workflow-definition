package infrastructure

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const draftAudience = "workflow-definition-management"
const draftVerificationPath = "/internal/v1/identity/workflow-draft-credential-verifications"

var draftCredentialPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]{43}$`)
var draftIdentityRef = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// DraftIdentity 仅覆盖 W1 草稿路由词表。Identity 只回显员工、作用域与已验真的操作，
// 对象级访问由 Policy 单独决定；绝不把登录有效或 owner_ref 当作写权限授予。
type DraftIdentity struct {
	endpoint string
	client   *http.Client
	policy   application.DraftPolicy
}

// NewDraftIdentity 只接受显式回环 HTTPS 入口、部署提供的客户端证书、受信 CA 和非空策略。
// 关闭重定向与 Cookie 避免把验真请求引向不可信端点；任一配置缺失即失败关闭，不回落为免鉴权。
func NewDraftIdentity(origin string, ca []byte, certificate tls.Certificate,
	policy application.DraftPolicy) (*DraftIdentity, error) {
	u, err := url.Parse(origin)
	roots := x509.NewCertPool()
	if err != nil || origin != "https://"+u.Host || u.Port() == "" || !net.ParseIP(u.Hostname()).IsLoopback() ||
		len(certificate.Certificate) == 0 || certificate.PrivateKey == nil ||
		!roots.AppendCertsFromPEM(ca) || policy == nil {
		return nil, domain.ErrAuthUnavailable
	}
	// 强制 TLS 1.3 与短超时，确保身份权威不可用时快速拒绝而不阻塞业务入口。
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots,
		Certificates: []tls.Certificate{certificate}}
	t := &http.Transport{TLSClientConfig: tlsConfig, TLSHandshakeTimeout: 2 * time.Second,
		ResponseHeaderTimeout: 4 * time.Second}
	return &DraftIdentity{endpoint: origin + draftVerificationPath, policy: policy,
		client: &http.Client{Transport: t, Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}}, nil
}

// Authenticate 逐跳在线核验服务凭据与原员工委托，并把验真操作绑定到当前路由动作。
// 只有 Identity 明确回显的受众、操作、员工和作用域才被采信；未知状态或权威故障一律失败关闭。
func (s *DraftIdentity) Authenticate(ctx context.Context, token string) (application.Caller, error) {
	var none application.Caller
	// 路由决定操作，不接受请求自报主体或操作；词表外的动作直接拒绝。
	operation := application.DraftOperation(ctx)
	switch operation {
	case "listWorkflowDefinitions", "getWorkflowDraft", "replaceWorkflowDraft":
	default:
		return none, domain.ErrUnauthenticated
	}
	if len(token) > 4096 || !draftCredentialPattern.MatchString(token) {
		return none, domain.ErrUnauthenticated
	}
	bearer, delegation, _ := strings.Cut(token, ".")
	body, _ := json.Marshal(map[string]string{"audience": draftAudience, "operation": operation,
		"service_token": bearer, "delegation": delegation})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(body))
	if err != nil {
		return none, domain.ErrAuthUnavailable
	}
	// 清空 GetBody，避免 HTTP 客户端在重试时重放原委托凭据。
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	resp, err := doTraced(s.client, req, "identity draft authorization")
	if err != nil {
		return none, domain.ErrAuthUnavailable
	}
	defer resp.Body.Close()
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return none, domain.ErrAuthUnavailable
	}
	// 多读一字节识别超长响应；信封必须恰好三个字段，拒绝额外注入字段。
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	var envelope map[string]json.RawMessage
	if err != nil || len(raw) > 8192 || domain.Decode(raw, &envelope) != nil || len(envelope) != 3 {
		return none, domain.ErrAuthUnavailable
	}
	var code int
	var message string
	if bytes.Equal(bytes.TrimSpace(envelope["code"]), []byte("null")) ||
		domain.Decode(envelope["code"], &code) != nil || domain.Decode(envelope["message"], &message) != nil ||
		message == "" {
		return none, domain.ErrAuthUnavailable
	}
	// 仅将明确的权威拒绝映射为业务拒绝；其余失败信封保持依赖不可用语义。
	if string(envelope["data"]) == "null" {
		switch {
		case resp.StatusCode == 401 && (code == 401001 || code == 401002):
			return none, domain.ErrUnauthenticated
		case resp.StatusCode == 403 && code == 403001:
			return none, domain.ErrDenied
		}
	}
	var p map[string]string
	// 回显的受众、操作和本次路由必须一致，防止把其他动作的验真结果挪用于写草稿。
	if resp.StatusCode != 200 || code != 0 || message != "success" ||
		domain.Decode(envelope["data"], &p) != nil || len(p) != 5 ||
		p["audience"] != draftAudience || p["operation"] != operation ||
		!draftIdentityRef.MatchString(p["employee_id"]) ||
		!draftIdentityRef.MatchString(p["tenant_id"]) ||
		!draftIdentityRef.MatchString(p["environment_ref"]) {
		return none, domain.ErrAuthUnavailable
	}
	return application.Caller{Scope: domain.Scope{Tenant: p["tenant_id"], Environment: p["environment_ref"]},
		Ref: "control-plane-api:" + p["employee_id"], VerifiedDraftOperation: operation}, nil
}

// Authorize 在身份有效之后按当前员工、作用域与动作执行对象级在线判权。
// 路由动作与已验真操作必须匹配；明确无权与依赖不可用分开返回，避免把故障伪装成拒绝或放行。
func (s *DraftIdentity) Authorize(ctx context.Context, c application.Caller,
	action string, target application.Target) error {
	employee, ok := strings.CutPrefix(c.Ref, "control-plane-api:")
	if !ok || c.Engine || !draftIdentityRef.MatchString(employee) ||
		!draftIdentityRef.MatchString(c.Scope.Tenant) || !draftIdentityRef.MatchString(c.Scope.Environment) {
		return domain.ErrDenied
	}
	// 列表与单对象读、保存分别判权，禁止一次列表许可覆盖整个作用域或放大为写权限。
	operation := application.DraftOperation(ctx)
	allowed := operation == "listWorkflowDefinitions" &&
		(action == "list-definitions" || action == "read-definition") ||
		operation == "getWorkflowDraft" && action == "read-draft" ||
		operation == "replaceWorkflowDraft" && action == "save"
	if !allowed || c.VerifiedDraftOperation != operation {
		return domain.ErrDenied
	}
	err := s.policy.AuthorizeDraft(ctx, c.Scope, employee, action, target)
	if err == nil || errors.Is(err, domain.ErrDenied) {
		return err
	}
	return domain.ErrAuthUnavailable
}
