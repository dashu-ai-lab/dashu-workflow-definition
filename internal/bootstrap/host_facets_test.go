package bootstrap

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// facetsHandler 只暴露未装配操作的固定分类，不注册候选或业务可用路由。
type facetsHandler struct{}

func (facetsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if strings.Contains(r.URL.Path, "/deprecations") {
		http.NotFound(w, r)
		return
	}
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`{"code":503002,"message":"authorization authority unavailable","data":null}`))
}

func TestHostFacets(t *testing.T) {
	runtime := Runtime{Handler: facetsHandler{}}
	handler := runtime.hostHandler()
	cases := []struct {
		name, path, wantBody string
		wantStatus           int
	}{
		{"健康检查", "/healthz", "", http.StatusOK},
		{"就绪未装配权威", "/readyz", "", http.StatusServiceUnavailable},
		{"未装配操作", "/internal/v1/workflow-definitions", "503002", http.StatusServiceUnavailable},
		{"首期禁用入口未注册", "/internal/v1/workflow-components/x/versions/1/deprecations",
			"404 page not found", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if rec.Code != tc.wantStatus {
				t.Fatalf("状态 %d，期望 %d", rec.Code, tc.wantStatus)
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Fatalf("Cache-Control=%q", got)
			}
			if tc.wantBody != "" && !strings.Contains(rec.Body.String(), tc.wantBody) {
				t.Fatalf("正文 %q 缺少 %q", rec.Body.String(), tc.wantBody)
			}
			if tc.wantBody == "" && rec.Body.Len() != 0 {
				t.Fatalf("就绪接口不得回显数据库错误：%q", rec.Body.String())
			}
		})
	}
}
