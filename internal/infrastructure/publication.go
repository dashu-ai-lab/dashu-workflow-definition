package infrastructure

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Claim 用单条 SQL 原子领取到期意图，完成后就释放行锁，不持锁访问发布域。
// attempt_count 同时是领取纪元，next_retry_at 同时是可重领时间；崩溃后可由其他实例接续。
func (p Postgres) Claim(ctx context.Context, s domain.Scope, now, until time.Time) (application.Claim, error) {
	const q = `WITH due AS (
  SELECT operation_id FROM workflow_definition.definition_operation
  WHERE tenant_id=$1 AND environment_ref=$2 AND operation_kind='PUBLISH'
    AND state IN ('PENDING','RECONCILING') AND next_retry_at<=$3
  ORDER BY next_retry_at,operation_id FOR UPDATE SKIP LOCKED LIMIT 1
 ) UPDATE workflow_definition.definition_operation AS o
 SET state='RECONCILING',attempt_count=o.attempt_count+1,next_retry_at=$4,updated_at=$3
 FROM due WHERE o.operation_id=due.operation_id
 RETURNING o.operation_id,o.workflow_id,o.version_id,o.operation_kind,o.state,o.created_at,o.updated_at,
   o.caller_ref,o.attempt_count,o.receipt_json->'intent'`
	c := application.Claim{Scope: s}
	r := &c.Receipt
	var raw []byte
	err := p.DB.QueryRowContext(ctx, q, s.Tenant, s.Environment, now, until).
		Scan(&r.ID, &r.Workflow, &r.Version, &r.Kind, &r.State,
			&r.Created, &r.Updated, &c.Caller, &c.Epoch, &raw)
	if err != nil {
		return c, missing(err, domain.ErrNotFound)
	}
	err = json.Unmarshal(raw, &c.Intent)
	return c, err
}

// Finish 比较确切领取纪元和租约。晚到的旧响应不能覆盖其他进程的确认。
func (p Postgres) Finish(ctx context.Context, c application.Claim, now, retry time.Time,
	state string, ref *string) error {
	const q = `UPDATE workflow_definition.definition_operation
 SET state=$1,updated_at=$2,next_retry_at=CASE WHEN $1='RECONCILING' THEN $3::timestamptz ELSE NULL END,
 downstream_ref=$4
 WHERE tenant_id=$5 AND environment_ref=$6 AND operation_id=$7 AND attempt_count=$8 AND state='RECONCILING'
 AND next_retry_at>$2`
	res, err := p.DB.ExecContext(ctx, q, state, now, retry, ref,
		c.Scope.Tenant, c.Scope.Environment, c.Receipt.ID, c.Epoch)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); n != 1 || err != nil {
		return domain.ErrState
	}
	return nil
}
