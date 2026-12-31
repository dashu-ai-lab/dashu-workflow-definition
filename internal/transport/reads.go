package transport

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// point 是受认证、不可拼装的键集位置，同时绑定筛选、主体和作用域。
type point struct {
	Filter, ID string
	At         time.Time
	Number     int64
}

// page 仅允许调用端点明确登记的参数；重复和空参数不会静默使用默认值。
func page(r *http.Request, permitted ...string) (url.Values, int, error) {
	if err := noBody(r, true); err != nil {
		return nil, 0, err
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, 0, errParam
	}
	ok := map[string]bool{"limit": true, "cursor": true}
	for _, key := range permitted {
		ok[key] = true
	}
	for k, v := range q {
		if !ok[k] || len(v) != 1 || v[0] == "" {
			return nil, 0, errParam
		}
	}
	limit := 50
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
		if err != nil || limit < 1 || limit > 100 || strconv.Itoa(limit) != q.Get("limit") {
			return nil, 0, errParam
		}
	}
	return q, limit, nil
}

// signed 对序列化游标做认证，不将其当作权限凭证；每页仍按当前权限过滤。
func (h Handler) signed(payload []byte) []byte {
	mac := hmac.New(sha256.New, h.CursorKey)
	_, _ = mac.Write(payload)
	return mac.Sum(nil)
}

