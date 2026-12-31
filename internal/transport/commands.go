package transport

import (
	"errors"
	"net/http"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// command 集中处理写接口的通用头、严格解码和原回执响应。
func command[T any](w http.ResponseWriter, r *http.Request, conditional bool,
	run func(string, string, T) (application.Replay, error)) error {
	key, tag, err := commandHeaders(r, conditional)
	if err != nil {
		return err
	}
	in, err := body[T](w, r)
	if err != nil {
		return err
	}
	out, err := run(key, tag, in)
	if err != nil {
		return err
	}
	return writeReply(w, out)
}

// create 不从请求体接受租户、调用主体或自定义工作流 ID。
func (h Handler) create(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return command(w, r, false, func(k, _ string, in application.Create) (application.Replay, error) {
		return h.Service.Create(r.Context(), c, k, in)
	})
}

// save 只修改父工作流下唯一的草稿资源。
func (h Handler) save(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return command(w, r, true, func(k, t string, in application.Save) (application.Replay, error) {
		return h.Service.Save(r.Context(), c, r.PathValue("workflow_id"), k, t, in)
	})
}

// seal 的 If-Match 指向父草稿，不解释成版本资源标签。
func (h Handler) seal(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return command(w, r, true, func(k, t string, in application.Seal) (application.Replay, error) {
		return h.Service.Seal(r.Context(), c, r.PathValue("workflow_id"), k, t, in)
	})
}

// publish 返回本域操作 Location，不发送审批成功或发布生效信号。
func (h Handler) publish(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	return command(w, r, false, func(k, _ string, in application.Publish) (application.Replay, error) {
		return h.Service.Publish(r.Context(), c, r.PathValue("workflow_id"), r.PathValue("version_id"), k, in)
	})
}

// validate 是只读业务用例，图诊断返回 200；平台故障用标准错误码。
func (h Handler) validate(w http.ResponseWriter, r *http.Request, c application.Caller) error {
	if len(r.Header.Values("Idempotency-Key"))+len(r.Header.Values("If-Match")) != 0 {
		return errParam
	}
	in, err := body[struct {
		Revision string `json:"revision"`
		Mode     string `json:"mode"`
	}](w, r)
	if err != nil {
		return err
	}
	v, err := h.Service.Validate(r.Context(), c, r.PathValue("workflow_id"), in.Revision, in.Mode)
	if err != nil {
		return err
	}
	envelope(w, 200, 0, "success", v)
	return nil
}

// registeredErrors 只使用项目已登记错误码，内部错误文本从不回传。
var registeredErrors = []struct {
	err          error
	status, code int
	message      string
}{
	{errMissing, 400, 400002, "missing parameter"},
	{errParam, 400, 400003, "invalid parameter"},
	{domain.ErrInput, 400, 400001, "invalid request"},
	{domain.ErrUnauthenticated, 401, 401001, "invalid credentials"},
	{domain.ErrDenied, 403, 403001, "permission denied"},
	{domain.ErrNotFound, 404, 404001, "not found"},
	{domain.ErrVersion, 404, 404002, "version not found"},
	{domain.ErrState, 409, 409001, "definition state conflict"},
	{domain.ErrReplay, 409, 409002, "idempotency key conflict"},
	{domain.ErrCondition, 412, 412001, "draft precondition failed"},
	{domain.ErrAuthUnavailable, 503, 503002, "authorization authority unavailable"},
	{domain.ErrUnavailable, 503, 503003, "required dependency unavailable"},
}

// writeError 对错误链进行分类；默认分支不回显数据库、URL 或凭据。
func writeError(w http.ResponseWriter, err error) {
	for _, e := range registeredErrors {
		if errors.Is(err, e.err) {
			if e.status == 401 {
				w.Header().Set("WWW-Authenticate", "Bearer")
			}
			envelope(w, e.status, e.code, e.message, nil)
			return
		}
	}
	envelope(w, 500, 500001, "internal error", nil)
}
