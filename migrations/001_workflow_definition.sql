BEGIN;
CREATE SCHEMA workflow_definition;
CREATE TABLE workflow_definition.workflow_definition (
    workflow_id uuid PRIMARY KEY,
    tenant_id text NOT NULL,
    environment_ref text NOT NULL,
    owner_ref text NOT NULL,
    name text NOT NULL CHECK (length(btrim(name)) > 0),
    status text NOT NULL CHECK (status IN ('ACTIVE','ARCHIVED')),
    draft_revision bigint NOT NULL CHECK (draft_revision > 0),
    draft_schema_version text NOT NULL,
    draft_definition jsonb NOT NULL CHECK (jsonb_typeof(draft_definition) = 'object'),
    draft_layout jsonb NOT NULL CHECK (jsonb_typeof(draft_layout) = 'object'),
    draft_digest text NOT NULL CHECK (draft_digest ~ '^sha256:[0-9a-f]{64}$'),
    next_version_no bigint NOT NULL CHECK (next_version_no > 0),
    created_by text NOT NULL,
    updated_by text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (tenant_id, environment_ref, workflow_id)
);
CREATE INDEX definition_status_page ON workflow_definition.workflow_definition
    (tenant_id, environment_ref, status, updated_at DESC, workflow_id DESC);
CREATE INDEX definition_owner_page ON workflow_definition.workflow_definition
    (tenant_id, environment_ref, owner_ref, status, updated_at DESC, workflow_id DESC);

CREATE TABLE workflow_definition.workflow_version (
    version_id uuid PRIMARY KEY,
    tenant_id text NOT NULL,
    environment_ref text NOT NULL,
    workflow_id uuid NOT NULL,
    version_no bigint NOT NULL CHECK (version_no > 0),
    purpose text NOT NULL CHECK (purpose IN ('DEBUG','RELEASE_CANDIDATE')),
    source_revision bigint NOT NULL CHECK (source_revision > 0),
    schema_version text NOT NULL,
    definition_json jsonb NOT NULL CHECK (jsonb_typeof(definition_json) = 'object'),
    layout_json jsonb NOT NULL CHECK (jsonb_typeof(layout_json) = 'object'),
    definition_digest text NOT NULL CHECK (definition_digest ~ '^sha256:[0-9a-f]{64}$'),
    dependency_manifest jsonb NOT NULL CHECK (jsonb_typeof(dependency_manifest) = 'array'),
    manifest_digest text NOT NULL CHECK (manifest_digest ~ '^sha256:[0-9a-f]{64}$'),
    engine_compatibility jsonb NOT NULL CHECK (jsonb_typeof(engine_compatibility) = 'object'),
    created_by text NOT NULL,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (tenant_id, environment_ref, workflow_id)
        REFERENCES workflow_definition.workflow_definition (tenant_id, environment_ref, workflow_id),
    UNIQUE (tenant_id, environment_ref, workflow_id, version_no),
    UNIQUE (tenant_id, environment_ref, workflow_id, version_id)
);

CREATE TABLE workflow_definition.definition_operation (
    operation_id uuid PRIMARY KEY,
    tenant_id text NOT NULL,
    environment_ref text NOT NULL,
    workflow_id uuid NOT NULL,
    version_id uuid,
    caller_ref text NOT NULL,
    operation_kind text NOT NULL CHECK (operation_kind IN ('CREATE','SAVE','SEAL','PUBLISH','ARCHIVE')),
    idempotency_key text NOT NULL,
    request_digest text NOT NULL CHECK (request_digest ~ '^sha256:[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('PENDING','CONFIRMED','REJECTED','RECONCILING')),
    downstream_ref text,
    receipt_json jsonb NOT NULL CHECK (jsonb_typeof(receipt_json) = 'object'),
    attempt_count integer NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_retry_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK (operation_kind <> 'PUBLISH' OR version_id IS NOT NULL),
    FOREIGN KEY (tenant_id, environment_ref, workflow_id)
        REFERENCES workflow_definition.workflow_definition (tenant_id, environment_ref, workflow_id),
    FOREIGN KEY (tenant_id, environment_ref, workflow_id, version_id)
        REFERENCES workflow_definition.workflow_version (tenant_id, environment_ref, workflow_id, version_id),
    UNIQUE (tenant_id, environment_ref, caller_ref, operation_kind, idempotency_key)
);
CREATE INDEX definition_operation_object ON workflow_definition.definition_operation
    (tenant_id, environment_ref, workflow_id, version_id);
CREATE INDEX definition_operation_due ON workflow_definition.definition_operation
    (tenant_id, environment_ref, next_retry_at, operation_id)
    WHERE state IN ('PENDING','RECONCILING') AND next_retry_at IS NOT NULL;

COMMENT ON TABLE workflow_definition.workflow_definition IS '工作流定义与唯一可变草稿';
COMMENT ON TABLE workflow_definition.workflow_version IS '封存后不可变的定义快照';
COMMENT ON TABLE workflow_definition.definition_operation IS '原键回执及待交接发布意图';
COMMENT ON COLUMN workflow_definition.workflow_definition.draft_revision IS '从一开始递增的草稿修订';
COMMENT ON COLUMN workflow_definition.workflow_version.dependency_manifest IS '经核验的固定依赖，不含凭据';
COMMENT ON COLUMN workflow_definition.definition_operation.receipt_json IS '原响应业务载荷及必要发布意图';
COMMENT ON COLUMN workflow_definition.definition_operation.downstream_ref IS '发布域操作引用，非激活事实';
COMMIT;
