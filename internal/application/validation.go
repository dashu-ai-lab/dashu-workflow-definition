package application

import (
	"context"
	"encoding/json"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Validation 在非持久校验路径返回图诊断；依赖故障以错误返回，不伪造有效结果。
type Validation struct {
	Mode          string              `json:"mode"`
	Revision      int64               `json:"revision,string"`
	Valid         bool                `json:"valid"`
	Issues        []domain.Issue      `json:"issues"`
	Manifest      []domain.Dependency `json:"dependency_manifest,omitempty"`
	compatibility domain.Compatibility
}

// Validate 读取并校验确切修订，不运行节点，也不产生回执。
func (s Service) Validate(ctx context.Context, c Caller, id, revision, mode string) (Validation, error) {
	n, err := domain.Revision(revision)
	if err != nil || (mode != "DEBUG" && mode != "RELEASE") {
		return Validation{}, domain.ErrInput
	}
	if err = s.allow(ctx, c, "read-draft", Target{Workflow: id}); err != nil {
		return Validation{}, err
	}
	if err = s.allow(ctx, c, "validate", Target{Workflow: id, Purpose: mode}); err != nil {
		return Validation{}, err
	}
	d, err := s.Store.Draft(ctx, c.Scope, id)
	if err != nil {
		return Validation{}, err
	}
	if n != d.Revision {
		return Validation{}, domain.ErrState
	}
	v, err := s.validate(ctx, c, d, mode)
	if err != nil {
		return Validation{}, err
	}
	latest, err := s.Store.Draft(ctx, c.Scope, id)
	if err != nil {
		return Validation{}, err
	}
	if latest.ETag() != d.ETag() {
		return Validation{}, domain.ErrState
	}
	return v, nil
}

// validate 合并领域全局规则及权威语义校验；无有效能力描述时封存失败关闭。
func (s Service) validate(ctx context.Context, c Caller, d domain.Draft, mode string) (Validation, error) {
	var graph domain.Graph
	if err := domain.Decode(d.DSL, &graph); err != nil {
		return Validation{}, err
	}
	v := Validation{Mode: mode, Revision: d.Revision, Issues: domain.GraphIssues(graph)}
	if len(v.Issues) > 0 {
		return v, nil
	}
	if s.Validator == nil {
		return Validation{}, domain.ErrUnavailable
	}
	issues, manifest, compat, err := s.Validator.Check(ctx, c, mode, graph)
	if err != nil {
		return Validation{}, err
	}
	v.Issues = append(v.Issues, issues...)
	v.Valid = true
	for _, i := range issues {
		if i.Severity != "WARNING" && i.Severity != "ERROR" {
			return Validation{}, domain.ErrUnavailable
		}
		if i.Severity == "ERROR" {
			v.Valid = false
		}
	}
	if !v.Valid {
		return v, nil
	}
	if compat.Schema != graph.Schema || compat.Registry == "" || compat.Major == "" {
		return Validation{}, domain.ErrUnavailable
	}
	if !matchesManifest(graph, manifest) {
		return Validation{}, domain.ErrUnavailable
	}
	// 克隆以免排序改变上游返回的共享集合。
	v.Manifest = append([]domain.Dependency{}, manifest...)
	domain.ManifestOrder(v.Manifest)
	v.compatibility = compat
	return v, nil
}

// matchesManifest 禁止遗漏或注入并未绑定到节点的资源。专用摘要约束由批准能力端核验。
func matchesManifest(g domain.Graph, items []domain.Dependency) bool {
	expected := map[[3]string]bool{}
	for _, n := range g.Nodes {
		if r := n.Resource; r != nil {
			expected[[3]string{r.ID, r.Version, r.Action}] = true
		}
	}
	for _, m := range items {
		key := [3]string{m.Resource, m.Version, m.Action}
		if !expected[key] || (m.Interface == "" && m.Artifact == "") ||
			!digestOrEmpty(m.Interface) || !digestOrEmpty(m.Artifact) {
			return false
		}
		delete(expected, key)
	}
	return len(expected) == 0
}

// digestOrEmpty 接受可缺省摘要；若存在则严格使用小写十六进制 SHA-256 格式。
func digestOrEmpty(value string) bool {
	if value == "" {
		return true
	}
	if len(value) != 71 || value[:7] != "sha256:" {
		return false
	}
	for _, r := range value[7:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// Seal 在持锁前完成远端校验，并在事务内再次检查同一 ETag，消除保存与封存竞态。
func (s Service) Seal(ctx context.Context, c Caller, id, key, tag string, in Seal) (Replay, error) {
	n, err := domain.Revision(in.Revision)
	if err != nil || (in.Purpose != "DEBUG" && in.Purpose != "RELEASE_CANDIDATE") {
		return Replay{}, domain.ErrInput
	}
	if err = s.allow(ctx, c, "seal", Target{Workflow: id, Purpose: in.Purpose}); err != nil {
		return Replay{}, err
	}
	k := writeKey(c, "SEAL", key, id, "", tag, in)
	res, hit, err := s.Store.Replay(ctx, k)
	if hit || err != nil {
		return res, err
	}
	d, err := s.Store.Draft(ctx, c.Scope, id)
	if err != nil {
		return Replay{}, err
	}
	// 并行同键调用可能在第一次查键之后已经完成；对条件失败再次核对原键。
	if err = d.Match(tag); err != nil {
		return s.sealFailure(ctx, k, err)
	}
	if d.Revision != n {
		return s.sealFailure(ctx, k, domain.ErrState)
	}
	mode := "DEBUG"
	if in.Purpose == "RELEASE_CANDIDATE" {
		mode = "RELEASE"
	}
	v, err := s.validate(ctx, c, d, mode)
	if err != nil {
		return s.sealFailure(ctx, k, err)
	}
	if !v.Valid {
		return s.sealFailure(ctx, k, domain.ErrState)
	}
	return s.Store.Transact(ctx, k, func(tx Tx) (Replay, error) {
		latest, err := tx.Draft(ctx, c.Scope, id)
		if err != nil {
			return Replay{}, err
		}
		if err = latest.Match(tag); err != nil {
			return Replay{}, err
		}
		return s.insertVersion(ctx, tx, c, k, latest, in.Purpose, v)
	})
}

// sealFailure 在返回校验或条件错误之前，优先保留已完成的原键结果。
func (s Service) sealFailure(ctx context.Context, k WriteKey, failure error) (Replay, error) {
	res, hit, err := s.Store.Replay(ctx, k)
	if hit || err != nil {
		return res, err
	}
	return Replay{}, failure
}

// insertVersion 原子提交版本号、不可变快照与重放记录。
func (s Service) insertVersion(ctx context.Context, tx Tx, c Caller, k WriteKey, d domain.Draft, purpose string,
	v Validation) (Replay, error) {
	id, err := s.ID()
	if err != nil {
		return Replay{}, err
	}
	r, err := s.newReceipt(k.Kind, d.ID, &id)
	if err != nil {
		return Replay{}, err
	}
	manifestJSON, err := json.Marshal(v.Manifest)
	if err != nil {
		return Replay{}, err
	}
	canonical, err := domain.Canonical(manifestJSON)
	if err != nil {
		return Replay{}, err
	}
	summary := domain.VersionSummary{Workflow: d.ID, ID: id, Number: d.Next, Revision: d.Revision, Purpose: purpose,
		Digest: domain.Digest(d.DSL), ManifestDigest: domain.Digest(canonical), Created: r.Created}
	snapshot := domain.Version{VersionSummary: summary, DSL: d.DSL, Layout: d.Layout, Manifest: v.Manifest,
		Compatibility: v.compatibility}
	res, err := response(201, map[string]any{"version": summary, "operation_id": r.ID},
		"", Base+"/"+d.ID+"/versions/"+id)
	if err != nil {
		return Replay{}, err
	}
	if err = tx.InsertVersion(ctx, c.Scope, c.Ref, snapshot); err != nil {
		return Replay{}, err
	}
	d.Next++
	if err = tx.UpdateDraft(ctx, c.Scope, c.Ref, d); err != nil {
		return Replay{}, err
	}
	return res, tx.Record(ctx, k, r, res, nil)
}
