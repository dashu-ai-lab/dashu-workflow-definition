package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const debugObjectIdentityAudience = "workflow-debug-object-authority"
const debugObjectIdentityIssuePath = "/internal/v1/identity/workflow-debug-object-credentials"

// DebugObjectIdentityHTTP 将当前已验证原委托交给 Identity 交换下一跳凭据；不向 Governance 发送原 token。
type DebugObjectIdentityHTTP struct {
	endpoint string
	client   http.Client
}

var _ DebugObjectCredentials = (*DebugObjectIdentityHTTP)(nil)

// NewDebugObjectIdentityHTTP 只接受显式 HTTPS Identity 根及部署提供的 Definition mTLS 客户端。
// 拒绝携带用户信息、查询参数或路径的 origin，避免下一跳凭据被发送到非预期端点。
func NewDebugObjectIdentityHTTP(origin string, client *http.Client) (*DebugObjectIdentityHTTP, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		u.RawPath != "" || (u.Path != "" && u.Path != "/") || client == nil {
		return nil, domain.ErrAuthUnavailable
	}
	// 拷贝客户端并禁用 Cookie 与重定向，防止凭据交换被中间跳转劫持或意外持久化。
	c := *client
	c.Jar, c.Timeout = nil, 3*time.Second
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	u.Path = debugObjectIdentityIssuePath
	return &DebugObjectIdentityHTTP{u.String(), c}, nil
}

// ForDebugObject 以当前已验真的原委托向 Identity 交换绑定确切版本的短时凭据。
// 请求体只包含受众、原凭据与确切工作流/版本，不携带自报员工或作用域，避免越权换发。
func (a *DebugObjectIdentityHTTP) ForDebugObject(ctx context.Context, original string, s domain.Scope,
	employee, workflow, version string) (string, error) {
	if len(original) > 4096 || !draftCredentialPattern.MatchString(original) ||
		!debugIdentityUUID.MatchString(workflow) || !debugIdentityUUID.MatchString(version) ||
		!draftIdentityRef.MatchString(s.Tenant) || !draftIdentityRef.MatchString(s.Environment) ||
		!draftIdentityRef.MatchString(employee) {
		return "", domain.ErrAuthUnavailable
	}
	// 员工与作用域只由原签名委托及当前会话确定，治理回执再独立核对，不接受调用方自报。
	body, err := json.Marshal(map[string]string{"audience": debugObjectIdentityAudience,
		"credential": original, "workflow_id": workflow, "version_id": version})
	if err != nil {
		return "", domain.ErrAuthUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", domain.ErrAuthUnavailable
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := doTraced(&a.client, req, "identity debug object exchange")
	if err != nil {
		return "", domain.ErrAuthUnavailable
	}
	defer resp.Body.Close()
	return decodeDebugObjectCredential(resp, original)
}

// decodeDebugObjectCredential 严格核对平台失败信封，且拒绝回显原委托值。
// 只有单字段的新凭据且格式合法才被采信，防止交换退化为原凭据透传。
func decodeDebugObjectCredential(resp *http.Response, original string) (string, error) {
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return "", domain.ErrAuthUnavailable
	}
	// 多读一字节检测超长正文，避免把被截断的合法响应误当成成功凭据。
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8193))
	var box struct {
		Code    *int            `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > 8192 || domain.Decode(raw, &box) != nil || box.Code == nil || box.Message == "" {
		return "", domain.ErrAuthUnavailable
	}
	// 仅明确的权威拒绝映射为业务拒绝；其余失败信封保持依赖不可用语义。
	if string(box.Data) == "null" &&
		((resp.StatusCode == 403 && *box.Code == 403001) ||
			(resp.StatusCode == 401 && (*box.Code == 401001 || *box.Code == 401002))) {
		return "", domain.ErrDenied
	}
	var data map[string]string
	if resp.StatusCode != 200 || *box.Code != 0 || box.Message != "success" ||
		domain.Decode(box.Data, &data) != nil || len(data) != 1 || len(data["credential"]) > 4096 ||
		!draftCredentialPattern.MatchString(data["credential"]) || data["credential"] == original {
		return "", domain.ErrAuthUnavailable
	}
	return data["credential"], nil
}
