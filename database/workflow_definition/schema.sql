-- 大树设计态定义库统一空库基线 SQL：逻辑库 workflow-definition / 库名与 Schema workflow_definition。
-- 文件名统一为 schema.sql；代码目录按库名 workflow_definition/ 隔离；按最终裁决 ./database/{库名}/schema.sql 为唯一现行口径。原 database/dashu-workflow-definition/workflow-definition/workflow_definition.sql 正式基线表述、<库名>.sql 正式入口与 check_layout.py 登记／跨仓改造清单一并废弃；依据 openspec/changes/archive/2026-12-29-dashu-metering-db/prompt.md。
-- 依据：大树总体技术方案 V3.5 §11、大树工作流定义服务技术方案 V1.0 §2/§2B/§3/§4/§5、大树 Workflow Definition API 接口详细设计-正式版 V1.0 §1/§1.1/§2B.2–2B.5、数据库设计规范 V1.1，以及 openspec/changes/archive/2026-12-29-dashu-workflow-definition-db/design.md 的 5 组 11 张目标表裁决。
-- 所有环境（开发／测试／生产）统一使用本文件建空库，不按环境复制、派生或改写 DDL，不设 candidate/、_review/、评审索引或第二份基线 SQL；环境差异只在连接、账号、凭据与 grants/ 授权配置。
-- 由 DBA 用 psql -X --single-transaction -v ON_ERROR_STOP=1 -f 在目标空库单事务执行；结构未冻结（WDDB-G1/WDDB-G2 仍为 GATE_PENDING），本文件即唯一现行口径，不另设正式入口、不改变 SERVICES/check_layout.py 登记。
-- 本文件只含首版定义库 8 张表；候选 component_seal_block（后续组件在线下架阻断）默认关闭，不进入基线。
-- 两库各自独立数据库、所有者、连接、运行角色与事务；本文件全部引用限于 workflow_definition 单库，无跨库外键或 JOIN。
-- 每个逻辑库独立执行；角色授权由 grants/ 按需配置。仅用于全新空库，不执行历史迁移、不回填、不启用候选。

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

CREATE SCHEMA workflow_definition;

SET default_tablespace = '';
SET default_table_access_method = heap;

-- B · 空间与归属 -----------------------------------------------------------

CREATE TABLE workflow_definition.workflow_spaces (
    -- 可信部署环境引用，用于环境隔离与作用域组合键；取值：最多 256 字符，必填，由受信服务上下文给出，不接受客户端自报。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与空间构成作用域；取值：最多 160 字符，必填，由受信服务上下文给出。
    tenant_id varchar(160) NOT NULL,
    -- 空间标识，服务生成的 UUID 字符串；取值：uuid，必填，跨边界对象不可见时按接口规则隐藏。
    space_id uuid NOT NULL,
    -- 空间类型，决定初始化方式与唯一键；取值：PERSONAL（同企业员工唯一）或 SHARED，必填。
    space_kind text NOT NULL,
    -- 空间生命周期状态；取值：ACTIVE 或 ARCHIVED，默认 ACTIVE，必填，归档不级联删除或停用。
    status text DEFAULT 'ACTIVE' NOT NULL,
    -- 个人空间所属企业员工稳定引用；取值：不透明字符串，最多 160 字符，个人空间必填、共享空间必须为空，由准入契约校验。
    owner_employee_ref varchar(160),
    -- 空间名称，用于创作台与 BFF 展示；取值：最多 200 字符，必填。
    name varchar(200) NOT NULL,
    -- 空间说明，用于展示；取值：文本，可空，description 为空串表示清空。
    description text,
    -- 空间自身修订，成员变更、改名、改说明与归档均推进；取值：正整数，默认 1，必填，由服务端条件写维护。
    space_revision bigint DEFAULT 1 NOT NULL,
    -- 强 ETag 绑定的当前修订事实；取值：带双引号的 3–160 字符强标签，必填，绑定资源类型、对象 ID 与当前修订，由接口契约校验。
    etag_tag varchar(160) NOT NULL,
    -- 归档理由；取值：文本，可空，归档状态必填、启用状态必须为空，由空间归档契约校验。
    archive_reason text,
    -- 归档证据引用，用于可授权管理员查看归档记录；取值：不透明字符串，可空，由空间归档契约校验。
    archive_evidence_ref text,
    -- 空间创建时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 空间有效变更更新时点；取值：timestamptz，默认当前时点，必填，列默认值不负责更新，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_spaces PRIMARY KEY (environment_ref, tenant_id, space_id),
    CONSTRAINT ck_workflow_spaces_kind CHECK (space_kind IN ('PERSONAL', 'SHARED')),
    CONSTRAINT ck_workflow_spaces_status CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    CONSTRAINT ck_workflow_spaces_personal CHECK (
        (space_kind = 'PERSONAL' AND owner_employee_ref IS NOT NULL)
        OR (space_kind = 'SHARED' AND owner_employee_ref IS NULL)
    ),
    CONSTRAINT ck_workflow_spaces_name CHECK (length(name) > 0),
    CONSTRAINT ck_workflow_spaces_revision CHECK (space_revision >= 1),
    CONSTRAINT ck_workflow_spaces_etag CHECK (char_length(etag_tag) BETWEEN 3 AND 160),
    CONSTRAINT ck_workflow_spaces_archive CHECK (
        (status = 'ARCHIVED' AND archive_reason IS NOT NULL)
        OR (status = 'ACTIVE' AND archive_reason IS NULL AND archive_evidence_ref IS NULL)
    )
);

