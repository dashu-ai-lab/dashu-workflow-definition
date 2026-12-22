// Package domain 表达定义聚合、封存快照及操作回执，不依赖远程协议或数据库。
package domain

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// 领域错误只标识业务语义；HTTP 错误码由传输层映射。
var (
	ErrInput           = errors.New("invalid definition input")
	ErrNotFound        = errors.New("definition not visible")
	ErrVersion         = errors.New("version not found")
	ErrState           = errors.New("definition state conflict")
	ErrCondition       = errors.New("draft precondition failed")
	ErrReplay          = errors.New("idempotency key conflict")
	ErrUnavailable     = errors.New("dependency unavailable")
	ErrAuthUnavailable = errors.New("authorization authority unavailable")
	ErrDenied          = errors.New("permission denied")
	ErrUnauthenticated = errors.New("invalid credentials")
)

// Scope 来自已校验身份而非请求载荷，每次存取都要带上完整作用域。
type Scope struct{ Tenant, Environment string }

// Summary 是可见元数据，不包含草稿权限才能获得的数据。
type Summary struct {
	ID      string    `json:"workflow_id"`
	Name    string    `json:"name"`
	Owner   string    `json:"owner_ref"`
	Status  string    `json:"status"`
	Updated time.Time `json:"updated_at"`
}

// Draft 是聚合根当前唯一可变的设计快照，Next 仅分配版本号，不在 API 返回。
type Draft struct {
	Summary
	DSL      json.RawMessage `json:"dsl"`
	Layout   json.RawMessage `json:"layout"`
	Revision int64           `json:"revision,string"`
	Digest   string          `json:"draft_digest"`
	Next     int64           `json:"-"`
}

// VersionSummary 不暴露图、布局或绑定内容；历史条目从不原位更新。
type VersionSummary struct {
	Workflow       string    `json:"workflow_id"`
	ID             string    `json:"version_id"`
	Number         int64     `json:"version_no,string"`
	Revision       int64     `json:"source_revision,string"`
	Purpose        string    `json:"purpose"`
	Digest         string    `json:"definition_digest"`
	ManifestDigest string    `json:"manifest_digest"`
	Created        time.Time `json:"created_at"`
}

// Dependency 仅保留经权威核验的版本、动作和摘要，不持久化凭据或网关地址。
type Dependency struct {
	Resource  string `json:"resource_id"`
	Version   string `json:"version"`
	Action    string `json:"action"`
	Interface string `json:"interface_digest,omitempty"`
	Artifact  string `json:"artifact_digest,omitempty"`
}

// Compatibility 标记本次核验所用的确切能力描述，不表示运行授权。
type Compatibility struct {
	Schema   string `json:"dsl_schema_version"`
	Registry string `json:"node_registry_revision"`
	Major    string `json:"engine_contract_major"`
}

// Version 封存业务语义与设计布局；引擎路径不暴露布局。
type Version struct {
	VersionSummary
	DSL           json.RawMessage `json:"dsl"`
	Layout        json.RawMessage `json:"layout,omitempty"`
	Manifest      []Dependency    `json:"dependency_manifest"`
	Compatibility Compatibility   `json:"engine_compatibility"`
}

// Receipt 的状态仅指本域操作或下游交接，不表示发布状态。
type Receipt struct {
	ID         string    `json:"operation_id"`
	Workflow   string    `json:"workflow_id"`
	Version    *string   `json:"version_id"`
	Kind       string    `json:"kind"`
	State      string    `json:"state"`
	Downstream *string   `json:"downstream_ref"`
	Created    time.Time `json:"created_at"`
	Updated    time.Time `json:"updated_at"`
}

// ETag 同时绑定修订和快照摘要，布局或元数据变更也会使旧标签失效。
func (d Draft) ETag() string { return fmt.Sprintf("\"%d-%s\"", d.Revision, d.Digest) }

// Match 用于新命令，不用于已通过鉴权的原键重放。
func (d Draft) Match(tag string) error {
	if d.ETag() != tag {
		return ErrCondition
	}
	if d.Status != "ACTIVE" {
		return ErrState
	}
	return nil
}

// Replace 只在调用方成功占有当前修订后进行全量替换。
func (d *Draft) Replace(dsl, layout json.RawMessage, now time.Time) {
	d.Revision++
	d.DSL, d.Layout, d.Updated = dsl, layout, now
	d.RefreshDigest()
}

// RefreshDigest 包含布局而执行摘要仅使用 DSL；格式差异不影响规范 JSON 摘要。
func (d *Draft) RefreshDigest() {
	d.Digest = Digest([]any{d.DSL, d.Layout, d.Name, d.Owner})
}

// Digest 的输入均来自已验证且规范化的 JSON 或受控结构。
func Digest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic("invalid canonical digest input")
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

// Revision 将十进制字符串约束为 PostgreSQL 正 bigint，不接受前导零或符号。
func Revision(value string) (int64, error) {
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 1 || strconv.FormatInt(n, 10) != value {
		return 0, ErrInput
	}
	return n, nil
}
