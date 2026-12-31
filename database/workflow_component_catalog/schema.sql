-- 大树工作流组件目录库统一空库基线 SQL：逻辑库 workflow-component-catalog / 库名与 Schema workflow_component_catalog。
-- 文件名统一为 schema.sql；代码目录按库名 workflow_component_catalog/ 隔离；按最终裁决 ./database/{库名}/schema.sql 为唯一现行口径。<库名>.sql 正式入口、13 份基线名与 check_layout.py 登记／跨仓改造清单一并废弃；依据 openspec/changes/archive/2026-12-29-dashu-metering-db/prompt.md。
-- 依据：大树总体技术方案 V3.5 §11、大树工作流定义服务技术方案 V1.0 §2A/§2B.1/§3/§5、大树 Workflow Definition API 接口详细设计-正式版 V1.0 §2B.1、数据库设计规范 V1.1，以及 openspec/changes/archive/2026-12-29-dashu-workflow-definition-db/design.md 的 5 组 11 张目标表裁决。
-- 所有环境（开发／测试／生产）统一使用本文件建空库，不按环境复制、派生或改写 DDL，不设 candidate/、_review/、评审索引或第二份基线 SQL；环境差异只在连接、账号、凭据与 grants/ 授权配置。
-- 库归属为送审口径：13 库归属映射未登记本库，本文件不构成建库、SERVICES 登记或责任域签认。
-- 由 DBA 用 psql -X --single-transaction -v ON_ERROR_STOP=1 -f 在目标空库单事务执行；结构未冻结（WDDB-G1/WDDB-G2 仍为 GATE_PENDING），但不代表另有一套正式 SQL。
-- 本文件只含首版目录库 2 张表；候选 component_seal_block 属定义库且默认关闭，不进入任何空库基线。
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

CREATE SCHEMA workflow_component_catalog;

SET default_tablespace = '';
SET default_table_access_method = heap;

-- A · 组件目录 -------------------------------------------------------------

CREATE TABLE workflow_component_catalog.component_definition (
    -- 可信部署环境引用，用于环境隔离与作用域组合键；取值：最多 256 字符，必填，由受信服务上下文给出，不接受客户端自报。
    environment_ref varchar(256) NOT NULL,
    -- 组件类型，与版本共同构成组件主键；取值：不透明字符串，最多 160 字符，必填，由组件目录登记契约校验。
    type varchar(160) NOT NULL,
    -- 组件版本，与类型共同构成组件主键；取值：不透明字符串，最多 120 字符，必填，历史版本按权限精确读取。
    node_version varchar(120) NOT NULL,
    -- 组件展示名称，用于目录列举与创作台选择；取值：最多 200 字符，必填，不计入执行摘要。
    title varchar(200) NOT NULL,
    -- 组件分类，用于目录筛选；取值：不透明字符串，可空，由组件目录登记契约校验。
    category text,
    -- 组件用途说明，独立列保存且不在 jsonb 重复；取值：去首尾空白后 1–500 字符，必填，不计入执行摘要，由登记契约校验。
    description varchar(500) NOT NULL,
    -- 执行契约结构化声明（executor／effect／failure）；取值：jsonb 对象，带声明版本与大小边界，必填，由组件声明契约校验。
    behavior jsonb NOT NULL,
    -- 组件配置 JSON Schema 2020-12 声明；取值：jsonb 对象，只允许本地引用，必填，默认值由服务端按声明验证和应用。
    config_schema jsonb NOT NULL,
    -- 组件输入 JSON Schema 2020-12 声明；取值：jsonb 对象，必填，由组件声明契约校验。
    input_schema jsonb NOT NULL,
    -- 组件输出 JSON Schema 2020-12 声明；取值：jsonb 对象，必填，由组件声明契约校验。
    output_schema jsonb NOT NULL,
    -- 控制端口声明，用于连线端口校验；取值：jsonb 对象，必填，由组件声明契约校验。
    ports jsonb NOT NULL,
    -- 值绑定与表单联动声明；取值：jsonb 对象，必填，UI 提示不能充当服务端校验，由组件声明契约校验。
    bindings jsonb NOT NULL,
    -- 表单控件及联动声明，仅用于创作台展示；取值：jsonb 对象，必填，不计入执行摘要。
    ui jsonb NOT NULL,
    -- 依赖声明、执行约束与契约摘要；取值：jsonb 对象，必填，由组件声明契约校验，不缓存授权或可用结论。
    rules jsonb NOT NULL,
    -- 组件适用模式集合；取值：jsonb 数组，必填，枚举由组件声明契约校验，不写成数据库枚举。
    applicable_modes jsonb NOT NULL,
    -- 对同一版本不可变声明计算的组件执行摘要；取值：sha256: 加 64 位小写十六进制，共 71 字符，必填，不含目录修订、当前指针或环境结果。
    contract_digest varchar(71) NOT NULL,
    -- 目录可见状态，不可用但可发现的组件仍显示；取值：true 或 false，默认 true，必填，不得据此标为可运行。
    visible boolean DEFAULT true NOT NULL,
    -- 下架后禁止新选用与新封存的目录状态；取值：true 或 false，默认 false，必填，首期不开放写入该状态，历史精确读取保留。
    deprecated boolean DEFAULT false NOT NULL,
    -- 凭证据登记的证据引用，用于登记与修订回溯；取值：不透明字符串，可空，由组件登记契约校验。
    registration_evidence_ref text,
    -- 组件版本登记时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填，已发布执行契约不可更新或物理删除。
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_component_definition PRIMARY KEY (environment_ref, type, node_version),
    CONSTRAINT ck_component_definition_type CHECK (length(type) > 0),
    CONSTRAINT ck_component_definition_node_version CHECK (length(node_version) > 0),
    CONSTRAINT ck_component_definition_title CHECK (length(title) > 0),
    CONSTRAINT ck_component_definition_description CHECK (char_length(btrim(description)) BETWEEN 1 AND 500),
    CONSTRAINT ck_component_definition_contract_digest CHECK (contract_digest ~ '^sha256:[0-9a-f]{64}$'),
    CONSTRAINT ck_component_definition_behavior CHECK (jsonb_typeof(behavior) = 'object'),
    CONSTRAINT ck_component_definition_config_schema CHECK (jsonb_typeof(config_schema) = 'object'),
    CONSTRAINT ck_component_definition_input_schema CHECK (jsonb_typeof(input_schema) = 'object'),
    CONSTRAINT ck_component_definition_output_schema CHECK (jsonb_typeof(output_schema) = 'object'),
    CONSTRAINT ck_component_definition_ports CHECK (jsonb_typeof(ports) = 'object'),
    CONSTRAINT ck_component_definition_bindings CHECK (jsonb_typeof(bindings) = 'object'),
    CONSTRAINT ck_component_definition_ui CHECK (jsonb_typeof(ui) = 'object'),
    CONSTRAINT ck_component_definition_rules CHECK (jsonb_typeof(rules) = 'object'),
    CONSTRAINT ck_component_definition_applicable_modes CHECK (jsonb_typeof(applicable_modes) = 'array')
);

