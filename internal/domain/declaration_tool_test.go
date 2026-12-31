package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	toolActionSchemaFixture = `{"type":"object","additionalProperties":false,` +
		`"properties":{"q":{"type":"integer"}},"required":["q"]}`
	toolNodeFixture = `{"tool_action_ref":{"resource_id":"res-1","version":"1","action":"run"},` +
		`"credential_ref":"managed_conn","inputs":{"q":{"literal":1}}}`
)

// toolAuthorityFake 只注入动作契约与现时批准结论，不持有真实密钥或资源目录。
type toolAuthorityFake struct {
	schemaErr, approveErr error
	credential            string
	ref                   ToolActionRef
}

func (f *toolAuthorityFake) ActionSchema(ref ToolActionRef) (json.RawMessage, error) {
	f.ref = ref
	return json.RawMessage(toolActionSchemaFixture), f.schemaErr
}

func (f *toolAuthorityFake) Approve(_ ToolActionRef, credential string) error {
	f.credential = credential
	return f.approveErr
}

// 工具、动作与资源版本在搭建期锁定；凭据只以受管引用绑定。
func TestValidateToolNodeLocksAndForm(t *testing.T) {
	for _, tt := range []struct {
		name, node string
		authority  *toolAuthorityFake
		want       error
	}{
		{"固定动作合法节点", toolNodeFixture, &toolAuthorityFake{}, nil},
		{"权威缺失", toolNodeFixture, nil, ErrUnavailable},
		{"未知扩展字段", `{"tool_action_ref":{"resource_id":"res-1","version":"1",` +
			`"action":"run"},"credential_ref":"managed_conn","inputs":{},"extra":1}`,
			&toolAuthorityFake{}, ErrInput},
		{"真实密钥进入 DSL", strings.Replace(toolNodeFixture, "managed_conn", "sk-live", 1),
			&toolAuthorityFake{}, ErrInput},
		{"凭据引用被变量替换", `{"tool_action_ref":{"resource_id":"res-1","version":"1",` +
			`"action":"run"},"credential_ref":{"var":["a","b"]},"inputs":{}}`,
			&toolAuthorityFake{}, ErrInput},
		{"动作引用被变量替换", `{"tool_action_ref":{"var":["a","b"]},` +
			`"credential_ref":"managed_conn","inputs":{}}`, &toolAuthorityFake{}, ErrInput},
		{"暂缺资源版本", strings.Replace(toolNodeFixture, `"version":"1"`, `"version":""`, 1),
			&toolAuthorityFake{}, ErrInput},
		{"缺必填表单参数", `{"tool_action_ref":{"resource_id":"res-1","version":"1",` +
			`"action":"run"},"credential_ref":"managed_conn","inputs":{}}`,
			&toolAuthorityFake{}, ErrInput},
		{"未登记表单参数", `{"tool_action_ref":{"resource_id":"res-1","version":"1",` +
			`"action":"run"},"credential_ref":"managed_conn","inputs":{"z":{"literal":1}}}`,
			&toolAuthorityFake{}, ErrInput},
		{"参数绑定命中锁定字段", `{"tool_action_ref":{"resource_id":"res-1",` +
			`"version":"1","action":"run"},"credential_ref":"managed_conn",` +
			`"inputs":{"q":{"var":["upstream","credential_ref"]}}}`,
			&toolAuthorityFake{}, ErrInput},
		{"动作契约未知", toolNodeFixture, &toolAuthorityFake{schemaErr: ErrUnavailable}, ErrUnavailable},
		{"现时授权未通过", toolNodeFixture, &toolAuthorityFake{approveErr: ErrDenied}, ErrDenied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var authority ToolAuthority
			if tt.authority != nil {
				authority = tt.authority
			}
			summary, err := ValidateToolNode(json.RawMessage(tt.node), authority)
			if !errors.Is(err, tt.want) {
				t.Fatalf("工具节点判定不符：got %v want %v", err, tt.want)
			}
			if tt.want != nil {
				return
			}
			if summary.ToolAction.ResourceID != "res-1" || summary.ToolAction.Version != "1" ||
				summary.ToolAction.Action != "run" || len(summary.ParamNames) != 1 ||
				summary.ParamNames[0] != "q" || summary.SchemaDigest == "" ||
				strings.Contains(fmt.Sprint(summary), "managed_conn") {
				t.Fatal("工具节点投影泄露凭据引用或未锁定精确版本")
			}
			if tt.authority.credential != "managed_conn" {
				t.Fatal("现时授权未收到受管凭据引用")
			}
		})
	}
}

// 运行期上游输入不得改工具、动作、资源版本或凭据。
func TestRejectRuntimeSwitch(t *testing.T) {
	for _, tt := range []struct {
		name, node string
		upstream   map[string]json.RawMessage
		want       error
	}{
		{"合法业务参数", toolNodeFixture,
			map[string]json.RawMessage{"q": json.RawMessage(`{"var":["upstream","total"]}`)}, nil},
		{"锁定字段进入上游", toolNodeFixture,
			map[string]json.RawMessage{"tool": json.RawMessage(`{"literal":1}`)}, ErrInput},
		{"变量出口命中凭据", toolNodeFixture,
			map[string]json.RawMessage{"q": json.RawMessage(`{"var":["upstream","credential_ref"]}`)},
			ErrInput},
		{"object 成员命中动作", toolNodeFixture,
			map[string]json.RawMessage{"q": json.RawMessage(`{"object":{"action":{"literal":1}}}`)},
			ErrInput},
		{"非对象节点", `[]`, nil, ErrInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := RejectRuntimeSwitch(json.RawMessage(tt.node), tt.upstream); !errors.Is(err, tt.want) {
				t.Fatalf("运行期切换判定不符：got %v want %v", err, tt.want)
			}
		})
	}
}

// 未获批准、结果未知、显式 null 与重试都失败关闭，不伪造成功输出。
func TestEvaluateToolTrialFailsClosed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		result TrialResult
		want   error
	}{
		{"批准且结论明确", TrialResult{State: trialApproved,
			Output: json.RawMessage(`{"ok":true}`)}, nil},
		{"结果未知", TrialResult{State: trialUnknown}, ErrUnavailable},
		{"调用失败", TrialResult{State: trialFailed}, ErrCondition},
		{"未知状态", TrialResult{State: "OTHER"}, ErrInput},
		{"盲目重试", TrialResult{State: trialApproved, Retries: 1,
			Output: json.RawMessage(`{"ok":true}`)}, ErrState},
		{"显式 null 不作空结果", TrialResult{State: trialApproved,
			Output: json.RawMessage(`null`)}, ErrUnavailable},
		{"缺输出", TrialResult{State: trialApproved}, ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := EvaluateToolTrial(tt.result)
			if !errors.Is(err, tt.want) {
				t.Fatalf("试运行结算不符：got %v want %v", err, tt.want)
			}
			if tt.want == nil && string(out) != `{"ok":true}` {
				t.Fatal("批准后的输出被改写或伪造")
			}
			if tt.want != nil && out != nil {
				t.Fatal("失败关闭时仍返回可引用输出")
			}
		})
	}
}
