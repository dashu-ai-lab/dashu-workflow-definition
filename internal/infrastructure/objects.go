package infrastructure

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

const definitions = `workflow_definition.workflow_definition`
const versions = `workflow_definition.workflow_version`
const scoped = `tenant_id=$1 AND environment_ref=$2 AND workflow_id=$3`
const summaryColumns = `workflow_id,name,owner_ref,status,updated_at`
const versionColumns = `workflow_id,version_id,version_no,source_revision,purpose,` +
	`definition_digest,manifest_digest,created_at`

// Draft 通过作用域复合条件读唯一草稿。事务变体附加锁，普通读不会阻塞编辑。
func (p Postgres) Draft(ctx context.Context, s domain.Scope, id string) (domain.Draft, error) {
	return getDraft(ctx, p.DB, s, id, false)
}
func (p postgresTx) Draft(ctx context.Context, s domain.Scope, id string) (domain.Draft, error) {
	return getDraft(ctx, p.tx, s, id, true)
}
func getDraft(ctx context.Context, db sqlRead, s domain.Scope, id string, lock bool) (domain.Draft, error) {
	q := `SELECT ` + summaryColumns + `,draft_definition,draft_layout,draft_revision,draft_digest,` +
		`next_version_no FROM ` + definitions + ` WHERE ` + scoped
	if lock {
		q += ` FOR UPDATE`
	}
	var d domain.Draft
	row := db.QueryRowContext(ctx, q, s.Tenant, s.Environment, id)
	err := row.Scan(&d.ID, &d.Name, &d.Owner, &d.Status, &d.Updated,
		&d.DSL, &d.Layout, &d.Revision, &d.Digest, &d.Next)
	if err != nil {
		return d, missing(err, domain.ErrNotFound)
	}
	d.DSL, err = domain.Canonical(d.DSL)
	if err != nil {
		return d, err
	}
	d.Layout, err = domain.Canonical(d.Layout)
	d.Updated = d.Updated.UTC()
	return d, err
}

// InsertDraft 写入第一修订及审计主体，主体来源是已验证的调用方。
func (p postgresTx) InsertDraft(ctx context.Context, s domain.Scope, caller string, d domain.Draft) error {
	const q = `INSERT INTO ` + definitions + ` (workflow_id,tenant_id,environment_ref,owner_ref,
 name,status,draft_revision,
 draft_schema_version,draft_definition,draft_layout,draft_digest,next_version_no,created_by,updated_by,
 created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13,$14,$14)`
	_, err := p.tx.ExecContext(ctx, q, d.ID, s.Tenant, s.Environment, d.Owner, d.Name, d.Status, d.Revision, "1.0",
		d.DSL, d.Layout, d.Digest, d.Next, caller, d.Updated)
	return err
}

// UpdateDraft 只能在持有定义行锁的事务中执行；封存只改变已分配版本的计数器。
func (p postgresTx) UpdateDraft(ctx context.Context, s domain.Scope, caller string, d domain.Draft) error {
	const q = `UPDATE ` + definitions + ` SET draft_revision=$4,draft_definition=$5,draft_layout=$6,draft_digest=$7,
 next_version_no=$8,updated_by=$9,updated_at=$10 WHERE ` + scoped + ` AND status='ACTIVE'`
	result, err := p.tx.ExecContext(ctx, q, s.Tenant, s.Environment, d.ID,
		d.Revision, d.DSL, d.Layout, d.Digest, d.Next, caller, d.Updated)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return domain.ErrState
	}
	return nil
}

