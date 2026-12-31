package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const codeCompleteConfig = `{"code_language":"python3","code":"return total",` +
	`"outputs":{"total":{"type":"number"}}}`

// codeAuthorityFake 只注入目标环境就绪与按节点隔离事实，不发起网络调用。
type codeAuthorityFake struct {
	known, python, javascript, isolated bool
	failure                             error
	node                                string
}

func (f *codeAuthorityFake) Known() bool           { return f.known }
func (f *codeAuthorityFake) PythonReady() bool     { return f.python }
func (f *codeAuthorityFake) JavaScriptReady() bool { return f.javascript }
func (f *codeAuthorityFake) Isolation(id string) (bool, error) {
	f.node = id
	return f.isolated, f.failure
}

// 保存只校验可保存形状；未知扩展字段与非法语言不得降级忽略。
func TestSaveCodeNodeIncompleteDraft(t *testing.T) {
	for _, tt := range []struct {
		name, config string
		language     string
		want         error
	}{
		{"未完成草稿可保存", `{"code_language":"","code":"","outputs":{}}`, codeLanguagePython, nil},
		{"默认语言与 JavaScript", `{"code_language":"javascript","code":"","outputs":{}}`,
			codeLanguageJavaScript, nil},
		{"未知扩展字段", `{"code_language":"","code":"","outputs":{},"extra":1}`, "", ErrInput},
		{"非法语言", `{"code_language":"ruby","code":"","outputs":{}}`, "", ErrInput},
		{"缺输出声明键", `{"code_language":"","code":""}`, "", ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			summary, err := SaveCodeNode(json.RawMessage(tt.config))
			if !errors.Is(err, tt.want) {
				t.Fatalf("保存形状判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if summary.Language != tt.language || summary.Digest == "" ||
				strings.Contains(fmt.Sprint(summary), "return") {
				t.Fatal("保存投影泄漏源码或未按缺省语言计算摘要")
			}
		})
	}
}

// 校验路径拒绝空源码、缺输出声明、类型错误、未绑定输入与伪造的下游输出。
func TestValidateCodeNodeRejectsIncompleteGraph(t *testing.T) {
	inputs := map[string]json.RawMessage{"q": json.RawMessage(`{"literal":1}`)}
	for _, tt := range []struct {
		name, config string
		inputs       map[string]json.RawMessage
		downstream   []string
		want         error
	}{
		{"完整节点", codeCompleteConfig, inputs, []string{"total"}, nil},
		{"空源码", `{"code_language":"python3","code":"",` +
			`"outputs":{"total":{"type":"number"}}}`, inputs, nil, ErrInput},
		{"缺输出声明", `{"code_language":"python3","code":"return 1","outputs":{}}`,
			inputs, nil, ErrInput},
		{"输出类型不在基本集合", `{"code_language":"python3","code":"return 1",` +
			`"outputs":{"total":{"type":"vector"}}}`, inputs, nil, ErrInput},
		{"未绑定输入", codeCompleteConfig,
			map[string]json.RawMessage{"q": json.RawMessage(`{"var":["a"]}`)}, nil, ErrInput},
		{"伪造下游输出", codeCompleteConfig, inputs, []string{"result"}, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			summary, err := ValidateCodeNode(json.RawMessage(tt.config), tt.inputs, tt.downstream)
			if !errors.Is(err, tt.want) {
				t.Fatalf("校验判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if len(summary.OutputNames) != 1 || summary.OutputNames[0] != "total" ||
				strings.Contains(fmt.Sprint(summary), "return total") {
				t.Fatal("校验投影泄露源码或未给出具名输出")
			}
		})
	}
}

// 源码与语言参与摘要；规范化输出声明保证键顺序不影响结果。
func TestCodeNodeDigestCoversSourceAndLanguage(t *testing.T) {
	other := `{"code_language":"javascript","code":"return total",` +
		`"outputs":{"total":{"type":"number"}}}`
	changed := `{"code_language":"python3","code":"return total + 1",` +
		`"outputs":{"total":{"type":"number"}}}`
	base, err := SaveCodeNode(json.RawMessage(codeCompleteConfig))
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, config string
		same         bool
	}{
		{"同语言同源码", codeCompleteConfig, true},
		{"切换语言", other, false},
		{"修改源码", changed, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SaveCodeNode(json.RawMessage(tt.config))
			if err != nil {
				t.Fatal(err)
			}
			if (got.Digest == base.Digest) != tt.same {
				t.Fatal("源码或语言未参与定义摘要")
			}
		})
	}
}

// 双语言同一可用性；仅单语言就绪、隔离未通过或事实未知都失败关闭。
func TestCodeEnvironmentAvailability(t *testing.T) {
	for _, tt := range []struct {
		name       string
		authority  *codeAuthorityFake
		want       string
		wantReason bool
		wantErr    error
	}{
		{"权威缺失", nil, "", false, ErrAuthUnavailable},
		{"事实未知", &codeAuthorityFake{}, "", false, ErrAuthUnavailable},
		{"仅单语言就绪", &codeAuthorityFake{known: true, python: true, isolated: true},
			availabilityDisabled, true, nil},
		{"隔离未通过", &codeAuthorityFake{known: true, python: true, javascript: true},
			availabilityDisabled, true, nil},
		{"双语言与隔离齐备", &codeAuthorityFake{known: true, python: true,
			javascript: true, isolated: true}, availabilityEnabled, false, nil},
		{"隔离结果未知", &codeAuthorityFake{known: true, python: true, javascript: true,
			failure: ErrAuthUnavailable}, "", false, ErrAuthUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var authority CodeAuthority
			if tt.authority != nil {
				authority = tt.authority
			}
			got, err := CodeEnvironmentAvailability("node-a", authority)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("可用性失败语义不符：got %v want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if got.Availability != tt.want || !got.SandboxRequired ||
				(got.Reason != "") != tt.wantReason {
				t.Fatalf("可用性未按双语言同一档收敛：%+v", got)
			}
			if tt.authority != nil && tt.authority.node != "node-a" {
				t.Fatal("独立沙箱未按节点尝试")
			}
		})
	}
}
