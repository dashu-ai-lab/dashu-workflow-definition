package transport

import (
	"encoding/json"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
)

var deprecationRegistration = regexp.MustCompile(`Handle(?:Func)?\([^\n]*deprecations`)

func TestFirstPhaseFlagInTargetOpenAPI(t *testing.T) {
	text := openAPIText(t, targetOpenAPIFile)
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"开关为 false", strings.Contains(text, firstPhaseFlagOff)},
		{"开关未被提级", !strings.Contains(text, firstPhaseFlagKey+": true")},
		{"目标操作保留在文件", strings.Contains(text, "operationId: "+firstPhaseOperation)},
		{"开关只出现一次", strings.Count(text, firstPhaseFlagOff) == 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.want {
				t.Fatal("目标 OpenAPI 首期开关断言失败")
			}
		})
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.Contains(line, "operationId: "+firstPhaseOperation) {
			continue
		}
		if i+1 >= len(lines) || !strings.Contains(lines[i+1], firstPhaseFlagOff) {
			t.Fatal("false 开关未绑定在线下架操作")
		}
	}
}

func TestFirstPhaseNoRouteRegistration(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, dir := range []string{"cmd", "internal"} {
		t.Run(dir, func(t *testing.T) {
			walk := func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") ||
					strings.HasSuffix(path, "_test.go") {
					return err
				}
				data, readErr := os.ReadFile(path)
				if readErr != nil {
					return readErr
				}
				if deprecationRegistration.MatchString(string(data)) {
					t.Errorf("发现首期禁用入口注册：%s", path)
				}
				return nil
			}
			err := filepath.WalkDir(filepath.Join(root, dir), walk)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFirstPhaseEntryAndUnaffectedRoutes(t *testing.T) {
	e, ok := contractEntryByID(firstPhaseOperation)
	if !ok || e.w1 || e.design != designLater || e.target != targetNotApplicable ||
		e.candidate != firstPhaseFlagOff || !strings.HasSuffix(e.path, firstPhaseSuffix) {
		t.Fatal("首期禁用目录条目状态不符")
	}
	before := contractCatalog()
	for _, tt := range []struct {
		name, method, path string
		registered         bool
	}{
		{"在线下架", "POST", comp + firstPhaseSuffix, false},
		{"登记", "POST", defs, true},
		{"读取", "GET", def, true},
		{"封存", "POST", vers, true},
		{"历史精确读取", "GET", ver, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler{Service: application.Service{Auth: &rejectAuthority{}, ID: staticID}}
			r := httptest.NewRequest(tt.method, tt.path, nil)
			r.Header.Set("Authorization", "Bearer unavailable")
			w := httptest.NewRecorder()
			h.New().ServeHTTP(w, r)
			if tt.registered {
				assertError(t, w, 503, 503002)
				return
			}
			var body map[string]any
			if w.Code != 404 || json.Unmarshal(w.Body.Bytes(), &body) == nil {
				t.Fatalf("禁用入口应返回未注册路径错误：%d %s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != cacheControlNoStore ||
				w.Header().Get(requestIDHeader) != testID {
				t.Fatal("未注册路径仍应写公共响应头")
			}
		})
	}
	if !reflect.DeepEqual(before, contractCatalog()) {
		t.Fatal("禁用入口请求改变了目录状态或修订标注")
	}
}

func TestFirstPhaseNoMaintenanceGrant(t *testing.T) {
	typ := reflect.TypeOf(application.Caller{})
	for _, name := range []string{"Maintainer", "Maintenance", "Deprecator", "Admin"} {
		t.Run(name, func(t *testing.T) {
			if _, ok := typ.FieldByName(name); ok {
				t.Fatal("首期禁用入口不应获得专用维护身份调用权")
			}
		})
	}
	if !contractFirstPhaseDisabled(firstPhaseOperation) ||
		contractFirstPhaseDisabled("getWorkflowComponentVersion") {
		t.Fatal("首期禁用判定应只覆盖在线下架一项")
	}
}
