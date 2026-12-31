// Package infrastructure 提供 PostgreSQL 持久化实现，不承担对象级授权决策。
package infrastructure

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/application"
	"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"
)

// Postgres 使用专属定义库，不能连接控制面、引擎或 Governance 的业务表。
type Postgres struct{ DB *sql.DB }

type sqlRead interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// postgresTx 只能在 Transact 持有的本地事务中读取锁定的草稿或提交写入。
type postgresTx struct{ tx *sql.Tx }

// Transact 先按命令键取事务锁，再决定重放或执行。碰撞至多增加串行等待；唯一键才是数据约束。
func (p Postgres) Transact(ctx context.Context, k application.WriteKey,
	fn func(application.Tx) (application.Replay, error)) (application.Replay, error) {
	tx, err := p.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return application.Replay{}, err
	}
	defer tx.Rollback()
	lock := domain.Digest([]string{k.Scope.Tenant, k.Scope.Environment, k.Caller, k.Kind, k.Key})
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lock); err != nil {
		return application.Replay{}, err
	}
	replay, hit, err := getReplay(ctx, tx, k)
	if err != nil {
		return application.Replay{}, err
	}
	if !hit {
		replay, err = fn(postgresTx{tx})
		if err != nil {
			return application.Replay{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return application.Replay{}, err
	}
	return replay, nil
}

// Replay 供封存前的非事务核验使用。真正写入前还会在事务锁内检查。
func (p Postgres) Replay(ctx context.Context, k application.WriteKey) (application.Replay, bool, error) {
	return getReplay(ctx, p.DB, k)
}

// getReplay 同键异参返回冲突，结构化数据库列只保存可比较的摘要。
func getReplay(ctx context.Context, db sqlRead, k application.WriteKey) (application.Replay, bool, error) {
	const q = `SELECT request_digest,receipt_json->>'original' FROM workflow_definition.definition_operation
 WHERE tenant_id=$1 AND environment_ref=$2 AND caller_ref=$3 AND operation_kind=$4 AND idempotency_key=$5`
	var digest, body string
	row := db.QueryRowContext(ctx, q, k.Scope.Tenant, k.Scope.Environment, k.Caller, k.Kind, k.Key)
	err := row.Scan(&digest, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return application.Replay{}, false, nil
	}
	if err != nil {
		return application.Replay{}, false, err
	}
	if digest != k.Digest {
		return application.Replay{}, false, domain.ErrReplay
	}
	var r application.Replay
	err = json.Unmarshal([]byte(body), &r)
	return r, err == nil, err
}

// Record 用字符串保存原响应，使 JSONB 不重新排序或者改写其数字表示。
func (p postgresTx) Record(ctx context.Context, k application.WriteKey, r domain.Receipt, result application.Replay,
	intent *application.Intent) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(struct {
		Original string              `json:"original"`
		Intent   *application.Intent `json:"intent,omitempty"`
	}{string(raw), intent})
	if err != nil {
		return err
	}
	const q = `INSERT INTO workflow_definition.definition_operation
 (operation_id,tenant_id,environment_ref,workflow_id,version_id,caller_ref,operation_kind,idempotency_key,
 request_digest,state,receipt_json,created_at,updated_at,next_retry_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$12,CASE WHEN $7='PUBLISH' THEN $12::timestamptz ELSE NULL END)`
	_, err = p.tx.ExecContext(ctx, q, r.ID, k.Scope.Tenant, k.Scope.Environment,
		r.Workflow, r.Version, k.Caller, k.Kind, k.Key, k.Digest, r.State, payload, r.Created)
	return err
}

// Receipt 查询的是当前交接状态；不同于幂等重放保存的原始 HTTP 结果。
func (p Postgres) Receipt(ctx context.Context, s domain.Scope, id string) (domain.Receipt, error) {
	const q = `SELECT operation_id,workflow_id,version_id,operation_kind,state,downstream_ref,created_at,updated_at
 FROM workflow_definition.definition_operation WHERE tenant_id=$1 AND environment_ref=$2 AND operation_id=$3`
	var r domain.Receipt
	row := p.DB.QueryRowContext(ctx, q, s.Tenant, s.Environment, id)
	err := row.Scan(&r.ID, &r.Workflow, &r.Version, &r.Kind, &r.State,
		&r.Downstream, &r.Created, &r.Updated)
	return r, missing(err, domain.ErrNotFound)
}

// missing 将不存在映射到领域错误，其他错误交给传输层统一遮蔽。
func missing(err, target error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return target
	}
	return err
}
