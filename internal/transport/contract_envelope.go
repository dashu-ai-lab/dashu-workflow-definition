package transport

import "errors"

// 已登记六位码共 14 项：registeredErrors 中的 12 项，外加确认过期的
// 401002 与兜底 500001。目录之外的编号一律不得自行编造。
// 同步异常满足 floor(code/1000)==实际 HTTP 状态，由码表本身保证。
// 400002 表示条件头缺项，400003 表示条件头存在但格式非法。
// 400001 留给非法 JSON、未知字段、重复键与显式 null 等严格解码失败。
// 503002/503003 是依赖故障失败关闭，不得降级成 403001 或成功空列表。
const (
	codeMissingParam     = 400002
	codeInvalidParam     = 400003
	codeInvalidRequest   = 400001
	codeUnauthenticated  = 401001
	codeExpired          = 401002
	codeDenied           = 403001
	codeNotFound         = 404001
	codeVersion          = 404002
	codeState            = 409001
	codeReplay           = 409002
	codeCondition        = 412001
	codeInternal         = 500001
	codeAuthUnavailable  = 503002
	codeUnavailable      = 503003
	contractCodeScale    = 10 * 10 * 10
	contractSuccessCode  = 0
	contractSuccessLabel = "success"
)

// 码表不引入第二套错误框架，也不跨独立 Go module 导入别的服务错误包。
// 未知错误统一兜底为 500001，描述只给可安全展示的固定文本。
// contractRegisteredCodes 作为机器可核对的码集合，测试逐项验证状态分档。
var contractRegisteredCodes = []int{
	codeInvalidRequest, codeMissingParam, codeInvalidParam,
	codeUnauthenticated, codeExpired, codeDenied, codeNotFound, codeVersion,
	codeState, codeReplay, codeCondition, codeInternal,
	codeAuthUnavailable, codeUnavailable,
}

// 代理裸身份头、自报请求号与正文身份字段都不进入信任链。
// tenant_id 与 environment_ref 只能来自已验证的受信服务上下文。
var contractUntrustedIdentity = []string{
	"X-Service-Identity", "X-Client-Cert-SHA256", "tenant_id", "environment_ref",
}

// 伪造请求号只作关联标识，不参与认证、键域或对象判权。
// tracestate 仅随有效 traceparent 接受，未批准供应商状态一律不透传。
// 公共响应头由外层统一写入，不回显数据库错误、凭据或原因链。
var contractCommonHeaders = []string{"Cache-Control", "X-Request-ID", "Content-Type"}

// 三字段信封固定键序语义；失败时 data 必须为 null，不补造业务字段。
// 成功固定 code=0 与 message=success，data 是对象或 null。
var contractEnvelopeFields = []string{"code", "message", "data"}

// 所有读写默认 no-store；401 必带挑战头，缺凭据与确认过期不许省略。
// 每入口重建 X-Request-ID／traceparent，不继承来访者自报的部分 ID。
const (
	challengeBearer       = "Bearer"
	challengeInvalidToken = `Bearer error="invalid_token"`
	cacheControlNoStore   = "no-store"
	jsonContentType       = "application/json"
	requestIDHeader       = "X-Request-ID"
	traceParentHeader     = "traceparent"
	wwwAuthenticateHeader = "WWW-Authenticate"
)

// 千位分档只作校验口径，不把 HTTP 状态写进业务正文。
// contractStatusFromCode 只适用于已登记码；用十进制位积表达千位分档。
func contractStatusFromCode(code int) int {
	return code / contractCodeScale
}

// contractCodeOf 按具名哨兵选码，不按错误文案猜码；未知错误只给兜底码。
// 授权权威不可用的 503002 与已认证但无权的 403001 因此不会互换。
// 层间错误沿用 domain.Err* 具名哨兵，传输层不从文案猜码。
func contractCodeOf(err error) int {
	for _, e := range registeredErrors {
		if errors.Is(err, e.err) {
			return e.code
		}
	}
	return codeInternal
}

// 挑战头取值不允许夹带原因链、URL 或凭据片段。
// contractChallengeValid 判定挑战头是否属于规范允许的两分支。
// 缺凭据用 Bearer；确认无效或过期可用 Bearer error="invalid_token"。
func contractChallengeValid(value string) bool {
	return value == challengeBearer || value == challengeInvalidToken
}
