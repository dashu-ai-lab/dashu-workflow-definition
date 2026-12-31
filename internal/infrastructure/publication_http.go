package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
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

const (
	resolvePublicationPath = "/internal/v1/workflow-publication-targets/resolve"
	lookupPublicationPath  = "/internal/v1/workflow-publication-operations/lookup"
)

// PublicationCredentials 为每次交接重新取得服务身份与原员工委托。
// 持久化的 Claim.Caller 只是签发时待核对的引用，不是委托证明。
// 三个动作分别授权，解析与查证凭据不可用于发布提交。
type PublicationCredentials interface {
	ForPublication(context.Context, application.Claim, string) (token, delegation string, err error)
}

// PublicationHTTP 适配已评审的发布线规，只有权威响应才能推动发布回执。
// 不创建批准、不重指目标、不重试未知写入；恢复由持久化 worker 负责。
type PublicationHTTP struct {
	base        string
	client      http.Client
	credentials PublicationCredentials
}

var _ application.PublicationAuthority = (*PublicationHTTP)(nil)
var publicationID = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
var publicationDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// NewPublicationHTTP 仅接受固定 HTTPS 根地址，禁止从用户输入决定出站目标。
// 部署方负责提供校验服务端身份的 TLS 客户端与真实签发权威。
func NewPublicationHTTP(base string, client *http.Client, c PublicationCredentials) (*PublicationHTTP, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" ||
		(u.Path != "" && u.Path != "/") || client == nil || c == nil {
		return nil, domain.ErrAuthUnavailable
	}
	copyClient := *client
	copyClient.Timeout, copyClient.Jar = 3*time.Second, nil
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &PublicationHTTP{strings.TrimSuffix(base, "/"), copyClient, c}, nil
}

// publicationTarget 是原意图不可变材料，不包含调用方自报的租户或员工。
type publicationTarget struct {
	Target     string `json:"release_target_ref"`
	Workflow   string `json:"workflow_id"`
	Version    string `json:"version_id"`
	Definition string `json:"definition_digest"`
	Manifest   string `json:"manifest_digest"`
}

// publicationPlan 的嵌入目标用于逐字段核对，批准摘要独立于封存摘要。
type publicationPlan struct {
	publicationTarget
	Binding     string `json:"binding_id"`
	Approval    string `json:"approval_id"`
	InputDigest string `json:"input_digest"`
	Generation  *int64 `json:"expected_generation"`
}

// material 维护本地操作与稳定出站键的绑定，拒绝半条意图或被改写的键。
func material(c application.Claim) (publicationTarget, error) {
	var t publicationTarget
	if c.Receipt.Version == nil || c.Intent.Key != c.Receipt.ID || !publicationID.MatchString(c.Intent.Key) ||
		c.Caller == "" || c.Scope.Tenant == "" || c.Scope.Environment == "" || c.Receipt.Kind != "PUBLISH" {
		return t, domain.ErrInput
	}
	t = publicationTarget{c.Intent.Target, c.Receipt.Workflow, *c.Receipt.Version,
		c.Intent.Definition, c.Intent.Manifest}
	if !publicationID.MatchString(t.Target) || !publicationID.MatchString(t.Workflow) ||
		!publicationID.MatchString(t.Version) || !publicationDigest.MatchString(t.Definition) ||
		!publicationDigest.MatchString(t.Manifest) {
		return publicationTarget{}, domain.ErrInput
	}
	return t, nil
}

// Submit 先解析不可变批准计划，再以原键调用既有绑定操作入口。
// 解析成功不是提交授权；写入口仍须核对代次、批准消费和委托有效性。
func (p *PublicationHTTP) Submit(ctx context.Context, c application.Claim) (application.Handoff, error) {
	target, err := material(c)
	if err != nil {
		return application.Handoff{}, err
	}
	var plan publicationPlan
	if err = p.post(ctx, c, "resolve", resolvePublicationPath, "", target, 200, &plan); err != nil {
		return application.Handoff{}, err
	}
	if plan.publicationTarget != target || !publicationID.MatchString(plan.Binding) ||
		plan.Binding == "." || plan.Binding == ".." || !publicationID.MatchString(plan.Approval) ||
		!publicationDigest.MatchString(plan.InputDigest) || plan.Generation == nil || *plan.Generation < 0 {
		return application.Handoff{}, domain.ErrUnavailable
	}
	return p.submitPlan(ctx, c, plan)
}

// publicationAccepted 表示治理写入口的正式 202 信封；Location 必须指向同一操作。
type publicationAccepted struct {
	Operation string `json:"operation_id"`
	Approval  string `json:"approval_id"`
	State     string `json:"state"`
	Status    string `json:"status"`
	Receipts  []struct {
		Target string `json:"target_ref"`
		State  string `json:"state"`
	} `json:"receipts"`
}

