// 原员工委托、BFF 零业务表转发与跨域职责边界断言。
// 员工设计态动作一律以原员工委托经统一权限服务在线判权，动作与目标由服务端路由确定。
// 权威未确认时明确失败关闭：不返回列表、对象、旧回执或缓存许可。
// 对象明确不可见按 domain.ErrNotFound 隐藏，不区分给无权调用方的可读细节。
// Definition 不写任务终态、不维护对象授权表、不创建活动发布绑定、不作批准决定。
package spaces

import (
	"fmt"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Forward 只做线规转发：信封内不得出现空间、草稿、成员、门禁等业务表字段。
// 先在线判权再转发；权威不可用或下游失败都不返回列表、对象或旧回执。
// 先在线判权再转发，信封不得含业务表字段。
// BFF 零业务表转发。
// 权威不可用不返回列表、对象或旧回执。
func (s *Service) Forward(p Principal, req ForwardRequest) (ForwardReply, error) {
	if _, err := s.authorize(p, req.Operation, req.Path); err != nil {
		return ForwardReply{}, err
	}
	if BusinessTableFields(req) != 0 {
		return ForwardReply{}, domain.ErrInput
	}
	if s.P.Forward == nil {
		return ForwardReply{}, fmt.Errorf("转发端口未接线: %w", domain.ErrUnavailable)
	}
	out, err := s.P.Forward.Forward(req)
	if err != nil {
		return ForwardReply{}, fmt.Errorf("BFF 转发依赖失败: %w", err)
	}
	return out, nil
}

// RejectCapability 对跨域职责越界能力返回已登记错误并登记归属冲突。
// 本域无对应能力，也不代统一权限、发布域或审批域作出裁决。
// 跨域职责越界返回已登记错误并登记归属冲突。
// 本域无对应能力，不代权威裁决。
// 不写任务终态或活动发布绑定。
func (s *Service) RejectCapability(p Principal, capability string) error {
	if CapabilityAllowed(capability) {
		return nil
	}
	s.P.Audits.Append(Audit{
		Operation: "RESPONSIBILITY_CONFLICT", Actor: p.Employee, Outcome: capability,
	})
	return domain.ErrDenied
}

// DelegationSubject 返回原员工委托对应的稳定主体，不采信令牌或追踪头。
// 键域为租户、环境、该稳定主体与代理服务稳定主体的组合。
// 返回原员工委托对应的稳定主体。
// 不采信令牌或追踪头。
// 键域含代理服务稳定主体。
func DelegationSubject(p Principal) string {
	return fmt.Sprintf("%s|%s|%s+%s", p.Tenant, p.Environment, p.Employee, p.Agent)
}
