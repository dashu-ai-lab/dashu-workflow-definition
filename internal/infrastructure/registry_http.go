package infrastructure

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const capabilitiesPath = "/internal/v1/workflow-node-capabilities"
const registryLimit = 100
const registryPages = 16
const registryBodyLimit = 1 << 20

// EngineCredentials 是待生产 Identity 适配器实现的凭据端口。凭据仅用于本次能力查询，
// 由签发域核对受众和委托，不能使用浏览器传入的 Authorization 或伪造服务身份。
type EngineCredentials interface {
	ForCapabilities(context.Context, application.Caller) (string, error)
}

// RegistryHTTP 只访问部署配置指定的引擎 TLS 地址。不会从 DSL、游标或资源引用选择主机，
// 也不跟随重定向，防止受信服务凭据发送到第三方入口。
type RegistryHTTP struct {
	endpoint    url.URL
	client      http.Client
	credentials EngineCredentials
}

// NewRegistryHTTP 要求 HTTPS 根地址和明确的凭据提供端。客户端可注入经批准的 CA/mTLS 配置；
// 禁止动态重定向或带查询、账号、路径前缀的地址，避免绕开固定路径契约。
func NewRegistryHTTP(base string, client *http.Client, credentials EngineCredentials) (*RegistryHTTP, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
		u.RawPath != "" || client == nil || credentials == nil {
		return nil, domain.ErrUnavailable
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	copyClient.Timeout = 5 * time.Second
	u.Path = capabilitiesPath
	return &RegistryHTTP{endpoint: *u, client: copyClient, credentials: credentials}, nil
}

// Read 获取同一修订的全部可见能力。每次重新读回，不缓存正向授权或把旧目录用于封存。
// 超时、跨页漂移、重复项、重复游标及超出明确上限均属于依赖不可用。
func (r *RegistryHTTP) Read(ctx context.Context, c application.Caller) (domain.Registry, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if c.Scope.Tenant == "" || c.Scope.Environment == "" || c.Ref == "" || c.Engine {
		return domain.Registry{}, domain.ErrDenied
	}
	token, err := r.credentials.ForCapabilities(ctx, c)
	if err != nil {
		return domain.Registry{}, err
	}
	if token == "" || len(token) > 8192 || strings.ContainsAny(token, " \t\r\n,") {
		return domain.Registry{}, domain.ErrAuthUnavailable
	}
	result := domain.Registry{Items: []domain.Capability{}}
	seenItems := map[[2]string]bool{}
	seenCursors := map[string]bool{}
	cursor := ""
	for i := 0; i < registryPages; i++ {
		page, err := r.page(ctx, token, cursor)
		if err != nil {
			return domain.Registry{}, err
		}
		if result.Revision == "" {
			result.Revision = page.Revision
		}
		if result.Revision != page.Revision {
			return domain.Registry{}, domain.ErrUnavailable
		}
		for _, item := range page.Items {
			key := [2]string{item.Type, item.Version}
			if seenItems[key] {
				return domain.Registry{}, domain.ErrUnavailable
			}
			seenItems[key] = true
			result.Items = append(result.Items, item)
		}
		if page.Next == nil {
			return result, nil
		}
		cursor = *page.Next
		if cursor == "" || len(cursor) > 2048 || seenCursors[cursor] || len(page.Items) == 0 {
			return domain.Registry{}, domain.ErrUnavailable
		}
		seenCursors[cursor] = true
	}
	return domain.Registry{}, domain.ErrUnavailable
}

// capabilityPage 是单页内部契约表示。Next 的 nil 仅表示上游明确返回 null，遗漏会被解析拒绝。
type capabilityPage struct {
	Revision string
	Items    []domain.Capability
	Next     *string
}

// page 构造受控 GET 请求；唯一动态查询参数是上一页返回的 URL 编码游标。
// 对依赖拒绝和不可用分类，不读取、转发或记录上游错误正文。
func (r *RegistryHTTP) page(ctx context.Context, token, cursor string) (capabilityPage, error) {
	u := r.endpoint
	q := url.Values{"limit": {strconv.Itoa(registryLimit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return capabilityPage{}, domain.ErrUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := doTraced(&r.client, req, "workflow-engine node capabilities")
	if err != nil {
		return capabilityPage{}, domain.ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return capabilityPage{}, domain.ErrAuthUnavailable
	}
	if resp.StatusCode != 200 {
		return capabilityPage{}, domain.ErrUnavailable
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return capabilityPage{}, domain.ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, registryBodyLimit+1))
	if err != nil || len(body) > registryBodyLimit {
		return capabilityPage{}, domain.ErrUnavailable
	}
	return parseCapabilityPage(body)
}

// parseCapabilityPage 先拒绝重复 JSON 键，再消费已声明字段；未来新增可选响应字段可以忽略，
// 但缺少 revision、items、next_cursor 或必要节点描述不得被宽松解码成空目录。
func parseCapabilityPage(raw []byte) (capabilityPage, error) {
	var object map[string]json.RawMessage
	if domain.Decode(raw, &object) != nil {
		return capabilityPage{}, domain.ErrUnavailable
	}
	var response struct {
		Code    *int   `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Revision string              `json:"registry_revision"`
			Items    []domain.Capability `json:"items"`
			Cursor   json.RawMessage     `json:"next_cursor"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Code == nil ||
		*response.Code != 0 || response.Message == "" {
		return capabilityPage{}, domain.ErrUnavailable
	}
	d := response.Data
	if d.Revision == "" || len(d.Revision) > 128 || d.Items == nil ||
		len(d.Items) > registryLimit || len(d.Cursor) == 0 {
		return capabilityPage{}, domain.ErrUnavailable
	}
	var cursor *string
	if json.Unmarshal(d.Cursor, &cursor) != nil {
		return capabilityPage{}, domain.ErrUnavailable
	}
	for _, n := range d.Items {
		if n.Type == "" || n.Version == "" || n.Config == nil || n.Inputs == nil ||
			n.Outputs == nil || n.ResourceKinds == nil ||
			(n.Availability != "AVAILABLE" && n.Availability != "DISABLED") {
			return capabilityPage{}, domain.ErrUnavailable
		}
		var schema map[string]any
		if domain.Decode(n.Config, &schema) != nil || schema == nil {
			return capabilityPage{}, domain.ErrUnavailable
		}
	}
	return capabilityPage{d.Revision, d.Items, cursor}, nil
}

var _ application.NodeRegistryReader = (*RegistryHTTP)(nil)