// Version 从不回退查草稿或者改为查最新版本。
func (p Postgres) Version(ctx context.Context, s domain.Scope, id, v string) (domain.Version, error) {
	return getVersion(ctx, p.DB, s, id, v)
}
func (p postgresTx) Version(ctx context.Context, s domain.Scope, id, v string) (domain.Version, error) {
	return getVersion(ctx, p.tx, s, id, v)
}
func getVersion(ctx context.Context, db sqlRead, s domain.Scope, id, v string) (domain.Version, error) {
	const q = `SELECT ` + versionColumns + `,definition_json,layout_json,dependency_manifest,` +
		`engine_compatibility FROM ` + versions + ` WHERE ` + scoped + ` AND version_id=$4`
	var out domain.Version
	var list, compat []byte
	row := db.QueryRowContext(ctx, q, s.Tenant, s.Environment, id, v)
	args := append(versionFields(&out.VersionSummary), &out.DSL, &out.Layout, &list, &compat)
	if err := row.Scan(args...); err != nil {
		return out, missing(err, domain.ErrVersion)
	}
	out.Created = out.Created.UTC()
	var err error
	out.DSL, err = domain.Canonical(out.DSL)
	if err != nil {
		return out, err
	}
	out.Layout, err = domain.Canonical(out.Layout)
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(list, &out.Manifest); err != nil {
		return out, err
	}
	return out, json.Unmarshal(compat, &out.Compatibility)
}

// InsertVersion 只新增版本，应用没有改写历史快照的命令。
func (p postgresTx) InsertVersion(ctx context.Context, s domain.Scope, caller string, v domain.Version) error {
	const q = `INSERT INTO ` + versions + ` (version_id,tenant_id,environment_ref,workflow_id,version_no,purpose,
 source_revision,schema_version,definition_json,layout_json,definition_digest,dependency_manifest,manifest_digest,
 engine_compatibility,created_by,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`
	_, err := p.tx.ExecContext(ctx, q, v.ID, s.Tenant, s.Environment, v.Workflow, v.Number, v.Purpose, v.Revision,
		v.Compatibility.Schema, v.DSL, v.Layout, v.Digest, v.Manifest,
		v.ManifestDigest, v.Compatibility, caller, v.Created)
	return err
}

// Definitions 使用稳定倒序键集；游标空值不限制第一页。
func (p Postgres) Definitions(ctx context.Context, s domain.Scope, owner, status string, at time.Time, id string,
	limit int) ([]domain.Summary, error) {
	const q = `SELECT ` + summaryColumns + ` FROM ` + definitions + `
 WHERE tenant_id=$1 AND environment_ref=$2 AND status=$3
 AND ($4='' OR owner_ref=$4) AND ($5::timestamptz IS NULL OR (updated_at,workflow_id)<($5,$6::uuid))
 ORDER BY updated_at DESC,workflow_id DESC LIMIT $7`
	var from, cursor any
	if id != "" {
		from, cursor = at, id
	}
	rows, err := p.DB.QueryContext(ctx, q, s.Tenant, s.Environment, status, owner, from, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.Summary{}
	for rows.Next() {
		var item domain.Summary
		if err = rows.Scan(&item.ID, &item.Name, &item.Owner, &item.Status, &item.Updated); err != nil {
			return nil, err
		}
		item.Updated = item.Updated.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// Versions 仅返回摘要，避免分页加载大体积 DSL 和依赖清单。
func (p Postgres) Versions(ctx context.Context, s domain.Scope, id, purpose string, after int64,
	limit int) ([]domain.VersionSummary, error) {
	const q = `SELECT ` + versionColumns + ` FROM ` + versions + ` WHERE ` + scoped + `
 AND ($4='' OR purpose=$4) AND ($5=0 OR version_no<$5) ORDER BY version_no DESC LIMIT $6`
	rows, err := p.DB.QueryContext(ctx, q, s.Tenant, s.Environment, id, purpose, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.VersionSummary{}
	for rows.Next() {
		var item domain.VersionSummary
		if err = rows.Scan(versionFields(&item)...); err != nil {
			return nil, err
		}
		item.Created = item.Created.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// versionFields 确保列表和详情的数据库列顺序一致。
func versionFields(v *domain.VersionSummary) []any {
	return []any{&v.Workflow, &v.ID, &v.Number, &v.Revision, &v.Purpose, &v.Digest, &v.ManifestDigest, &v.Created}
}