COMMENT ON TABLE workflow_definition.workflow_spaces IS '定义库拥有的个人与共享空间归属及自身修订；空间角色不授予资源、试运行或发布批准权，归档后禁止新建、迁入与成员变更';

-- 同企业员工恰有一个启用的个人空间，由首次进入时的原子唯一初始化保证。
CREATE UNIQUE INDEX uk_workflow_spaces_personal_active
    ON workflow_definition.workflow_spaces (environment_ref, tenant_id, owner_employee_ref)
    WHERE space_kind = 'PERSONAL' AND status = 'ACTIVE';

-- 列表按 (updated_at, space_id) 稳定排序，游标绑定筛选、排序与授权范围。
CREATE INDEX idx_workflow_spaces_listing
    ON workflow_definition.workflow_spaces (environment_ref, tenant_id, status, updated_at DESC, space_id DESC);

CREATE TABLE workflow_definition.workflow_space_members (
    -- 可信部署环境引用，与租户、空间共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与空间共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 所属空间标识，指向同域空间父表；取值：uuid，必填，禁止跨域或跨租户引用。
    space_id uuid NOT NULL,
    -- 企业员工稳定引用，成员主键之一；取值：不透明字符串，最多 160 字符，必填，只接纳同企业有效员工，禁止自报租户。
    member_ref varchar(160) NOT NULL,
    -- 空间角色模板；取值：ADMIN、EDITOR 或 RUNNER，必填，不授予独立资源权限、试运行或发布批准。
    role text NOT NULL,
    -- 成员关系状态；取值：ACTIVE 或 REMOVED，默认 ACTIVE，必填，退出或移除后释放本关系但不自动取消已受理任务。
    member_status text DEFAULT 'ACTIVE' NOT NULL,
    -- 本次成员变更推进后的空间修订；取值：正整数，必填，由同一本地事务条件写维护。
    space_revision bigint NOT NULL,
    -- 关系建立时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 关系有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_space_members PRIMARY KEY (environment_ref, tenant_id, space_id, member_ref),
    CONSTRAINT ck_workflow_space_members_role CHECK (role IN ('ADMIN', 'EDITOR', 'RUNNER')),
    CONSTRAINT ck_workflow_space_members_status CHECK (member_status IN ('ACTIVE', 'REMOVED')),
    CONSTRAINT ck_workflow_space_members_ref CHECK (length(member_ref) > 0),
    CONSTRAINT ck_workflow_space_members_revision CHECK (space_revision >= 1),
    CONSTRAINT fk_workflow_space_members_space FOREIGN KEY (environment_ref, tenant_id, space_id)
        REFERENCES workflow_definition.workflow_spaces (environment_ref, tenant_id, space_id)
);

COMMENT ON TABLE workflow_definition.workflow_space_members IS '定义库拥有的空间成员关系，每人一条；重复关系拒绝，最后一位有效管理员受保护，成员变更与空间修订同一事务提交';

-- 按成员反查可见空间，供列表逐对象过滤与退出后的重放验权。
CREATE INDEX idx_workflow_space_members_by_member
    ON workflow_definition.workflow_space_members (environment_ref, tenant_id, member_ref, member_status);

-- C · 定义身份与唯一草稿 ---------------------------------------------------

