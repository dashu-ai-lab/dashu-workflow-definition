// Package transport 实现 Definition 内部 HTTP v1 契约，不相信来访者自报身份头。
package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"

	"go.opentelemetry.io/otel/trace"
)

// Handler 使用独立游标签名密钥；同一部署的实例须使用相同密钥。
type Handler struct {
	Service   application.Service
	CursorKey []byte
	Tracer    trace.Tracer // 由部署显式注入；缺省只传播追踪头，不导出。
}

var (
	uuidPattern  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	idPattern    = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)
	etagPattern  = regexp.MustCompile(`^"[!-~]+"$`)
	tracePattern = regexp.MustCompile(`^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`)
	errMissing   = errors.New("missing parameter")
	errParam     = errors.New("invalid parameter")
)

// New 注册 11 个内部用例；没有通用网关、运行入口或浏览器公开路由。
func (h Handler) New() http.Handler { return h.handler(false) }

// NewDrafts 只注册 W1 草稿路由；mTLS 对端门禁由 bootstrap 装配，避免裸入口暴露。
func (h Handler) NewDrafts() http.Handler { return h.handler(true) }

func (h Handler) handler(draftOnly bool) http.Handler {
	m := http.NewServeMux()
	b := application.Base
	item := b + "/{workflow_id}"
	m.HandleFunc("GET "+b, h.draftRoute("listWorkflowDefinitions", h.definitions))
	m.HandleFunc("GET "+item+"/draft", h.draftRoute("getWorkflowDraft", h.draft))
	m.HandleFunc("PUT "+item+"/draft", h.draftRoute("replaceWorkflowDraft", h.save))
	if !draftOnly {
		m.HandleFunc("POST "+b, h.route(h.create))
		m.HandleFunc("GET "+item, h.route(h.definition))
		m.HandleFunc("POST "+item+"/validations", h.route(h.validate))
		m.HandleFunc("POST "+item+"/versions", h.route(h.seal))
		m.HandleFunc("GET "+item+"/versions", h.route(h.versions))
		m.HandleFunc("GET "+item+"/versions/{version_id}", h.route(h.version))
		m.HandleFunc("POST "+item+"/versions/{version_id}/publications", h.route(h.publish))
		m.HandleFunc("GET "+application.Operations+"/{operation_id}", h.route(h.operation))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.Header.Get("X-Request-ID")
		if len(r.Header.Values("X-Request-ID")) != 1 || !idPattern.MatchString(id) {
			id, _ = h.Service.ID()
		}
		if id != "" {
			w.Header().Set("X-Request-ID", id)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		trace := parseTrace(r, h.Service.ID)
		trace.RequestID = id
		h.serveTraced(m, w, r.WithContext(application.WithTrace(ctx, trace)))
	})
}

type endpoint func(http.ResponseWriter, *http.Request, application.Caller) error

func (h Handler) draftRoute(operation string, f endpoint) http.HandlerFunc {
	next := h.route(f)
	return func(w http.ResponseWriter, r *http.Request) {
		next(w, r.WithContext(application.WithDraftOperation(r.Context(), operation)))
	}
}

// route 先认证再解析业务请求，且不使用浏览器或代理转来的裸身份头。
func (h Handler) route(f endpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			writeError(w, domain.ErrNotFound)
			return
		}
		header := r.Header.Values("Authorization")
		if len(header) != 1 {
			writeError(w, domain.ErrUnauthenticated)
			return
		}
		scheme, token, ok := strings.Cut(header[0], " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || strings.ContainsAny(token, " \t,") {
			writeError(w, domain.ErrUnauthenticated)
			return
		}
		// 将直接 TLS 对端与匹配的路由绑定，禁止使用代理转来的身份头。
		r = r.WithContext(application.WithRequestIdentity(r.Context(), requestIdentity(r)))
		c, err := h.Service.Auth.Authenticate(r.Context(), token)
		if err != nil {
			writeError(w, err)
			return
		}
		if c.Scope.Tenant == "" || c.Scope.Environment == "" || c.Ref == "" {
			writeError(w, domain.ErrUnauthenticated)
			return
		}
		for _, param := range []string{"workflow_id", "version_id", "operation_id"} {
			v := r.PathValue(param)
			if v != "" && !uuidPattern.MatchString(v) {
				writeError(w, errParam)
				return
			}
		}
		// 原 DEBUG 委托仅留在已认证的当前请求内，供 Identity 签发下一跳专用凭据。
		// 不允许通用 BFF 或 Engine bearer 进入对象判权凭据交换。
		if c.Governance {
			r = r.WithContext(application.WithDebugObjectProof(r.Context(), token))
		}
		if err = f(w, r, c); err != nil {
			writeError(w, err)
		}
	}
}

