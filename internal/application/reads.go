package application

import (
	"context"
	"errors"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Definition 仅返回可见元数据；权限不满足时不披露对象是否存在。
func (s Service) Definition(ctx context.Context, c Caller, id string) (domain.Summary, error) {
	if err := s.visible(ctx, c, "read-definition", Target{Workflow: id}); err != nil {
		return domain.Summary{}, err
	}
	d, err := s.Store.Draft(ctx, c.Scope, id)
	return d.Summary, err
}

// DraftRead 单独核对草稿读取权限，避免将元数据权限升级为草稿权限。
func (s Service) DraftRead(ctx context.Context, c Caller, id string) (domain.Draft, error) {
	if err := s.visible(ctx, c, "read-draft", Target{Workflow: id}); err != nil {
		return domain.Draft{}, err
	}
	return s.Store.Draft(ctx, c.Scope, id)
}

// VersionRead 在受信任务上下文中按确切版本及用途核对，绝不解析“最新版”。
// 三条读取路径（设计态、Engine 派发、Governance 调试）彼此隔离，不共享通用对象授权。
func (s Service) VersionRead(ctx context.Context, c Caller, id, version string) (domain.Version, error) {
	if c.Governance {
		// 治理只读 DEBUG 投影，不走执行版本路径，也不得借本入口读回 DSL 或布局。
		return domain.Version{}, domain.ErrNotFound
	}
	if c.Engine {
		v, err := s.crossDomainVersion(ctx, c, id, version)
		// 执行版本只含 DSL 与依赖清单，布局属于设计态资产，绝不向 Engine 披露。
		v.Layout = nil
		return v, err
	}
	if _, err := s.Definition(ctx, c, id); err != nil {
		return domain.Version{}, err
	}
	v, err := s.Store.Version(ctx, c.Scope, id, version)
	if err != nil {
		return domain.Version{}, err
	}
	target := Target{Workflow: id, Version: version, Purpose: v.Purpose}
	if err = s.visible(ctx, c, "read-version", target); err != nil {
		return domain.Version{}, err
	}
	return v, nil
}

// DebugProjection 仅供治理调试受理；类型层面不包含 DSL、布局或引擎配置。
type DebugProjection struct {
	Version  domain.VersionSummary `json:"version"`
	Manifest []domain.Dependency   `json:"dependency_manifest"`
}

// DebugVersionRead 只向治理调试受理返回版本元数据与依赖清单。
// 投影类型在结构上排除 DSL 与布局，且要求专用在线判权通过，不依赖已创建的任务。
func (s Service) DebugVersionRead(ctx context.Context, c Caller, id, version string) (DebugProjection, error) {
	if !c.Governance || c.Engine {
		return DebugProjection{}, domain.ErrNotFound
	}
	v, err := s.crossDomainVersion(ctx, c, id, version)
	if err != nil {
		return DebugProjection{}, err
	}
	return DebugProjection{Version: v.VersionSummary, Manifest: v.Manifest}, nil
}

// crossDomainVersion 先检查专用能力是否装配，再按作用域读取不可变快照。
// 即使已读到本域数据，也必须在线验权成功才可返回；未找到与无权统一隐藏。
func (s Service) crossDomainVersion(ctx context.Context, c Caller, id, version string) (domain.Version, error) {
	if c.Engine == c.Governance || (c.Engine && c.DispatchGrant == "") || (c.Governance && c.DispatchGrant != "") {
		return domain.Version{}, domain.ErrNotFound
	}
	authorize := s.versionAuthorization(c.Engine)
	if authorize == nil {
		return domain.Version{}, domain.ErrAuthUnavailable
	}
	v, err := s.Store.Version(ctx, c.Scope, id, version)
	if errors.Is(err, domain.ErrVersion) {
		err = domain.ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	// 权威端接收确切版本事实，而非调用方提交的用途或摘要。
	if !c.Engine && v.Purpose != "DEBUG" {
		return domain.Version{}, domain.ErrNotFound
	}
	err = authorize(ctx, c, v.VersionSummary)
	if errors.Is(err, domain.ErrDenied) {
		err = domain.ErrNotFound
	}
	if err != nil {
		return domain.Version{}, err
	}
	return v, nil
}

// versionAuthorization 分别装配两种专用权威；其中一个存在并不替代另一个。
func (s Service) versionAuthorization(engine bool) func(context.Context, Caller, domain.VersionSummary) error {
	if engine {
		if auth, ok := s.Auth.(EngineVersionAuthority); ok {
			return auth.AuthorizeEngineVersion
		}
	} else if auth, ok := s.Auth.(DebugVersionAuthority); ok {
		return auth.AuthorizeDebugVersion
	}
	return nil
}

// OperationRead 依据当前操作及父资源权限决定可见性，不把操作 ID 当作授权凭证。
func (s Service) OperationRead(ctx context.Context, c Caller, id string) (domain.Receipt, error) {
	if c.Engine || c.Governance {
		return domain.Receipt{}, domain.ErrNotFound
	}
	r, err := s.Store.Receipt(ctx, c.Scope, id)
	if err != nil {
		return domain.Receipt{}, err
	}
	t := Target{Workflow: r.Workflow, Operation: id}
	if r.Version != nil {
		t.Version = *r.Version
	}
	if err = s.visible(ctx, c, "read-operation", t); err != nil {
		return domain.Receipt{}, err
	}
	return r, nil
}

// visible 隐藏对象级拒绝，但不得把权威端故障降级成空列表或不存在。
func (s Service) visible(ctx context.Context, c Caller, action string, t Target) error {
	err := s.allow(ctx, c, action, t)
	if errors.Is(err, domain.ErrDenied) {
		return domain.ErrNotFound
	}
	return err
}

// DefinitionsList 分页前逐对象鉴权；取额外一个可见结果以判断下一页。
func (s Service) DefinitionsList(ctx context.Context, c Caller, owner, status string, at time.Time, id string,
	limit int) ([]domain.Summary, error) {
	if err := s.allow(ctx, c, "list-definitions", Target{Owner: owner}); err != nil {
		return nil, err
	}
	return gather(limit, func() (items []domain.Summary, err error) {
		return s.Store.Definitions(ctx, c.Scope, owner, status, at, id, 100)
	}, func(item domain.Summary) error {
		at, id = item.Updated, item.ID
		return s.visible(ctx, c, "read-definition", Target{Workflow: id, Owner: item.Owner})
	})
}

// VersionsList 不让不可见版本占据分页窗口，也不向执行引擎提供列表能力。
func (s Service) VersionsList(ctx context.Context, c Caller, id, purpose string, after int64,
	limit int) ([]domain.VersionSummary, error) {
	if c.Engine {
		return nil, domain.ErrDenied
	}
	if _, err := s.Definition(ctx, c, id); err != nil {
		return nil, err
	}
	if err := s.allow(ctx, c, "list-versions", Target{Workflow: id, Purpose: purpose}); err != nil {
		return nil, err
	}
	return gather(limit, func() ([]domain.VersionSummary, error) {
		return s.Store.Versions(ctx, c.Scope, id, purpose, after, 100)
	}, func(item domain.VersionSummary) error {
		after = item.Number
		return s.visible(ctx, c, "read-version", Target{Workflow: id, Version: item.ID, Purpose: item.Purpose})
	})
}

// gather 读取有序的固定大小批次，仅返回已授权条目且保留一个额外可见元素。
// 不可见对象（ErrNotFound）被跳过而不占用分页窗口；权威故障立即中止，绝不以空页掩盖。
// check 同时推进游标（Updated/ID 或 Number），保证批次之间不重不漏。
func gather[T any](limit int, fetch func() ([]T, error), check func(T) error) ([]T, error) {
	visible := make([]T, 0, limit+1)
	for len(visible) <= limit {
		batch, err := fetch()
		if err != nil {
			return nil, err
		}
		for _, item := range batch {
			err = check(item)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			visible = append(visible, item)
			if len(visible) > limit {
				return visible, nil
			}
		}
		// 不足整批说明已到末页，避免多余一次空查询。
		if len(batch) < 100 {
			break
		}
	}
	return visible, nil
}