// submitPlan 仅传入原发布写入口规定的三项批准材料，不增加平行发布路径。
func (p *PublicationHTTP) submitPlan(ctx context.Context, c application.Claim, plan publicationPlan) (
	application.Handoff, error) {
	input := struct {
		Approval   string `json:"approval_id"`
		Digest     string `json:"input_digest"`
		Generation int64  `json:"expected_generation"`
	}{plan.Approval, plan.InputDigest, *plan.Generation}
	var output publicationAccepted
	path := "/internal/v1/bindings/" + url.PathEscape(plan.Binding) + "/operations"
	if err := p.post(ctx, c, "submit", path, c.Intent.Key, input, 202, &output); err != nil {
		return application.Handoff{}, err
	}
	// AUTHORIZING 不证明批准已消费；失败、未知或不一致的信封留待查证。
	if !publicationID.MatchString(output.Operation) || output.Approval != plan.Approval ||
		output.State != output.Status || output.Receipts == nil {
		return application.Handoff{}, domain.ErrUnavailable
	}
	switch output.State {
	case "QUEUED", "APPLYING", "VERIFYING", "RECONCILING", "SUCCEEDED", "FAILED":
		return application.Handoff{State: "CONFIRMED", Ref: output.Operation}, nil
	default:
		return application.Handoff{}, domain.ErrUnavailable
	}
}

// Lookup 不重新解析目标或猜测操作 ID；普通 HTTP 失败不能解释为未登记。
func (p *PublicationHTTP) Lookup(ctx context.Context, c application.Claim) (application.Handoff, error) {
	target, err := material(c)
	if err != nil {
		return application.Handoff{}, err
	}
	input := struct {
		publicationTarget
		Key string `json:"downstream_key"`
	}{target, c.Intent.Key}
	var output struct {
		Decision  string          `json:"decision"`
		Operation json.RawMessage `json:"operation_id"`
	}
	if err = p.post(ctx, c, "lookup", lookupPublicationPath, "", input, 200, &output); err != nil {
		return application.Handoff{}, err
	}
	// 判定与操作引用必须同时满足契约，缺字段或冲突均保持未知。
	if output.Decision == "ACCEPTED" {
		var ref string
		if domain.Decode(output.Operation, &ref) == nil && publicationID.MatchString(ref) {
			return application.Handoff{State: "CONFIRMED", Ref: ref}, nil
		}
	} else if string(bytes.TrimSpace(output.Operation)) == "null" {
		switch output.Decision {
		case "NOT_ACCEPTED":
			return application.Handoff{State: "REJECTED"}, nil
		case "ABSENT":
			return application.Handoff{State: "ABSENT"}, nil
		case "UNKNOWN":
			return application.Handoff{State: "UNKNOWN"}, nil
		}
	}
	return application.Handoff{}, domain.ErrUnavailable
}

// post 不缓存授权、不跟随重定向、不自动重放请求；响应解析限制大小并拒绝重复 JSON 键。
// 错误正文和凭据不写入日志，避免在恢复循环中泄漏原员工委托。
func (p *PublicationHTTP) post(ctx context.Context, c application.Claim, action, path, key string,
	input any, status int, output any) error {
	token, delegation, err := p.credentials.ForPublication(ctx, c, action)
	if err != nil || !validPublicationCredential(token) || !validPublicationCredential(delegation) {
		return domain.ErrAuthUnavailable
	}
	body, err := json.Marshal(input)
	if err != nil {
		return domain.ErrInput
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.base+path, bytes.NewReader(body))
	if err != nil {
		return domain.ErrUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Task-Delegation", delegation)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := doTraced(&p.client, req, "governance workflow publication "+action)
	if err != nil {
		return domain.ErrUnavailable
	}
	defer resp.Body.Close()
	return decodePublication(resp, status, output)
}

// validPublicationCredential 仅验证安全的传输形状，不在本地推测签名或权限。
func validPublicationCredential(s string) bool {
	return s != "" && len(s) <= 8192 && !strings.ContainsAny(s, " \t\r\n,")
}

// decodePublication 只接受指定成功状态和完整业务信封；404 等全部保持待核对。
func decodePublication(resp *http.Response, status int, output any) error {
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || resp.StatusCode != status {
		return domain.ErrUnavailable
	}
	const limit = 32 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var envelope struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > limit || domain.Decode(raw, &envelope) != nil || envelope.Code == nil ||
		*envelope.Code != 0 || envelope.Message != "success" || len(envelope.Data) == 0 ||
		envelope.Data[0] != '{' || domain.Decode(envelope.Data, output) != nil {
		return domain.ErrUnavailable
	}
	// Location 只是操作引用，不能被跟随到第三方地址；与正文冲突时保持待核对。
	if accepted, ok := output.(*publicationAccepted); ok {
		location := "/internal/v1/operations/" + url.PathEscape(accepted.Operation)
		if len(resp.Header.Values("Location")) != 1 || resp.Header.Get("Location") != location {
			return domain.ErrUnavailable
		}
	}
	return nil
}