CREATE TABLE workflow_definition.workflow_definitions (
    -- 可信部署环境引用，用于环境隔离与作用域组合键；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与工作流构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 工作流标识，服务生成的 UUID 字符串；取值：uuid，必填，迁入按原 ID 更新归属且不复制应用。
    workflow_id uuid NOT NULL,
    -- 所属空间标识，指向同域空间父表；取值：uuid，必填，跨边界对象不可见时按接口规则隐藏。
    space_id uuid NOT NULL,
    -- 定义归属主体引用；取值：不透明字符串，最多 160 字符，必填，不得与目标空间授权冲突。
    owner_ref varchar(160) NOT NULL,
    -- 工作流名称，用于摘要展示；取值：最多 200 字符，必填。
    name varchar(200) NOT NULL,
    -- 定义生命周期状态；取值：ACTIVE 或 ARCHIVED，默认 ACTIVE，必填，归档不承担撤销、取消、回滚或物理删除。
    status text DEFAULT 'ACTIVE' NOT NULL,
    -- 工作流自身修订，独立于空间与草稿修订；取值：正整数，默认 1，必填，迁入与状态变更按条件写推进。
    definition_revision bigint DEFAULT 1 NOT NULL,
    -- 生命周期操作执行纪元，用于恢复与接管排除旧执行者；取值：正整数，默认 1，必填，单调不回退。
    lifecycle_epoch bigint DEFAULT 1 NOT NULL,
    -- 已持久阻断的在途生命周期类别；取值：TRANSFER、ARCHIVE、PUBLICATION 或 DEBUG，可空，阻断释放后置空，由门禁契约校验。
    in_flight_kind text,
    -- 归档理由；取值：文本，可空，归档状态必填、启用状态必须为空，由工作流归档契约校验。
    archive_reason text,
    -- 归档证据引用，用于权威接续查证；取值：不透明字符串，可空，由工作流归档契约校验。
    archive_evidence_ref text,
    -- 定义创建时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 定义有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_definitions PRIMARY KEY (environment_ref, tenant_id, workflow_id),
    CONSTRAINT ck_workflow_definitions_owner CHECK (length(owner_ref) > 0),
    CONSTRAINT ck_workflow_definitions_name CHECK (length(name) > 0),
    CONSTRAINT ck_workflow_definitions_status CHECK (status IN ('ACTIVE', 'ARCHIVED')),
    CONSTRAINT ck_workflow_definitions_revision CHECK (definition_revision >= 1),
    CONSTRAINT ck_workflow_definitions_epoch CHECK (lifecycle_epoch >= 1),
    CONSTRAINT ck_workflow_definitions_in_flight CHECK (in_flight_kind IS NULL OR in_flight_kind IN ('TRANSFER', 'ARCHIVE', 'PUBLICATION', 'DEBUG')),
    CONSTRAINT ck_workflow_definitions_archive CHECK (
        (status = 'ARCHIVED' AND archive_reason IS NOT NULL)
        OR (status = 'ACTIVE' AND archive_reason IS NULL AND archive_evidence_ref IS NULL)
    ),
    CONSTRAINT fk_workflow_definitions_space FOREIGN KEY (environment_ref, tenant_id, space_id)
        REFERENCES workflow_definition.workflow_spaces (environment_ref, tenant_id, space_id)
);

COMMENT ON TABLE workflow_definition.workflow_definitions IS '定义库拥有的工作流身份、空间归属与生命周期纪元；空间修订不替代草稿修订，迁入只更新归属并推进修订';

CREATE INDEX idx_workflow_definitions_by_space
    ON workflow_definition.workflow_definitions (environment_ref, tenant_id, space_id, status, updated_at DESC, workflow_id DESC);