// point 先验证长度与签名，再使用数据库边界值。游标不接受跨环境或改筛选复用。
func (h Handler) point(raw, filter string) (point, error) {
	if len(h.CursorKey) < 32 {
		return point{}, domain.ErrUnavailable
	}
	if raw == "" {
		return point{Filter: filter}, nil
	}
	if len(raw) > 1024 {
		return point{}, errParam
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(data) <= sha256.Size {
		return point{}, errParam
	}
	p, signature := data[:len(data)-sha256.Size], data[len(data)-sha256.Size:]
	var pt point
	if !hmac.Equal(signature, h.signed(p)) || json.Unmarshal(p, &pt) != nil || pt.Filter != filter {
		return point{}, errParam
	}
	return pt, nil
}

// listResponse 只在存在额外可见元素时签发下一页游标。
func listResponse[T any](w http.ResponseWriter, h Handler, items []T, limit int, get func(T) point) error {
	var cursor *string
	if len(items) > limit {
		p, err := json.Marshal(get(items[limit-1]))
		if err != nil {
			return err
		}
		value := base64.RawURLEncoding.EncodeToString(append(p, h.signed(p)...))
		cursor = &value
		items = items[:limit]
	}
	envelope(w, 200, 0, "success", map[string]any{"items": items, "next_cursor": cursor})
	return nil
}

// definitions 列表不返回草稿数据，也不使用列表标签写草稿。
func (h Handler) definitions(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	q, limit, err := page(r, "owner_ref", "status")
	if err != nil {
		return err
	}
	owner, status := q.Get("owner_ref"), q.Get("status")
	if status == "" {
		status = "ACTIVE"
	}
	if (status != "ACTIVE" && status != "ARCHIVED") || len(owner) > 256 || strings.TrimSpace(owner) != owner {
		return errParam
	}
	filter := domain.Digest([]any{c, "definitions", owner, status})
	pt, err := h.point(q.Get("cursor"), filter)
	if err != nil {
		return err
	}
	items, err := h.Service.DefinitionsList(r.Context(), c, owner, status, pt.At, pt.ID, limit)
	if err != nil {
		return err
	}
	return listResponse(w, h, items, limit, func(v domain.Summary) point {
		return point{Filter: filter, ID: v.ID, At: v.Updated}
	})
}

// versions 只接受确切父流程和用途筛选，不为 Engine 提供“取最新”的变通入口。
func (h Handler) versions(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	q, limit, err := page(r, "purpose")
	if err != nil {
		return err
	}
	id, purpose := r.PathValue("workflow_id"), q.Get("purpose")
	if purpose != "" && purpose != "DEBUG" && purpose != "RELEASE_CANDIDATE" {
		return errParam
	}
	filter := domain.Digest([]any{c, "versions", id, purpose})
	pt, err := h.point(q.Get("cursor"), filter)
	if err != nil {
		return err
	}
	items, err := h.Service.VersionsList(r.Context(), c, id, purpose, pt.Number, limit)
	if err != nil {
		return err
	}
	return listResponse(w, h, items, limit, func(v domain.VersionSummary) point {
		return point{Filter: filter, Number: v.Number}
	})
}

// read 用例统一拒绝未登记的查询参数和请求体。
func read[T any](w http.ResponseWriter, r *http.Request, fn func(context.Context) (T, error)) error {
	if err := noBody(r, false); err != nil {
		return err
	}
	v, err := fn(r.Context())
	if err != nil {
		return err
	}
	envelope(w, 200, 0, "success", v)
	return nil
}

// definition 元数据响应没有草稿 ETag。
func (h Handler) definition(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return read(w, r, func(ctx context.Context) (domain.Summary, error) {
		return h.Service.Definition(ctx, c, r.PathValue("workflow_id"))
	})
}

// draft 仅在成功取得草稿后附加该资源的强标签。
func (h Handler) draft(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return read(w, r, func(ctx context.Context) (domain.Draft, error) {
		d, err := h.Service.DraftRead(ctx, c, r.PathValue("workflow_id"))
		if err == nil {
			w.Header().Set("ETag", d.ETag())
		}
		return d, err
	})
}

// version 根据认证端确认的角色分派，不从请求头选择身份或响应形状。
func (h Handler) version(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	grant := r.Header.Values("X-Workflow-Dispatch-Grant")
	c.DispatchGrant = ""
	if c.Engine {
		if len(grant) != 1 || len(grant[0]) > 1024 || strings.TrimSpace(grant[0]) != grant[0] ||
			grant[0] == "" || strings.ContainsAny(grant[0], "\r\n,\t ") {
			return errParam
		}
		c.DispatchGrant = grant[0]
	} else if len(grant) != 0 {
		return errParam
	}
	if c.Governance {
		return read(w, r, func(ctx context.Context) (application.DebugProjection, error) {
			return h.Service.DebugVersionRead(ctx, c, r.PathValue("workflow_id"), r.PathValue("version_id"))
		})
	}
	return read(w, r, func(ctx context.Context) (domain.Version, error) {
		return h.Service.VersionRead(ctx, c, r.PathValue("workflow_id"), r.PathValue("version_id"))
	})
}

// operation 返回当前本域回执而不是缓存的初始受理响应。
func (h Handler) operation(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return read(w, r, func(ctx context.Context) (domain.Receipt, error) {
		return h.Service.OperationRead(ctx, c, r.PathValue("operation_id"))
	})
}

// parseTrace 生成本跳的 span ID，有效上游 trace ID 和标志位保持不变。
// 未接入批准的 vendor tracestate 处理器前不透传，避免扩散供应商敏感状态。
func parseTrace(r *http.Request, id func() (string, error)) application.Trace {
	p := r.Header.Get("traceparent")
	span, err := traceID(id)
	if err != nil {
		return application.Trace{}
	}
	if len(r.Header.Values("traceparent")) == 1 && tracePattern.MatchString(p) &&
		p[3:35] != strings.Repeat("0", 32) && p[36:52] != strings.Repeat("0", 16) {
		return application.Trace{Parent: "00-" + p[3:35] + "-" + span[:16] + "-" + p[53:55]}
	}
	// 无效父链不能携带旧 tracestate，也不保留来访者提供的部分 ID。
	root, err := traceID(id)
	if err != nil {
		return application.Trace{}
	}
	return application.Trace{Parent: "00-" + root + "-" + span[:16] + "-00"}
}

// traceID 使用注入的随机标识源，拒绝零值和非 UUID 形式，避免产生非法追踪链。
func traceID(id func() (string, error)) (string, error) {
	value, err := id()
	if err != nil {
		return "", err
	}
	if !uuidPattern.MatchString(value) || value == "00000000-0000-0000-0000-000000000000" {
		return "", domain.ErrUnavailable
	}
	return strings.ReplaceAll(value, "-", ""), nil
}