COMMENT ON TABLE workflow_component_catalog.component_definition IS '组件目录库拥有的一行一组件版本不可变声明；已发布执行契约不可更新或物理删除，下架只禁新选用与新封存，可用性由引擎与目标环境实时判定';

-- 目录列举按类型与版本稳定排序；历史版本与当前可发现版本不混为唯一键。
CREATE INDEX idx_component_definition_by_type
    ON workflow_component_catalog.component_definition (environment_ref, type, node_version);

CREATE TABLE workflow_component_catalog.component_registry_revision (
    -- 可信部署环境引用，与目录修订共同构成作用域；取值：最多 256 字符，必填，由受信服务上下文给出。
    environment_ref varchar(256) NOT NULL,
    -- 目录单调修订，登记事务比较 expected_registry_revision 并推进；取值：正整数，必填，当前修订取本环境最大值。
    registry_revision bigint NOT NULL,
    -- 目录变更类别；取值：REGISTER（登记即发布）或 POINTER_SWITCH（切换当前指针），必填，在线下架类别属候选不进首版。
    change_kind text NOT NULL,
    -- 变更涉及的组件类型，与当前指针共同定位；取值：最多 160 字符，可空，当前指针行必填，由组件目录登记契约校验。
    component_type varchar(160),
    -- 当前可发现版本指针；取值：不透明字符串，最多 120 字符，可空，当前指针行必填，不回退旧版。
    current_node_version varchar(120),
    -- 是否本环境该类型的当前已发布指针；取值：true 或 false，默认 false，必填，由同一目录事务与登记一并提交。
    is_current boolean DEFAULT false NOT NULL,
    -- 目录维护身份引用，用于登记留痕；取值：不透明字符串，必填，只接受专用平台维护身份，不取得员工可用性权限。
    actor_ref text NOT NULL,
    -- 登记或指针切换原因；取值：文本，可空，由组件目录登记契约校验。
    reason text,
    -- 目录变更证据引用，用于修订回溯；取值：不透明字符串，可空，由组件目录登记契约校验。
    evidence_ref text,
    -- 目录修订登记时点，接口统一 UTC；取值：timestamptz，默认当前时点，必填，目录修订不进入组件摘要。
    created_at timestamptz DEFAULT now() NOT NULL,
    CONSTRAINT pk_component_registry_revision PRIMARY KEY (environment_ref, registry_revision),
    CONSTRAINT ck_component_registry_revision CHECK (registry_revision >= 1),
    CONSTRAINT ck_component_registry_change_kind CHECK (change_kind IN ('REGISTER', 'POINTER_SWITCH')),
    CONSTRAINT ck_component_registry_actor_ref CHECK (length(actor_ref) > 0),
    CONSTRAINT ck_component_registry_current CHECK (
        (is_current AND component_type IS NOT NULL AND current_node_version IS NOT NULL)
        OR (NOT is_current)
    ),
    CONSTRAINT fk_component_registry_current FOREIGN KEY (environment_ref, component_type, current_node_version)
        REFERENCES workflow_component_catalog.component_definition (environment_ref, type, node_version)
);

COMMENT ON TABLE workflow_component_catalog.component_registry_revision IS '组件目录库拥有的目录修订与当前发现指针；目录记录变更与目录修订在本库事务内一并提交，修订冲突不插半成功条目，每类型至多一个当前指针';

-- 每类型至多一个当前已发布指针，由登记事务在同一事务内翻转旧指针。
CREATE UNIQUE INDEX uk_component_registry_current
    ON workflow_component_catalog.component_registry_revision (environment_ref, component_type)
    WHERE is_current;

CREATE INDEX idx_component_registry_by_kind
    ON workflow_component_catalog.component_registry_revision (environment_ref, change_kind, registry_revision);
