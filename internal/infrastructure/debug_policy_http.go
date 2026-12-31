package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const debugObjectPath = "/internal/v1/workflow-debug-authorizations"
const debugObjectAction = "DEBUG_VERSION_READ"

var debugObjectDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// DebugObjectCredentials 必须从受信凭据权威取得绑定原员工、作用域及本次版本的短时凭据。
// 不能简单转发 Governance 入站凭据，不能使用 VERSION_READ 或发布身份替代。
type DebugObjectCredentials interface {
	ForDebugObject(ctx context.Context, original string, scope domain.Scope,
		employee, workflow, version string) (string, error)
}

type debugObjectInput struct {
	Action     string `json:"action"`
	Workflow   string `json:"workflow_id"`
	Version    string `json:"version_id"`
	Definition string `json:"definition_digest"`
	Manifest   string `json:"manifest_digest"`
}

type debugObjectEvidence struct {
	debugObjectInput
	Tenant      string    `json:"tenant_id"`
	Environment string    `json:"environment_ref"`
	Employee    string    `json:"employee_id"`
	Policy      string    `json:"policy_revision"`
	CheckedAt   time.Time `json:"checked_at"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// DebugPolicyHTTP 只用于已通过专用 Identity 验真的 DEBUG 版本投影；独立于通用读、运行和发布鉴权。
type DebugPolicyHTTP struct {
	endpoint    string
	client      http.Client
	credentials DebugObjectCredentials
	now         func() time.Time
}

var _ application.DebugVersionPolicy = (*DebugPolicyHTTP)(nil)

// NewDebugPolicyHTTP 只访问显式配置的 HTTPS 权限权威。客户端必须使用部署提供的 mTLS 与受信 CA。
// 禁用 Cookie 与重定向，确保判权请求与下一跳凭据交换不会被引导到未授权端点。
func NewDebugPolicyHTTP(origin string, client *http.Client, c DebugObjectCredentials) (*DebugPolicyHTTP, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/") || client == nil || !debugPresent(c) {
		return nil, domain.ErrAuthUnavailable
	}
	copyClient := *client
	copyClient.Timeout, copyClient.Jar = 3*time.Second, nil
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	u.Path = debugObjectPath
	return &DebugPolicyHTTP{endpoint: u.String(), client: copyClient, credentials: c, now: time.Now}, nil
}

// AuthorizeDebugRead 每次在线判权；不能以缓存的允许、版本创建者或 Identity 验真成功作为对象权限。
// 先核对 DEBUG 用途及双摘要，再用专用短时凭据请求权威，返回前复核时间与回显绑定。
func (a *DebugPolicyHTTP) AuthorizeDebugRead(ctx context.Context, s domain.Scope,
	employee string, v domain.VersionSummary) error {
	if v.Purpose != "DEBUG" || !debugIdentityUUID.MatchString(v.Workflow) || !debugIdentityUUID.MatchString(v.ID) ||
		!draftIdentityRef.MatchString(s.Tenant) || !draftIdentityRef.MatchString(s.Environment) ||
		!draftIdentityRef.MatchString(employee) || !debugObjectDigest.MatchString(v.Digest) ||
		!debugObjectDigest.MatchString(v.ManifestDigest) {
		return domain.ErrDenied
	}
	// 单次判权有总预算约束，避免远端延迟拖住整个 DEBUG 投影请求。
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	original := application.DebugObjectProofFrom(ctx)
	if len(original) > 4096 || !draftCredentialPattern.MatchString(original) {
		return domain.ErrAuthUnavailable
	}
	// Provider 只能向 Identity 交换；Governance 下游仅接收新凭据，拒绝误透传原值。
	token, err := a.credentials.ForDebugObject(ctx, original, s, employee, v.Workflow, v.ID)
	if errors.Is(err, domain.ErrDenied) {
		return domain.ErrDenied
	}
	if err != nil || token == "" || token == original || len(token) > 8192 ||
		strings.ContainsAny(token, " \t\r\n,") {
		return domain.ErrAuthUnavailable
	}
	in := debugObjectInput{debugObjectAction, v.Workflow, v.ID, v.Digest, v.ManifestDigest}
	started := a.now()
	e, err := a.read(ctx, in, token)
	if err != nil {
		return err
	}
	// 预算耗尽后即使收到正向证据也不采信，防止用陈旧判定越过当前权限。
	if ctx.Err() != nil {
		return domain.ErrAuthUnavailable
	}
	return e.verify(in, s, employee, started, a.now())
}

func (a *DebugPolicyHTTP) read(ctx context.Context, in debugObjectInput, token string) (debugObjectEvidence, error) {
	var e debugObjectEvidence
	raw, err := json.Marshal(in)
	if err != nil {
		return e, domain.ErrAuthUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(raw))
	if err != nil {
		return e, domain.ErrAuthUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := doTraced(&a.client, req, "governance debug object authorization")
	if err != nil {
		return e, domain.ErrAuthUnavailable
	}
	defer resp.Body.Close()
	return decodeDebugObjectEvidence(resp)
}

// decodeDebugObjectEvidence 仅接受批准的信封和匹配状态码。异常返回不转成授权或普通找不到。
func decodeDebugObjectEvidence(resp *http.Response) (debugObjectEvidence, error) {
	var e debugObjectEvidence
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return e, domain.ErrAuthUnavailable
	}
	const limit = 16 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var box struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > limit || domain.Decode(raw, &box) != nil || box.Code == nil || box.Message == "" {
		return e, domain.ErrAuthUnavailable
	}
	if resp.StatusCode == 403 && *box.Code == 403001 && string(box.Data) == "null" {
		return e, domain.ErrDenied
	}
	if resp.StatusCode != 200 || *box.Code != 0 || box.Message != "success" || len(box.Data) == 0 ||
		box.Data[0] != '{' || domain.Decode(box.Data, &e) != nil {
		return debugObjectEvidence{}, domain.ErrAuthUnavailable
	}
	return e, nil
}

// verify 保留调用方本地双摘要与原员工绑定；检查时间必须接近本次请求，禁止携带旧正向证据。
// 有效期上限 30 秒且不得晚于本次请求，确保判权证据与当前会话状态同步。
func (e debugObjectEvidence) verify(in debugObjectInput, s domain.Scope,
	employee string, started, now time.Time) error {
	if e.debugObjectInput != in || e.Tenant != s.Tenant ||
		e.Environment != s.Environment || e.Employee != employee {
		return domain.ErrDenied
	}
	if !draftIdentityRef.MatchString(e.Policy) || e.CheckedAt.IsZero() ||
		e.CheckedAt.Before(started.Add(-5*time.Second)) || e.CheckedAt.After(now.Add(5*time.Second)) ||
		!e.CheckedAt.Before(e.ExpiresAt) || !now.Before(e.ExpiresAt) ||
		e.ExpiresAt.Sub(e.CheckedAt) > 30*time.Second {
		return domain.ErrAuthUnavailable
	}
	return nil
}
