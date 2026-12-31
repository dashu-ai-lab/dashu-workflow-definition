package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const versionAuthorityPath = "/internal/v1/workflow-runtime-authorizations"

// VersionReadCredentials 签发本次请求专用凭据，绑定 Definition、治理受众、阶段与租户环境。
// 不复用 Engine 入站凭据，治理端也不从请求正文取得租户或环境。
type VersionReadCredentials interface {
	ForVersionRead(context.Context, domain.Scope) (string, error)
}

// EngineVersionHTTP 只实现 Engine 精确版本在线校验，不授予 DEBUG 调试受理或其他操作。
type EngineVersionHTTP struct {
	endpoint    string
	client      http.Client
	credentials VersionReadCredentials
	now         func() time.Time
}

var _ application.EngineVersionAuthority = (*EngineVersionHTTP)(nil)

// NewEngineVersionHTTP 只连接显式配置的 HTTPS 根；由部署传入批准的 mTLS 客户端。
// 与治理写操作无关，不下发幂等键，不跟随重定向或携带跨站 Cookie。
func NewEngineVersionHTTP(base string, client *http.Client,
	credentials VersionReadCredentials) (*EngineVersionHTTP, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		u.RawPath != "" || client == nil || credentials == nil {
		return nil, domain.ErrAuthUnavailable
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	copyClient.Timeout, copyClient.Jar = 3*time.Second, nil
	u.Path = versionAuthorityPath
	return &EngineVersionHTTP{u.String(), copyClient, credentials, time.Now}, nil
}

// versionReadInput 只包含调用方须提交的引用，治理从原始派发记录还原其他事实。
type versionReadInput struct {
	Phase    string `json:"phase"`
	Grant    string `json:"dispatch_grant_ref"`
	Subject  string `json:"engine_subject_ref"`
	Workflow string `json:"workflow_id"`
	Version  string `json:"version_id"`
}

// versionReadEvidence 是治理校验后的只读事实；Definition 仍须核对本域封存的两份摘要。
type versionReadEvidence struct {
	Grant     string    `json:"dispatch_grant_ref"`
	Subject   string    `json:"engine_subject_ref"`
	Workflow  string    `json:"workflow_id"`
	Version   string    `json:"version_id"`
	Task      string    `json:"task_id"`
	Attempt   string    `json:"attempt_id"`
	Policy    string    `json:"policy_revision"`
	Purpose   string    `json:"purpose"`
	Digest    string    `json:"definition_digest"`
	Manifest  string    `json:"manifest_digest"`
	CheckedAt time.Time `json:"checked_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// AuthorizeEngineVersion 每次向治理查证当前派发，不缓存允许结果或把治理拒绝降级为允许。
func (a *EngineVersionHTTP) AuthorizeEngineVersion(ctx context.Context, c application.Caller,
	v domain.VersionSummary) error {
	if !c.Engine || c.Governance || c.Ref == "" || c.DispatchGrant == "" ||
		c.Scope.Tenant == "" || c.Scope.Environment == "" || v.Workflow == "" || v.ID == "" ||
		(v.Purpose != "DEBUG" && v.Purpose != "RELEASE_CANDIDATE") || v.Digest == "" || v.ManifestDigest == "" {
		return domain.ErrDenied
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	token, err := a.credentials.ForVersionRead(ctx, c.Scope)
	if err != nil || token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n,") {
		return domain.ErrAuthUnavailable
	}
	input := versionReadInput{"VERSION_READ", c.DispatchGrant, c.Ref, v.Workflow, v.ID}
	started := a.now()
	evidence, err := a.check(ctx, input, token)
	if err != nil {
		return err
	}
	return evidence.verify(input, v, started, a.now())
}

// check 用固定大小解析治理信封；身份失败、业务拒绝和不可用不混为一类。
func (a *EngineVersionHTTP) check(ctx context.Context, in versionReadInput,
	token string) (versionReadEvidence, error) {
	var none versionReadEvidence
	body, err := json.Marshal(in)
	if err != nil {
		return none, domain.ErrAuthUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return none, domain.ErrAuthUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := doTraced(&a.client, req, "governance workflow version read")
	if err != nil {
		return none, domain.ErrAuthUnavailable
	}
	defer resp.Body.Close()
	return readVersionEvidence(resp)
}

// readVersionEvidence 只接受治理明确给出的拒绝或成功证据，不把代理错误当作权威结论。
func readVersionEvidence(resp *http.Response) (versionReadEvidence, error) {
	var evidence versionReadEvidence
	const limit = 16 << 10
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return evidence, domain.ErrAuthUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var box struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > limit || domain.Decode(raw, &box) != nil || box.Code == nil || box.Message == "" {
		return evidence, domain.ErrAuthUnavailable
	}
	switch {
	case resp.StatusCode == 403 && *box.Code == 403001, resp.StatusCode == 404 && *box.Code == 404001:
		if string(box.Data) == "null" {
			return evidence, domain.ErrDenied
		}
	case resp.StatusCode == 503 && *box.Code == 503003:
		return evidence, domain.ErrUnavailable
	case resp.StatusCode == 200 && *box.Code == 0 && box.Message == "success":
		if len(box.Data) > 0 && box.Data[0] == '{' && domain.Decode(box.Data, &evidence) == nil {
			return evidence, nil
		}
	}
	return evidence, domain.ErrAuthUnavailable
}

// verify 将两端不可变材料逐项绑定；缺时间锚点或半条记录不能成为有效授权。
func (e versionReadEvidence) verify(in versionReadInput, v domain.VersionSummary,
	started, now time.Time) error {
	if e.Task == "" || e.Attempt == "" || e.Policy == "" || e.CheckedAt.IsZero() || e.ExpiresAt.IsZero() ||
		!e.CheckedAt.Before(e.ExpiresAt) {
		return domain.ErrAuthUnavailable
	}
	// RELEASE_CANDIDATE 属于定义域，治理侧只能用环境实际派发的 RELEASE 作为证据。
	purpose := v.Purpose
	if purpose == "RELEASE_CANDIDATE" {
		purpose = "RELEASE"
	}
	if e.Grant != in.Grant || e.Subject != in.Subject || e.Workflow != in.Workflow || e.Version != in.Version ||
		e.Purpose != purpose || e.Digest != v.Digest || e.Manifest != v.ManifestDigest ||
		!now.Before(e.ExpiresAt) {
		return domain.ErrDenied
	}
	// 只容许短暂跨主机时钟偏差，不接受旧的正向判定作为本次在线证据。
	const skew = 5 * time.Second
	if e.CheckedAt.Before(started.Add(-skew)) || e.CheckedAt.After(now.Add(skew)) {
		return domain.ErrAuthUnavailable
	}
	return nil
}
