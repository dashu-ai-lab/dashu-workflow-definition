package transport

import (
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// DEF-TEST-01 是联调建议档，不是生产默认值；更小专用上限优先。
// 10,000 ms 总截止自入口起覆盖验权、依赖、持久化和响应。
// 65,536 字节为完整 UTF-8 正文，先流式限制且不信任 Content-Length。
// 600 秒游标自首签计时，翻页不延长；幂等键保留至少 7 天。
// limit 默认 50、上限 100，均为建议档中的既定线规。
// 65,536 只通过容量检查，65,537 拒绝；建议档不自动扩大为生产上限。
// 游标最长 2,048 字符，不透明且绑定筛选、排序与授权范围。
// 幂等保留自首次持久受理起算，不短于最长重试或追账窗口。
// 总截止到期给上游超时，确认权限或其他依赖故障仍按带码依赖错误失败关闭。
const (
	contractCutoff         = 10 * time.Second
	contractPayloadCap     = 1 << 16
	contractCursorTTL      = 10 * time.Minute
	contractKeyRetention   = 7 * 24 * time.Hour
	contractDefaultLimit   = 50
	contractMaxLimit       = 2 * contractDefaultLimit
	contractCursorMaxChars = 2 * 1 << 10
)

// 专用受众只由服务端认证端判定，凭据自报不扩展动作范围。
// 目录登记只接受专用平台维护身份，Engine 只精确读组件版本。
// 调试投影只接受任务中心专用身份，新增操作默认只接受 BFF 原员工委托。
const (
	audienceBFF                 = "BFF_DELEGATION"
	audienceRegistryMaintenance = "PLATFORM_REGISTRY_MAINTENANCE"
	audienceEngineVersionRead   = "ENGINE_VERSION_READ"
	audienceDebugProjection     = "TASK_CENTER_DEBUG_PROJECTION"
)

// 受众分离不产生第二套认证框架，也不复用 DEBUG 或发布凭据。
// 普通 BFF 凭据调用目录登记应被拒绝，不因目录可见而扩展动作。
// Engine 凭据请求目录枚举或员工可用性应被拒绝或隐藏。
// 登记操作与专用受众的绑定；未列出的目标增量沿用 BFF 委托。
var contractAudienceOperations = map[string]string{
	"registerWorkflowComponentVersion": audienceRegistryMaintenance,
	"getWorkflowComponentVersion":      audienceEngineVersionRead,
	"projectWorkflowDebugScope":        audienceDebugProjection,
}

// 旧 W3 两字段回执与历史能力响应只作迁移对照，不原地改形。
// 目标增量入口拒绝这两类形态，不补造字段、不合成成功状态。
// 旧 W3 两字段回执缺 status 或另缺 task_id 时按严格解码拒绝。
// 历史 workflow-node-capabilities 响应保留旧字段形状，不改成目标目录形状。
const (
	legacyTwoFieldReceipt    = "w3-two-field-receipt"
	legacyCapabilityResponse = "workflow-node-capabilities"
)

// contractPayloadVerdict 只作容量分类；超档以 400003 拒绝，不截断或压缩降级。
// 非法 JSON 另按 400001 处理，合法草稿往返边界不满足须另议专属上限。
func contractPayloadVerdict(size int) int {
	if size < 0 || size > contractPayloadCap {
		return codeInvalidParam
	}
	return contractSuccessCode
}

// contractCursorFresh 过期、篡改、跨主体或修订漂移都要求从第一页重读。
// 依赖未知不返回空页，末页 next_cursor 为 null，不返回截断清单。
func contractCursorFresh(age time.Duration) bool {
	return age >= 0 && age <= contractCursorTTL
}

// contractKeyRetained 窗口外只按已有回执或权威记录查证，不用新键补发。
// 未决发布、未核对键及防重证据不得按 TTL 清除。
func contractKeyRetained(age time.Duration) bool {
	return age >= 0 && age <= contractKeyRetention
}

// 专用上限更小时优先专用值，不把相邻服务读回限额当作本域默认。
// contractRemainingBudget 下游取剩余总预算与专用上限的较小者。
// 预算耗尽返回零，写超时只查原状态或原键恢复。
func contractRemainingBudget(elapsed, dedicated time.Duration) time.Duration {
	left := contractCutoff - elapsed
	if left < dedicated {
		dedicated = left
	}
	if dedicated < 0 {
		return 0
	}
	return dedicated
}

// 对象明确不可见时按隐藏规则返回 404001，权威不可用则失败关闭。
// contractAudienceVerdict 受众混用返回 403001 或 404001，不按自报扩展动作。
// W1 线规与目标增量分离：W1 操作不进入目标受众判定。
func contractAudienceVerdict(audience, operationID string) error {
	if !contractTargetOnly(operationID) {
		return nil
	}
	required, dedicated := contractAudienceOperations[operationID]
	if !dedicated {
		if audience == audienceBFF {
			return nil
		}
		return domain.ErrDenied
	}
	if audience != required {
		if audience == audienceEngineVersionRead {
			return domain.ErrNotFound
		}
		return domain.ErrDenied
	}
	return nil
}

// 目标线规与 W1 线规分离：公开 /api/v2 与既有受管适配保持不变。
// contractLegacyShapeVerdict 只判定目标增量入口；历史契约保留原形作对照。
func contractLegacyShapeVerdict(operationID, shape string) error {
	if contractTargetOnly(operationID) &&
		(shape == legacyTwoFieldReceipt || shape == legacyCapabilityResponse) {
		return errParam
	}
	return nil
}
