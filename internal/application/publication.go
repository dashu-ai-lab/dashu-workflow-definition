package application

import (
	"context"
	"errors"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Claim 是带租约的发布意图所有权；Epoch 防止过期进程覆盖随后确认结果。
type Claim struct {
	Scope   domain.Scope
	Caller  string
	Receipt domain.Receipt
	Intent  Intent
	Epoch   int
}

// PublicationStore 在短事务领取操作，远程交接之后用纪元比较并保存结果。
type PublicationStore interface {
	Claim(context.Context, domain.Scope, time.Time, time.Time) (Claim, error)
	Finish(context.Context, Claim, time.Time, time.Time, string, *string) error
}

// PublicationAuthority 表示发布域现有链路的适配边界。Submit 必须用 Intent.Key 去重，
// Lookup 只能按同一键去权威域查证；不得以内存或本库记录替代审批与环境绑定。
type PublicationAuthority interface {
	Submit(context.Context, Claim) (Handoff, error)
	Lookup(context.Context, Claim) (Handoff, error)
}

// Handoff 中 ABSENT 只表示权威确认未登记；UNKNOWN 与普通错误均不能确认结果。
type Handoff struct{ State, Ref string }

// PublicationWorker 按作用域处理最多一条到期意图，调度频率由上层部署决定。
type PublicationWorker struct {
	Store     PublicationStore
	Authority PublicationAuthority
	Now       func() time.Time
}

// Process 领取后先提交或按原键查证；确定不存在才允许以同一键交接。
func (w PublicationWorker) Process(ctx context.Context, scope domain.Scope) (bool, error) {
	if w.Authority == nil {
		return false, domain.ErrUnavailable
	}
	now := w.Now().UTC()
	claim, err := w.Store.Claim(ctx, scope, now, now.Add(30*time.Second))
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	call, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var result Handoff
	if claim.Epoch == 1 {
		result, err = w.Authority.Submit(call, claim)
	} else {
		result, err = w.Authority.Lookup(call, claim)
		// 同时返回操作引用的 ABSENT 自相矛盾，保留待核对，不再次提交。
		if err == nil && result.State == "ABSENT" && result.Ref == "" {
			result, err = w.Authority.Submit(call, claim)
		}
	}
	state, ref := "RECONCILING", (*string)(nil)
	if err == nil {
		switch {
		case result.State == "CONFIRMED" && refValid(result.Ref):
			state, ref = "CONFIRMED", &result.Ref
		case result.State == "REJECTED":
			state = "REJECTED"
		}
	}
	now = w.Now().UTC()
	// 退避上限只限制重试速率，不删除仍待核对的业务意图。
	delay := time.Second << min(claim.Epoch, 8)
	return true, w.Store.Finish(ctx, claim, now, now.Add(delay), state, ref)
}

// refValid 不允许空引用进入已确认状态。
func refValid(value string) bool { return ref(value) }
