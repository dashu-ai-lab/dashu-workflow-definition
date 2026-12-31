package transport

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const (
	targetOpenAPIFile = "../../openapi.workflow-definition.target.v1.yaml"
	w1OpenAPIFile     = "../../openapi.workflow-definition.v1.yaml"
)

type openAPIOperation struct{ method, path string }

var (
	pathLine      = regexp.MustCompile(`^  (/internal/v1[^:]*):\s*$`)
	methodLine    = regexp.MustCompile(`^    (get|put|post|patch|delete):\s*$`)
	operationLine = regexp.MustCompile(`^\s*operationId:\s*(\S+)`)
	topLevelLine  = regexp.MustCompile(`^[a-zA-Z]`)
)

// openAPIText 读取仓内只读 OpenAPI；文件缺失即视为目录对照无法复验。
func openAPIText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// openAPIOperations 按缩进解析路径、方法与 operationId，不依赖额外 YAML 库。
func openAPIOperations(text string) (map[string]openAPIOperation, []string) {
	ops, ids := map[string]openAPIOperation{}, []string{}
	path, method := "", ""
	for _, line := range strings.Split(text, "\n") {
		// 顶层键（如 x-w1-joint-review）结束 paths 段，避免评审操作覆盖路径操作。
		if topLevelLine.MatchString(line) {
			path, method = "", ""
		}
		if m := pathLine.FindStringSubmatch(line); m != nil {
			path, method = m[1], ""
			continue
		}
		if m := methodLine.FindStringSubmatch(line); m != nil {
			method = strings.ToUpper(m[1])
			continue
		}
		if m := operationLine.FindStringSubmatch(line); m != nil {
			ids = append(ids, m[1])
			if path != "" && method != "" {
				ops[m[1]] = openAPIOperation{method, path}
			}
		}
	}
	return ops, ids
}

func TestContractCatalogStatuses(t *testing.T) {
	seenID, seenRoute := map[string]bool{}, map[string]bool{}
	w1, increment := 0, 0
	for _, e := range contractCatalog() {
		t.Run(e.operationID, func(t *testing.T) {
			if e.method == "" || e.path == "" || e.operationID == "" ||
				e.design == "" || e.target == "" || e.candidate == "" {
				t.Fatal("目录六列存在空缺")
			}
			if !strings.HasPrefix(e.path, internalPath) {
				t.Fatal("路径缺少 /internal/v1 前缀")
			}
			if e.design != designApproved && e.design != designLater {
				t.Fatal("设计评审取值未受控")
			}
			if e.target != targetPending && e.target != targetNotApplicable {
				t.Fatal("目标联调只能待验收或首期不适用")
			}
			if e.candidate != candidateW1 && e.candidate != candidateIncrement &&
				e.candidate != candidateFirstPhase {
				t.Fatal("候选开关取值未受控")
			}
			if e.w1 != (e.candidate == candidateW1) {
				t.Fatal("W1 分组与候选开关不一致")
			}
			if contractFirstPhaseDisabled(e.operationID) != (e.operationID == firstPhaseOperation) {
				t.Fatal("首期禁用项判定不唯一")
			}
			if contractW1(e.operationID) != e.w1 || contractTargetOnly(e.operationID) == e.w1 {
				t.Fatal("W1／目标增量分组互斥性失败")
			}
			if contractManagedAdapter(e.operationID) && e.target != targetPending {
				t.Fatal("受管适配被用来推导内部联调状态")
			}
		})
		if seenID[e.operationID] || seenRoute[e.method+" "+e.path] {
			t.Fatalf("目录重复：%s %s", e.method, e.path)
		}
		seenID[e.operationID], seenRoute[e.method+" "+e.path] = true, true
		if e.w1 {
			w1++
		} else {
			increment++
		}
	}
	if w1 != 11 || increment != 21 || len(seenID) != 32 {
		t.Fatalf("目录分组错误：W1=%d 增量=%d 总数=%d", w1, increment, len(seenID))
	}
}

func TestContractCatalogAgainstOpenAPI(t *testing.T) {
	target, targetIDs := openAPIOperations(openAPIText(t, targetOpenAPIFile))
	w1, w1IDs := openAPIOperations(openAPIText(t, w1OpenAPIFile))
	if len(targetIDs) != 33 || len(target) != 32 {
		t.Fatalf("目标 OpenAPI operationId=%d 路径操作=%d", len(targetIDs), len(target))
	}
	if len(w1IDs) != 12 || len(w1) != 11 {
		t.Fatalf("W1 OpenAPI operationId=%d 路径操作=%d", len(w1IDs), len(w1))
	}
	for _, e := range contractCatalog() {
		t.Run(e.operationID, func(t *testing.T) {
			got, ok := target[e.operationID]
			if !ok || got.method != e.method || got.path != e.path {
				t.Fatalf("目标 OpenAPI 不匹配：%+v", got)
			}
			base, ok := w1[e.operationID]
			if e.w1 && (!ok || base.method != e.method || base.path != e.path) {
				t.Fatalf("W1 OpenAPI 不匹配：%+v", base)
			}
			if !e.w1 && ok {
				t.Fatal("目标增量误入 W1 基线文件")
			}
		})
	}
	for _, file := range []string{targetOpenAPIFile, w1OpenAPIFile} {
		t.Run(file, func(t *testing.T) {
			text := openAPIText(t, file)
			if !strings.Contains(text, "x-w1-joint-review:") ||
				!strings.Contains(text, "reviewOperation:") ||
				!strings.Contains(text, "status: candidate-not-enabled") {
				t.Fatal("额外 operationId 应来自未启用的对账评审操作")
			}
		})
	}
}

func TestContractPublicCatalogIndependence(t *testing.T) {
	for _, tt := range []struct {
		id      string
		adapter bool
	}{
		{"createDefinition", false}, {"listWorkflowDefinitions", true},
		{"getWorkflowDefinition", false}, {"getWorkflowDraft", true},
		{"replaceWorkflowDraft", true}, {"validateWorkflowDraft", false},
		{"createWorkflowVersion", false}, {"listWorkflowVersions", false},
		{"getWorkflowVersion", false}, {"submitWorkflowPublication", false},
		{"getWorkflowDefinitionOperation", false},
	} {
		t.Run(tt.id, func(t *testing.T) {
			if !contractPublicOperation(tt.id) {
				t.Fatal("公开 §42A 白名单缺项")
			}
			if contractManagedAdapter(tt.id) != tt.adapter {
				t.Fatal("三项受管适配清单不符")
			}
			if tt.id == "createDefinition" {
				if _, ok := contractEntryByID(tt.id); ok {
					t.Fatal("公开标识不得混入内部目录")
				}
				return
			}
			e, ok := contractEntryByID(tt.id)
			if !ok || !e.w1 || e.target != targetPending {
				t.Fatal("公开目录或适配配置不得推导内部状态为通过")
			}
		})
	}
	if len(contractPublicW1) != 11 || len(contractManagedAdapters) != 3 {
		t.Fatal("公开 11 项／三项受管适配数量不符")
	}
}