CREATE TABLE workflow_definition.workflow_drafts (
    -- 可信部署环境引用，与租户、工作流共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与工作流共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 工作流标识，一工作流恰有一份唯一可变草稿；取值：uuid，必填，指向同域定义父表。
    workflow_id uuid NOT NULL,
    -- 草稿修订，影响 DSL、布局或草稿元数据的写均推进；取值：正十进制语义的整数，默认 1，必填，由强 ETag 条件写维护。
    draft_revision bigint DEFAULT 1 NOT NULL,
    -- 草稿所用 DSL Schema 版本，由 Definition 按实际保存修订读取；取值：1.0 或 1.1，必填，不由客户端、BFF 或缺省值猜测。
    dsl_schema_version varchar(16) NOT NULL,
    -- 规范 DSL 全文（含节点、连线、策略与配置）；取值：jsonb 对象，必填，未完成图可保存但不可封存，不藏业务唯一键或凭据。
    dsl jsonb NOT NULL,
    -- 仅设计态的画布布局；取值：jsonb 对象，可空，不参与 definition_digest 或执行摘要。
    layout jsonb,
    -- 当前草稿内容摘要，用于版本复用与双摘要核对；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填。
    draft_digest varchar(71) NOT NULL,
    -- 强 ETag 绑定的当前草稿修订事实；取值：带双引号的 3–160 字符强标签，必填，过期标签返回 412001 且保留本地编辑。
    etag_tag varchar(160) NOT NULL,
    -- 草稿创建时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 草稿有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_drafts PRIMARY KEY (environment_ref, tenant_id, workflow_id),
    CONSTRAINT ck_workflow_drafts_revision CHECK (draft_revision >= 1),
    CONSTRAINT ck_workflow_drafts_schema CHECK (dsl_schema_version IN ('1.0', '1.1')),
    CONSTRAINT ck_workflow_drafts_dsl CHECK (jsonb_typeof(dsl) = 'object'),
    CONSTRAINT ck_workflow_drafts_layout CHECK (layout IS NULL OR jsonb_typeof(layout) = 'object'),
    CONSTRAINT ck_workflow_drafts_digest CHECK (draft_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_drafts_etag CHECK (char_length(etag_tag) BETWEEN 3 AND 160),
    CONSTRAINT fk_workflow_drafts_definition FOREIGN KEY (environment_ref, tenant_id, workflow_id)
        REFERENCES workflow_definition.workflow_definitions (environment_ref, tenant_id, workflow_id)
);

COMMENT ON TABLE workflow_definition.workflow_drafts IS '定义库拥有的一工作流唯一可变草稿；独立诊断只读不生成版本或校验票据，保存按当前草稿修订与强标签条件更新';

-- D · 不可变封存版本 -------------------------------------------------------

CREATE TABLE workflow_definition.workflow_versions (
    -- 可信部署环境引用，与租户、工作流共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与工作流共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 所属工作流标识，指向同域定义父表；取值：uuid，必填，迁入不改写历史封存。
    workflow_id uuid NOT NULL,
    -- 封存版本标识，服务生成的 UUID 字符串；取值：uuid，必填，按确切版本读回，不回退到最新版本。
    version_id uuid NOT NULL,
    -- 版本序号，接口以正十进制字符串表示以避免前端精度损失；取值：正整数，必填，工作流内唯一，由服务端分配。
    version_no bigint NOT NULL,
    -- 封存所依赖的草稿源修订；取值：正整数，必填，提交时复核草稿修订仍匹配。
    source_revision bigint NOT NULL,
    -- 封存用途，决定可发布/调试边界；取值：DEBUG 或 RELEASE_CANDIDATE，必填，调用方不得据此推断已发布或已授权。
    purpose text NOT NULL,
    -- 封存 DSL Schema 版本；取值：1.0 或 1.1，必填，1.0 历史按原摘要规则读取、不补锁或重算。
    dsl_schema_version varchar(16) NOT NULL,
    -- 经验证、补齐默认值并按 RFC 8785 JCS 规范化后的完整 DSL；取值：jsonb 对象，必填，读取不再套用新默认值。
    canonical_dsl jsonb NOT NULL,
    -- 封存时的设计态布局快照；取值：jsonb 对象，可空，不计入 definition_digest。
    layout jsonb,
    -- 对完整规范 DSL 计算的定义摘要；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填，不含布局或回执字段。
    definition_digest varchar(71) NOT NULL,
    -- 对组件锁、依赖清单、节点归因计算出的清单摘要；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填。
    manifest_digest varchar(71) NOT NULL,
    -- 完整已封存依赖集合（1.1 去重后最多 100 项）；取值：jsonb 数组，必填，不截断、不分页伪造摘要，由封存契约校验。
    dependency_manifest jsonb NOT NULL,
    -- 1.1 逐节点组件锁（node_path／type／node_version／contract_digest）；取值：jsonb 数组，可空，仅 1.1 必填，与所有节点一一对应。
    component_locks jsonb,
    -- 1.1 逐节点依赖归因（node_path／dependency_keys）；取值：jsonb 数组，可空，仅 1.1 必填，空归因项不得遗漏。
    node_dependency_keys jsonb,
    -- 引擎兼容契约（dsl_schema_version／node_registry_revision／engine_contract_major）；取值：jsonb 对象，必填，由封存契约校验。
    engine_compatibility jsonb NOT NULL,
    -- 封存时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填，历史版本只读、禁止修改或物理删除。
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_versions PRIMARY KEY (environment_ref, tenant_id, workflow_id, version_id),
    CONSTRAINT ck_workflow_versions_version_no CHECK (version_no >= 1),
    CONSTRAINT ck_workflow_versions_source_revision CHECK (source_revision >= 1),
    CONSTRAINT ck_workflow_versions_purpose CHECK (purpose IN ('DEBUG', 'RELEASE_CANDIDATE')),
    CONSTRAINT ck_workflow_versions_schema CHECK (dsl_schema_version IN ('1.0', '1.1')),
    CONSTRAINT ck_workflow_versions_definition_digest CHECK (definition_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_versions_manifest_digest CHECK (manifest_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_versions_canonical_dsl CHECK (jsonb_typeof(canonical_dsl) = 'object'),
    CONSTRAINT ck_workflow_versions_layout CHECK (layout IS NULL OR jsonb_typeof(layout) = 'object'),
    CONSTRAINT ck_workflow_versions_dependency_manifest CHECK (jsonb_typeof(dependency_manifest) = 'array'),
    CONSTRAINT ck_workflow_versions_engine_compatibility CHECK (jsonb_typeof(engine_compatibility) = 'object'),
    CONSTRAINT ck_workflow_versions_1_1_locks CHECK (
        (dsl_schema_version = '1.1' AND jsonb_typeof(component_locks) = 'array' AND jsonb_typeof(node_dependency_keys) = 'array')
        OR (dsl_schema_version = '1.0' AND component_locks IS NULL AND node_dependency_keys IS NULL)
    ),
    CONSTRAINT uk_workflow_versions_no UNIQUE (environment_ref, tenant_id, workflow_id, version_no),
    CONSTRAINT fk_workflow_versions_definition FOREIGN KEY (environment_ref, tenant_id, workflow_id)
        REFERENCES workflow_definition.workflow_definitions (environment_ref, tenant_id, workflow_id)
);

COMMENT ON TABLE workflow_definition.workflow_versions IS '定义库拥有的一行一不可变封存版本；封存独立完整校验后原子写版本与回执，失败不生成版本，不拆节点业务库、不重复保存组件声明';

CREATE INDEX idx_workflow_versions_listing
    ON workflow_definition.workflow_versions (environment_ref, tenant_id, workflow_id, created_at DESC, version_no DESC);

-- E · 操作、回执、交接与生命周期门禁 ---------------------------------------

CREATE TABLE workflow_definition.workflow_operations (
    -- 可信部署环境引用，与租户、操作共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与操作共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 本域操作标识，服务生成的 UUID 字符串；取值：uuid，必填，发布交接以它作为固定下游键，不转用 BFF 幂等键。
    operation_id uuid NOT NULL,
    -- 关联工作流标识，指向同域定义父表；取值：uuid，必填，跨域只存稳定引用。
    workflow_id uuid NOT NULL,
    -- 关联的确切版本标识；取值：uuid，可空，非版本类操作为空，由操作契约校验，存在时指向同域封存版本。
    version_id uuid,
    -- 本域操作类别；取值：CREATE、SAVE、SEAL、PUBLISH 或 ARCHIVE，必填，与回执 kind 一致。
    kind text NOT NULL,
    -- 本域动作或交接结果状态；取值：PENDING、CONFIRMED、REJECTED 或 RECONCILING，必填，不代表发布域已生效。
    state text NOT NULL,
    -- 稳定业务调用者／原员工稳定主体与代理服务稳定主体组合；取值：不透明字符串，最多 256 字符，必填，不接受自报主体或短期委托。
    caller_ref varchar(256) NOT NULL,
    -- 调用方生成的原幂等键，构成键域的一部分；取值：1–256 字符不透明字符串，必填，每次真实新意图用新键。
    idempotency_key varchar(256) NOT NULL,
    -- 服务端秘密保护的规范化请求摘要，覆盖目标路径、条件及请求；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填，不含令牌与追踪头。
    request_digest varchar(71) NOT NULL,
    -- 可重放的稳定回执（状态、正文与业务响应头）；取值：jsonb 对象，可空，同键同参返回原回执、异参 409002，由接口契约校验。
    replay_response jsonb,
    -- 脱敏审计意图引用，与状态、摘要、回执同事务写入；取值：不透明字符串，可空，审计结果仍归审计域。
    audit_intent_ref text,
    -- 脱敏技术追踪引用，用于按索引找到权威结论；取值：不透明字符串，可空，不记录凭据或源码正文。
    trace_ref text,
    -- 发布域返回的权威下游引用；取值：不透明字符串，可空，仅在交接确认后填写，不得以旧回执覆盖新代次。
    downstream_ref text,
    -- 操作创建时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 操作有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_operations PRIMARY KEY (environment_ref, tenant_id, operation_id),
    CONSTRAINT ck_workflow_operations_kind CHECK (kind IN ('CREATE', 'SAVE', 'SEAL', 'PUBLISH', 'ARCHIVE')),
    CONSTRAINT ck_workflow_operations_state CHECK (state IN ('PENDING', 'CONFIRMED', 'REJECTED', 'RECONCILING')),
    CONSTRAINT ck_workflow_operations_caller CHECK (length(caller_ref) > 0),
    CONSTRAINT ck_workflow_operations_idempotency_key CHECK (char_length(idempotency_key) BETWEEN 1 AND 256),
    CONSTRAINT ck_workflow_operations_request_digest CHECK (request_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_operations_replay CHECK (replay_response IS NULL OR jsonb_typeof(replay_response) = 'object'),
    CONSTRAINT uk_workflow_operations_idempotency UNIQUE (environment_ref, tenant_id, caller_ref, kind, idempotency_key),
    CONSTRAINT fk_workflow_operations_definition FOREIGN KEY (environment_ref, tenant_id, workflow_id)
        REFERENCES workflow_definition.workflow_definitions (environment_ref, tenant_id, workflow_id),
    CONSTRAINT fk_workflow_operations_version FOREIGN KEY (environment_ref, tenant_id, workflow_id, version_id)
        REFERENCES workflow_definition.workflow_versions (environment_ref, tenant_id, workflow_id, version_id)
);

COMMENT ON TABLE workflow_definition.workflow_operations IS '定义库拥有的本域操作与幂等回执；先鉴权、再核对原键、最后判当前强 ETag，结果未知先按原键查证，不换键补发';

CREATE INDEX idx_workflow_operations_listing
    ON workflow_definition.workflow_operations (environment_ref, tenant_id, workflow_id, created_at DESC, operation_id DESC);

CREATE TABLE workflow_definition.workflow_publication_handoffs (
    -- 可信部署环境引用，与租户、操作共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与操作共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 本域操作标识，指向本域操作回执；取值：uuid，必填，固定下游键一经固化不可换键重发。
    operation_id uuid NOT NULL,
    -- 固定下游键，目标链路使用本域 operation_id；取值：不透明字符串，最多 160 字符，必填，同租户环境内唯一。
    downstream_key varchar(160) NOT NULL,
    -- 取自审批原输入读回的非空发布目标引用，原样透传；取值：1–128 字符，仅限 [A-Za-z0-9_.:-]，必填，不得用审批 ID 或绑定 ID 拼接。
    release_target_ref varchar(128) NOT NULL,
    -- 发布域返回的绑定标识；取值：不透明字符串，最多 160 字符，必填，由目标解析结果固化，不重新解析成新绑定。
    binding_id varchar(160) NOT NULL,
    -- 固化的原 {publication} 提交材料，用于原键同材料重交与查证；取值：jsonb 对象，必填，不换键重发、不含员工令牌或凭据。
    publication jsonb NOT NULL,
    -- 锁定的定义摘要，用于目标元组核对；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填。
    definition_digest varchar(71) NOT NULL,
    -- 锁定的清单摘要，用于目标元组核对；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填。
    manifest_digest varchar(71) NOT NULL,
    -- 首次调用前持久标记「可能已写入」，用于接管后查证；取值：true 或 false，默认 false，必填，已尝试或无法证明未尝试时置 true。
    possibly_written boolean DEFAULT false NOT NULL,
    -- 交接状态，只描述本域向发布域交接结果；取值：PENDING、RECONCILING、REJECTED 或 CONFIRMED，默认 PENDING，必填，不是审批通过或环境生效。
    handoff_state text DEFAULT 'PENDING' NOT NULL,
    -- 发布域权威下游引用；取值：不透明字符串，可空，CONFIRMED 必填，由权威读回核对，响应丢失不伪造回滚。
    downstream_ref text,
    -- 权威提交或永久拒绝证据引用；取值：不透明字符串，可空，终态必填，委托过期或查证不可用不构成永久拒绝证据。
    evidence_ref text,
    -- 异步委托恢复所需的原员工主体引用（非凭据事实）；取值：不透明字符串，最多 160 字符，可空，不保存员工令牌或短期委托。
    origin_employee_ref varchar(160),
    -- 意图创建时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 交接有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_publication_handoffs PRIMARY KEY (environment_ref, tenant_id, operation_id),
    CONSTRAINT ck_workflow_publication_handoffs_downstream_key CHECK (length(downstream_key) > 0),
    CONSTRAINT ck_workflow_publication_handoffs_target_ref CHECK (release_target_ref ~ '^[A-Za-z0-9_.:-]{1,128}$'),
    CONSTRAINT ck_workflow_publication_handoffs_binding CHECK (length(binding_id) > 0),
    CONSTRAINT ck_workflow_publication_handoffs_publication CHECK (jsonb_typeof(publication) = 'object'),
    CONSTRAINT ck_workflow_publication_handoffs_definition_digest CHECK (definition_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_publication_handoffs_manifest_digest CHECK (manifest_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_publication_handoffs_state CHECK (handoff_state IN ('PENDING', 'RECONCILING', 'REJECTED', 'CONFIRMED')),
    CONSTRAINT ck_workflow_publication_handoffs_terminal CHECK (
        (handoff_state = 'CONFIRMED' AND downstream_ref IS NOT NULL)
        OR (handoff_state = 'REJECTED' AND evidence_ref IS NOT NULL)
        OR handoff_state IN ('PENDING', 'RECONCILING')
    ),
    CONSTRAINT uk_workflow_publication_handoffs_downstream_key UNIQUE (environment_ref, tenant_id, downstream_key),
    CONSTRAINT fk_workflow_publication_handoffs_operation FOREIGN KEY (environment_ref, tenant_id, operation_id)
        REFERENCES workflow_definition.workflow_operations (environment_ref, tenant_id, operation_id)
);

COMMENT ON TABLE workflow_definition.workflow_publication_handoffs IS '定义库拥有的发布意图与固定下游键；首次提交与 PUBLICATION_PENDING 同一本地事务登记，ABSENT 且条件齐备才可同键同材料重交';

CREATE TABLE workflow_definition.workflow_lifecycle_gates (
    -- 可信部署环境引用，与租户、门禁意图共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 可信租户标识，与门禁意图共同构成作用域；取值：最多 160 字符，必填。
    tenant_id varchar(160) NOT NULL,
    -- 门禁类别，统一串行边界；取值：LIFECYCLE（迁入／归档阻断）、DEBUG_ADMISSION 或 PUBLICATION_ADMISSION，必填。
    gate_kind text NOT NULL,
    -- 原意图标识，受理门禁为 admission_id、生命周期为原幂等操作标识；取值：不透明字符串，最多 160 字符，必填，坐标不可改写。
    gate_ref varchar(160) NOT NULL,
    -- 关联工作流标识；取值：uuid，可空，空间级生命周期门禁可为空，存在时指向同域定义父表。
    workflow_id uuid,
    -- 关联空间标识；取值：uuid，可空，存在时指向同域空间父表，用于空间归档与迁入串行。
    space_id uuid,
    -- 门禁状态；取值：BLOCKING（生命周期在途）、OPEN 或 CLOSED，必填，CLOSED 不可重开、不返回过期许可。
    state text NOT NULL,
    -- 发布生效动作；取值：ACTIVATE 或 ROLLBACK，可空，PUBLICATION_ADMISSION 必填，纯停用不要求 OPEN。
    action text,
    -- 原发布绑定引用，用于精确 OPEN 坐标；取值：不透明字符串，可空，PUBLICATION_ADMISSION 必填。
    binding_ref text,
    -- 原待提交操作引用，用于精确 OPEN 坐标；取值：不透明字符串，可空，PUBLICATION_ADMISSION 必填。
    operation_ref text,
    -- 确切可发布版本或调试版本标识；取值：uuid，可空，受理类门禁必填，不回退到最新版本。
    version_id uuid,
    -- 锁定的定义摘要；取值：sha256: 加 64 位小写十六进制，共 71 字符，可空，PUBLICATION_ADMISSION 必填。
    definition_digest varchar(71),
    -- 锁定的清单摘要；取值：sha256: 加 64 位小写十六进制，共 71 字符，可空，PUBLICATION_ADMISSION 必填。
    manifest_digest varchar(71),
    -- 调试受理的原员工稳定主体；取值：不透明字符串，最多 160 字符，可空，DEBUG_ADMISSION 必填，不保存员工令牌。
    origin_employee_ref varchar(160),
    -- 调试受理的规范化范围（整图或单节点，含 trigger_node_id）；取值：jsonb 对象，可空，DEBUG_ADMISSION 必填，由调试投影契约校验。
    debug_scope jsonb,
    -- OPEN 阶段独立稳定幂等键；取值：不透明字符串，最多 256 字符，可空，受理类门禁必填，同阶段重试沿用原键。
    open_key varchar(256),
    -- CLOSED 阶段独立稳定幂等键；取值：不透明字符串，最多 256 字符，可空，CLOSED 必填，不与 OPEN 共用。
    closed_key varchar(256),
    -- 同原意图的权威提交或永久拒绝证据引用；取值：不透明字符串，可空，CLOSED 必填，仅查无记录或 404 不构成关闭证据。
    evidence_ref text,
    -- 生命周期操作执行纪元，恢复与接管排除旧执行者；取值：正整数，默认 1，必填，提交时事务内再次确认未过期。
    execution_epoch bigint DEFAULT 1 NOT NULL,
    -- 门禁持有的草稿强 ETag 事实；取值：带双引号的 3–160 字符强标签，可空，生命周期门禁必填，提交时复核未变。
    etag_tag varchar(160),
    -- 门禁登记时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填。
    created_at timestamptz DEFAULT now() NOT NULL,
    -- 门禁有效变更更新时点；取值：timestamptz，默认当前时点，必填，由写入方随有效变更更新。
    updated_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_workflow_lifecycle_gates PRIMARY KEY (environment_ref, tenant_id, gate_kind, gate_ref),
    CONSTRAINT ck_workflow_lifecycle_gates_kind CHECK (gate_kind IN ('LIFECYCLE', 'DEBUG_ADMISSION', 'PUBLICATION_ADMISSION')),
    CONSTRAINT ck_workflow_lifecycle_gates_state CHECK (state IN ('BLOCKING', 'OPEN', 'CLOSED')),
    CONSTRAINT ck_workflow_lifecycle_gates_ref CHECK (length(gate_ref) > 0),
    CONSTRAINT ck_workflow_lifecycle_gates_action CHECK (action IS NULL OR action IN ('ACTIVATE', 'ROLLBACK')),
    CONSTRAINT ck_workflow_lifecycle_gates_epoch CHECK (execution_epoch >= 1),
    CONSTRAINT ck_workflow_lifecycle_gates_etag CHECK (etag_tag IS NULL OR char_length(etag_tag) BETWEEN 3 AND 160),
    CONSTRAINT ck_workflow_lifecycle_gates_definition_digest CHECK (definition_digest IS NULL OR definition_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_lifecycle_gates_manifest_digest CHECK (manifest_digest IS NULL OR manifest_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_workflow_lifecycle_gates_debug_scope CHECK (debug_scope IS NULL OR jsonb_typeof(debug_scope) = 'object'),
    CONSTRAINT ck_workflow_lifecycle_gates_publication_coordinates CHECK (
        gate_kind <> 'PUBLICATION_ADMISSION' OR (
            action IS NOT NULL AND binding_ref IS NOT NULL AND operation_ref IS NOT NULL
            AND version_id IS NOT NULL AND definition_digest IS NOT NULL AND manifest_digest IS NOT NULL
        )
    ),
    CONSTRAINT ck_workflow_lifecycle_gates_debug_coordinates CHECK (
        gate_kind <> 'DEBUG_ADMISSION' OR (
            origin_employee_ref IS NOT NULL AND version_id IS NOT NULL AND debug_scope IS NOT NULL
        )
    ),
    CONSTRAINT ck_workflow_lifecycle_gates_open_key CHECK (gate_kind = 'LIFECYCLE' OR open_key IS NOT NULL),
    CONSTRAINT ck_workflow_lifecycle_gates_closed CHECK (
        (state = 'CLOSED' AND evidence_ref IS NOT NULL AND closed_key IS NOT NULL)
        OR state <> 'CLOSED'
    ),
    CONSTRAINT uk_workflow_lifecycle_gates_ref UNIQUE (environment_ref, tenant_id, gate_ref),
    CONSTRAINT fk_workflow_lifecycle_gates_definition FOREIGN KEY (environment_ref, tenant_id, workflow_id)
        REFERENCES workflow_definition.workflow_definitions (environment_ref, tenant_id, workflow_id),
    CONSTRAINT fk_workflow_lifecycle_gates_space FOREIGN KEY (environment_ref, tenant_id, space_id)
        REFERENCES workflow_definition.workflow_spaces (environment_ref, tenant_id, space_id)
);

COMMENT ON TABLE workflow_definition.workflow_lifecycle_gates IS '定义库拥有的统一生命周期串行门禁；先持久阻断再核对权威事实，OPEN/CLOSED 各用独立稳定键，成功、已确认拒绝、未知三分支分别结算';

CREATE INDEX idx_workflow_lifecycle_gates_by_workflow
    ON workflow_definition.workflow_lifecycle_gates (environment_ref, tenant_id, workflow_id, state, execution_epoch);
