package transport

import (
	"errors"
	"testing"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// 建议档只作开发线判据核对，不把联调建议参数写成生产默认值或放行证据。
func TestContractBoundaryProfile(t *testing.T) {
	for _, tt := range []struct {
		name string
		got  int64
		want int64
	}{
		{"总截止 10,000 ms", int64(contractCutoff), int64(10 * time.Second)},
		{"正文容量 65,536 字节", int64(contractPayloadCap), 65536},
		{"游标 600 秒", int64(contractCursorTTL), int64(600 * time.Second)},
		{"键保留 7 天", int64(contractKeyRetention), int64(7 * 24 * time.Hour)},
		{"游标最长 2,048 字符", int64(contractCursorMaxChars), 2048},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Fatalf("边界档不符：got %d want %d", tt.got, tt.want)
			}
		})
	}
	for _, tt := range []struct {
		name       string
		limit, max int
	}{
		{"limit 默认 50", contractDefaultLimit, 50},
		{"limit 上限 100", contractMaxLimit, 100},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.limit != tt.max {
				t.Fatalf("分页线规不符：got %d want %d", tt.limit, tt.max)
			}
		})
	}
}

// 65,535/65,536 通过容量检查，65,537 与负值按 400003 拒绝，不截断降级。
func TestContractPayloadBoundaries(t *testing.T) {
	for _, tt := range []struct {
		name string
		size int
		code int
	}{
		{"65,535 字节", 65535, contractSuccessCode},
		{"65,536 字节", 65536, contractSuccessCode},
		{"65,537 字节", 65537, codeInvalidParam},
		{"负容量", -1, codeInvalidParam},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := contractPayloadVerdict(tt.size); got != tt.code {
				t.Fatalf("容量分档不符：got %d want %d", got, tt.code)
			}
		})
	}
}

// 游标漂移、证据到期与键窗口过期一律从第一页重读或按原键查证。
func TestContractCursorAndKeyWindows(t *testing.T) {
	for _, tt := range []struct {
		name  string
		age   time.Duration
		fresh bool
	}{
		{"首签当下", 0, true},
		{"600 秒边界", 600 * time.Second, true},
		{"600 秒后漂移", 600*time.Second + time.Nanosecond, false},
		{"未来签名", -time.Nanosecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if contractCursorFresh(tt.age) != tt.fresh {
				t.Fatal("游标有效期未按首签时刻固定")
			}
		})
	}
	for _, tt := range []struct {
		name     string
		age      time.Duration
		retained bool
	}{
		{"首次受理", 0, true},
		{"7 天边界", 7 * 24 * time.Hour, true},
		{"窗口外按原键查证", 7*24*time.Hour + time.Nanosecond, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if contractKeyRetained(tt.age) != tt.retained {
				t.Fatal("幂等键保留窗口未按首次持久受理起算")
			}
		})
	}
}

// 受众混用按 403001／404001 收敛；W1 操作不套用目标增量受众判定。
func TestContractAudienceSeparation(t *testing.T) {
	for _, tt := range []struct {
		name, audience, operation string
		want                      error
	}{
		{"登记专用受众", audienceRegistryMaintenance, "registerWorkflowComponentVersion", nil},
		{"登记拒普通 BFF", audienceBFF, "registerWorkflowComponentVersion", domain.ErrDenied},
		{"登记隐藏给 Engine", audienceEngineVersionRead,
			"registerWorkflowComponentVersion", domain.ErrNotFound},
		{"Engine 精确读", audienceEngineVersionRead, "getWorkflowComponentVersion", nil},
		{"Engine 受众混用", audienceDebugProjection, "getWorkflowComponentVersion", domain.ErrDenied},
		{"调试投影专用受众", audienceDebugProjection, "projectWorkflowDebugScope", nil},
		{"调试投影拒 BFF", audienceBFF, "projectWorkflowDebugScope", domain.ErrDenied},
		{"W1 与目标增量线规分离", audienceEngineVersionRead, "replaceWorkflowDraft", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := contractAudienceVerdict(tt.audience, tt.operation); !errors.Is(err, tt.want) {
				t.Fatalf("受众判定不符：got %v want %v", err, tt.want)
			}
		})
	}
}

// 旧 W3 两字段回执与 workflow-node-capabilities 旧响应不进入目标增量入口。
func TestContractLegacyShapeRejected(t *testing.T) {
	for _, tt := range []struct {
		name, operation, shape string
		want                   error
	}{
		{"旧 W3 两字段回执", "registerWorkflowComponentVersion", legacyTwoFieldReceipt, errParam},
		{"旧能力响应", "registerWorkflowComponentVersion", legacyCapabilityResponse, errParam},
		{"W1 历史形状保留", "replaceWorkflowDraft", legacyTwoFieldReceipt, nil},
		{"目标入口正常形状", "registerWorkflowComponentVersion", "canonical", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := contractLegacyShapeVerdict(tt.operation, tt.shape); !errors.Is(err, tt.want) {
				t.Fatalf("历史形状判定不符：got %v want %v", err, tt.want)
			}
		})
	}
}

// 剩余预算取总截止与专用上限较小者；耗尽后按原状态或原键查证。
func TestContractRemainingBudget(t *testing.T) {
	for _, tt := range []struct {
		name               string
		elapsed, dedicated time.Duration
		want               time.Duration
	}{
		{"专用上限更小", 0, time.Second, time.Second},
		{"总截止更小", 9 * time.Second, 5 * time.Second, time.Second},
		{"截止已到", 10 * time.Second, time.Second, 0},
		{"截止已过", 11 * time.Second, time.Second, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := contractRemainingBudget(tt.elapsed, tt.dedicated); got != tt.want {
				t.Fatalf("预算不符：got %v want %v", got, tt.want)
			}
		})
	}
}
