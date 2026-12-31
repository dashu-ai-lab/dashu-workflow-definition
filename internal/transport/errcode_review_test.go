package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

func TestRegisteredErrorsCarryCodeAndDescription(t *testing.T) {
	cases := make([]struct {
		name   string
		err    error
		status int
		code   int
	}, 0, len(registeredErrors))
	for _, entry := range registeredErrors {
		cases = append(cases, struct {
			name   string
			err    error
			status int
			code   int
		}{entry.message, entry.err, entry.status, entry.code})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeError(rec, tc.err)
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.status || body["code"] != float64(tc.code) ||
				body["message"] == "" || body["data"] != nil {
				t.Fatalf("异常返回须带码与描述：status=%d body=%v", rec.Code, body)
			}
			if tc.code/1000 != tc.status {
				t.Fatalf("floor(code/1000)!=HTTP：%d/%d", tc.code, tc.status)
			}
			if tc.status == http.StatusUnauthorized &&
				rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("401 缺少 WWW-Authenticate")
			}
		})
	}
}

func TestErrorPropagationFailsClosed(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   int
	}{
		{"跨层包装沿用原码", fmt.Errorf("上层原因: %w", domain.ErrState), 409, 409001},
		{"未知编号收敛不回显", errors.New("上游原始错误"), 500, 500001},
		{"具名哨兵精确映射", domain.ErrVersion, 404, 404002},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeError(rec, tc.err)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(),
				fmt.Sprintf(`"code":%d`, tc.code)) {
				t.Fatalf("状态=%d 正文=%s", rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "上游原始错误") ||
				strings.Contains(rec.Body.String(), "上层原因") {
				t.Fatal("原因链不得出现在响应正文")
			}
		})
	}
}
