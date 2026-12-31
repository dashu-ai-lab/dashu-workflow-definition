package application

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const Base = "/internal/v1/workflow-definitions"
const Operations = "/internal/v1/workflow-definition-operations"

// 命令模型没有调用方身份字段，身份由独立权威端注入。
type Create struct {
	Name   string          `json:"name"`
	Owner  string          `json:"owner_ref"`
	DSL    json.RawMessage `json:"initial_dsl"`
	Layout json.RawMessage `json:"layout,omitempty"`
}
type Save struct {
	DSL    json.RawMessage `json:"dsl"`
	Layout json.RawMessage `json:"layout"`
}
type Seal struct {
	Revision string `json:"revision"`
	Purpose  string `json:"purpose"`
}
type Publish struct {
	Reason string `json:"reason"`
	Target string `json:"release_target_ref"`
}

// writeKey 不使用追踪、临时令牌或正文身份。路径和条件放入签名材料。
func writeKey(c Caller, kind, key, workflow, version, etag string, body any) WriteKey {
	return WriteKey{c.Scope, c.Ref, kind, key, domain.Digest([]any{workflow, version, etag, body})}
}

// response 在事务内编码原逻辑响应，重放不重新读取当前状态。
func response(status int, data any, etag, location string) (Replay, error) {
	body, err := json.Marshal(data)
	return Replay{Status: status, Data: body, ETag: etag, Location: location}, err
}

// newReceipt 区分本域已提交动作与尚未交接的持久发布意图。
func (s Service) newReceipt(kind, id string, version *string) (domain.Receipt, error) {
	op, err := s.ID()
	now := s.now()
	state := "CONFIRMED"
	if kind == "PUBLISH" {
		state = "PENDING"
	}
	return domain.Receipt{
		ID: op, Workflow: id, Version: version, Kind: kind, State: state, Created: now, Updated: now,
	}, err
}

// Create 原子分配流程 ID、第一版草稿及原键回执。
func (s Service) Create(ctx context.Context, c Caller, key string, in Create) (Replay, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 256 || !ref(in.Owner) {
		return Replay{}, domain.ErrInput
	}
	if err := s.allow(ctx, c, "create", Target{Owner: in.Owner}); err != nil {
		return Replay{}, err
	}
	if len(in.Layout) == 0 {
		in.Layout = json.RawMessage(`{}`)
	}
	id, err := s.ID()
	if err != nil {
		return Replay{}, err
	}
	dsl, visual, err := domain.Prepare(in.DSL, in.Layout, id, true)
	if err != nil {
		return Replay{}, err
	}
	// 初建指纹不能包含尚未提交的随机流程 ID。
	original, err := domain.Canonical(in.DSL)
	if err != nil {
		return Replay{}, err
	}
	k := writeKey(c, "CREATE", key, "", "", "", []any{in.Name, in.Owner, original, visual})
	return s.Store.Transact(ctx, k, func(tx Tx) (Replay, error) {
		r, err := s.newReceipt(k.Kind, id, nil)
		if err != nil {
			return Replay{}, err
		}
		summary := domain.Summary{ID: id, Name: in.Name, Owner: in.Owner, Status: "ACTIVE", Updated: r.Created}
		d := domain.Draft{Summary: summary, DSL: dsl, Layout: visual, Revision: 1, Next: 1}
		d.RefreshDigest()
		res, err := response(201, map[string]any{"draft": d, "operation_id": r.ID},
			d.ETag(), Base+"/"+id+"/draft")
		if err != nil {
			return Replay{}, err
		}
		if err = tx.InsertDraft(ctx, c.Scope, c.Ref, d); err != nil {
			return Replay{}, err
		}
		return res, tx.Record(ctx, k, r, res, nil)
	})
}

// Save 检查当前强标签，并在同一事务写入完整替换和原键回执。
func (s Service) Save(ctx context.Context, c Caller, id, key, tag string, in Save) (Replay, error) {
	if err := s.allow(ctx, c, "save", Target{Workflow: id}); err != nil {
		return Replay{}, err
	}
	dsl, visual, err := domain.Prepare(in.DSL, in.Layout, id, false)
	if err != nil {
		return Replay{}, err
	}
	k := writeKey(c, "SAVE", key, id, "", tag, []json.RawMessage{dsl, visual})
	return s.Store.Transact(ctx, k, func(tx Tx) (Replay, error) {
		d, err := tx.Draft(ctx, c.Scope, id)
		if err != nil {
			return Replay{}, err
		}
		if err = d.Match(tag); err != nil {
			return Replay{}, err
		}
		r, err := s.newReceipt(k.Kind, id, nil)
		if err != nil {
			return Replay{}, err
		}
		d.Replace(dsl, visual, r.Created)
		res, err := response(200, struct {
			Revision int64  `json:"revision,string"`
			Digest   string `json:"draft_digest"`
			ID       string `json:"operation_id"`
		}{d.Revision, d.Digest, r.ID}, d.ETag(), "")
		if err != nil {
			return Replay{}, err
		}
		if err = tx.UpdateDraft(ctx, c.Scope, c.Ref, d); err != nil {
			return Replay{}, err
		}
		return res, tx.Record(ctx, k, r, res, nil)
	})
}

// Publish 只接受确切候选并记录发布意图；不假定环境绑定或审批已完成。
func (s Service) Publish(ctx context.Context, c Caller, id, version, key string, in Publish) (Replay, error) {
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 4096 || !ref(in.Target) {
		return Replay{}, domain.ErrInput
	}
	target := Target{Workflow: id, Version: version, ReleaseTarget: in.Target}
	if err := s.allow(ctx, c, "publish", target); err != nil {
		return Replay{}, err
	}
	k := writeKey(c, "PUBLISH", key, id, version, "", in)
	return s.Store.Transact(ctx, k, func(tx Tx) (Replay, error) {
		d, err := tx.Draft(ctx, c.Scope, id)
		if err != nil {
			return Replay{}, err
		}
		v, err := tx.Version(ctx, c.Scope, id, version)
		if err != nil {
			return Replay{}, err
		}
		if d.Status != "ACTIVE" || v.Purpose != "RELEASE_CANDIDATE" {
			return Replay{}, domain.ErrState
		}
		r, err := s.newReceipt(k.Kind, id, &version)
		if err != nil {
			return Replay{}, err
		}
		intent := Intent{in.Reason, in.Target, v.Digest, v.ManifestDigest, r.ID}
		res, err := response(202, r, "", Operations+"/"+r.ID)
		if err != nil {
			return Replay{}, err
		}
		return res, tx.Record(ctx, k, r, res, &intent)
	})
}

// ref 接受不透明引用，不把它用作主机地址或本地凭证。
func ref(r string) bool { return len(r) > 0 && len(r) <= 256 && strings.TrimSpace(r) == r }