// body 仅接受指定媒体类型、有限体积和单个 JSON 对象，不在响应回显解析错误或正文。
func body[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v T
	if r.URL.RawQuery != "" {
		return v, errParam
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return v, errParam
	}
	reader := http.MaxBytesReader(w, r.Body, 1<<20)
	raw, err := io.ReadAll(reader)
	if err != nil {
		return v, domain.ErrInput
	}
	if !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return v, domain.ErrInput
	}
	if err = fields[T](raw); err != nil {
		return v, err
	}
	return v, domain.Decode(raw, &v)
}

// fields 按请求 DTO 的 JSON 标签判定必填字段及精确拼写；Go 默认解码会忽略大小写。
// 缺失字段区分于非法值；显式 null 不是省略，也不是任何本服务写入 DTO 的合法值。
func fields[T any](raw []byte) error {
	var object map[string]json.RawMessage
	if err := domain.Decode(raw, &object); err != nil {
		return err
	}
	model := reflect.TypeFor[T]()
	for i := 0; i < model.NumField(); i++ {
		name, option, _ := strings.Cut(model.Field(i).Tag.Get("json"), ",")
		value, present := object[name]
		if !present && option != "omitempty" {
			return errMissing
		}
		if present && string(value) == "null" {
			return domain.ErrInput
		}
		delete(object, name)
	}
	if len(object) != 0 {
		return domain.ErrInput
	}
	return nil
}

// noBody 阻止未定义的读路径请求体；列表自行解析查询参数。
func noBody(r *http.Request, query bool) error {
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || (!query && r.URL.RawQuery != "") {
		return errParam
	}
	return nil
}

// commandHeaders 处理写入条件。标签是单个带引号强标签，不允许列表或通配符。
func commandHeaders(r *http.Request, conditional bool) (key, tag string, err error) {
	keys, tags := r.Header.Values("Idempotency-Key"), r.Header.Values("If-Match")
	if len(keys) == 0 || (conditional && len(tags) == 0) {
		return "", "", errMissing
	}
	if len(keys) != 1 || len(keys[0]) > 256 || strings.TrimSpace(keys[0]) != keys[0] || keys[0] == "" {
		return "", "", errParam
	}
	if !conditional {
		if len(tags) != 0 {
			return "", "", errParam
		}
		return keys[0], "", nil
	}
	if len(tags) != 1 || len(tags[0]) > 160 || !etagPattern.MatchString(tags[0]) ||
		strings.ContainsAny(tags[0][1:len(tags[0])-1], `",`) {
		return "", "", errParam
	}
	return keys[0], tags[0], nil
}

// writeReply 保留存储记录的状态、Location 和 ETag；通用安全头由外层写入。
func writeReply(w http.ResponseWriter, r application.Replay) error {
	if r.ETag != "" {
		w.Header().Set("ETag", r.ETag)
	}
	if r.Location != "" {
		w.Header().Set("Location", r.Location)
	}
	envelope(w, r.Status, 0, "success", r.Data)
	return nil
}

// envelope 在写状态前固定媒体类型并保持统一成功/失败结构。
func envelope(w http.ResponseWriter, status, code int, message string, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	}{code, message, data})
}
