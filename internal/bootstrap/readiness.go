package bootstrap

import (
	"context"
	"database/sql"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// CheckReady 探测 Definition 专用库；生产宿主还需要真实权威拥有者的就绪结果。
// 不自动迁移、不修复权限或访问其他域的数据库；探测不代替逐次业务鉴权或 W1 验收。
func (r Runtime) CheckReady(ctx context.Context) error {
	if r.database == nil {
		return domain.ErrUnavailable
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := checkColumns(probe, r.database); err != nil {
		return err
	}
	if err := checkPermissions(probe, r.database); err != nil {
		return err
	}
	if r.authorityReady != nil && (r.authorityReady(probe) != nil || probe.Err() != nil) {
		return domain.ErrAuthUnavailable
	}
	return nil
}

// checkColumns 检查本版迁移所需的三表及字段说明。如果空库或 002 尚未应用，不对外受理。
// 比较的是最小兼容结构而非连接用户提供的数据库名，实际数据库独占由部署凭据/配置保证。
func checkColumns(ctx context.Context, db *sql.DB) error {
	const q = `SELECT count(DISTINCT c.relname)=3 AND count(*)>=48 AND
 bool_and(col_description(a.attrelid,a.attnum) IS NOT NULL)
 FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON a.attrelid=c.oid
 JOIN pg_catalog.pg_namespace n ON c.relnamespace=n.oid
 WHERE n.nspname='workflow_definition' AND c.relkind='r' AND a.attnum>0 AND NOT a.attisdropped
 AND c.relname IN ('workflow_definition','workflow_version','definition_operation')`
	var ready bool
	if err := db.QueryRowContext(ctx, q).Scan(&ready); err != nil || !ready {
		return domain.ErrUnavailable
	}
	return nil
}

// checkPermissions 对照 grant_runtime.psql 同时核验必需权限与禁止权限。
// 逐列比较有效 UPDATE 权限，定义归属与回执原始证据不可被运行角色改写。
// 所有者及其成员可改变 ACL，不能仅用当前权限位判定最小授权。
func checkPermissions(ctx context.Context, db *sql.DB) error {
	const q = `WITH expected(relname, writable) AS (VALUES
   ('workflow_definition', ARRAY['draft_revision','draft_definition','draft_layout','draft_digest',
      'next_version_no','updated_by','updated_at']),
   ('definition_operation', ARRAY['state','attempt_count','next_retry_at','updated_at','downstream_ref']),
   ('workflow_version', ARRAY[]::text[])
 ), own_schema AS (
   SELECT oid, nspowner FROM pg_catalog.pg_namespace WHERE nspname='workflow_definition'
 )
 SELECT current_setting('server_version_num')::integer>=150000
 AND (SELECT has_schema_privilege(oid,'USAGE') AND NOT has_schema_privilege(oid,'CREATE')
   AND NOT pg_has_role(nspowner,'MEMBER') FROM own_schema)
 AND NOT (SELECT rolsuper OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls
   FROM pg_catalog.pg_roles WHERE rolname=current_user)
 AND (SELECT count(*)=3 AND bool_and(
   NOT pg_has_role(t.relowner,'MEMBER')
   AND has_table_privilege(t.oid,'SELECT') AND has_table_privilege(t.oid,'INSERT')
   AND NOT has_table_privilege(t.oid,'DELETE') AND NOT has_table_privilege(t.oid,'TRUNCATE')
   AND NOT has_table_privilege(t.oid,'UPDATE')
   AND (SELECT count(*) FILTER (WHERE a.attname::text=ANY(e.writable))=cardinality(e.writable)
     AND bool_and(has_column_privilege(t.oid,a.attnum,'UPDATE')=(a.attname::text=ANY(e.writable)))
     FROM pg_catalog.pg_attribute a WHERE a.attrelid=t.oid AND a.attnum>0 AND NOT a.attisdropped)
   ) FROM expected e JOIN pg_catalog.pg_class t ON t.relname=e.relname AND t.relkind='r'
   JOIN own_schema n ON n.oid=t.relnamespace)`
	var ready bool
	if err := db.QueryRowContext(ctx, q).Scan(&ready); err != nil || !ready {
		return domain.ErrUnavailable
	}
	return nil
}
