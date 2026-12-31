# 六类冲突登记（dashu-workflow-definition-dev）

> 依据 [design.md](../../openspec/changes/dashu-workflow-definition-dev/design.md) D12 与 [WDHA-07](../../openspec/changes/dashu-workflow-definition-dev/specs/workflow-definition-host-assembly/spec.md)。
> 本台账只登记差异、默认阻断、责任域与所需证据，不改写正式文档正文、不代责任域下结论、不解除门禁。
> 证据等级：① 模拟／② 真实组件集成／③ 隔离端到端／④ 正式验收；本台账条目当前均为 `C-0x` 编号的开发线静态登记（① 模拟），不构成联签或放行证据。
> 阻塞原因：责任域取值未签认、目标联调「待验收」、真实组件夹具与 `go 1.24.0` 同条件复测缺项，见 [fixture-blockers.md](fixture-blockers.md)。
> 复核入口：`python3 scripts/check_static.py`、`python3 scripts/check_architecture.py`、`python3 scripts/check_sql_layout.py`、`python3 scripts/integration_entry.py`。

## C-01 归属冲突

| 项 | 内容 |
|---|---|
| 登记内容 | Definition 只管组件目录、设计态空间与成员、唯一草稿、不可变版本、依赖清单、操作回执与生命周期门禁；运行与处理器能力归 Engine、任务终态与派发归任务中心、对象判权归统一权限、资源版本与权限归资源、批准决定归审批域、生效切换归发布域；BFF 只作协议转换、零业务表 |
| 默认阻断 | 依赖未接线或权威不可用返回 `503002/503003` 正式依赖错误并失败关闭，不代判权、不发推理凭据、不兜底假数据 |
| 责任域 | 统一权限、资源、Engine、任务中心、发布、审批 |
| 所需证据 | 各域联签、在线验权回执、目标宿主联调与生产放行证据；当前 `GATE_PENDING` |
| 关联规格 | `WDSG-07`、`WDVS-06`、`WDPH-07` |

## C-02 方案命名与目录冲突

| 项 | 内容 |
|---|---|
| 登记内容 | `go.mod` 原 `module dashu-workflow-definition` 与目录 `dashu-workflow-definition`／12 部署单元口径不一致；迁移前 `kaiwu-workflow-definition` 的 `migrations/` 旧路径；[02 §1](../../dashu-document/02-约束规范/02%20-%20数据库设计规范%20V1.1（评审稿）.md) 的 `<库名>.sql` 统一入口表述及 `dashu-ai-services/...` 迁移前拓扑引用 |
| 默认阻断 | 只归位模块名与导入前缀；不改正式文档正文、不建 `<库名>.sql` 别名、不切换仓储、不代台账下结论 |
| 责任域 | 文档维护方、数据库与规格责任人 |
| 所需证据 | 状态清单「统一 SQL 入口四层分工」用户裁决、knowledge `C-04` 同类裁决、静态目录盘点与评审结论；文档差异保持登记 |
| 关联规格 | `WDHA-02`、`WDHA-03`、`WDHA-07` |

### C-02 迁移前遗留单列

| 编号 | 遗留项 | 处理口径 |
|---|---|---|
| `C-02-L1` | `Initial import of kaiwu-workflow-definition` 的模块名与导入前缀 | 本变更统一为 `dashu-workflow-definition`，不作事实来源 |
| `C-02-L2` | `migrations/` 旧路径与「工作流定义服务实现与数据库迁移目录收口」提交 | 现行唯一入口为 `database/<库名>/schema.sql`，旧路径只登记、不恢复、不建别名 |
| `C-02-L3` | 旧 DSL 结构、五类 `workflow-local-v1` 与 1.1 目标线规并存 | 1.0 历史读回保持原形、不补锁不重算；1.1 封存按现行契约，差异登记不改写方案正文 |
| `C-02-L4` | `dashu-ai-services/...` 迁移前拓扑路径引用 | 按状态清单四层分工裁决与 knowledge `C-04` 同类裁决登记，文档正文不改 |

## C-03 协议冲突

| 项 | 内容 |
|---|---|
| 登记内容 | API 分册「接口级审核状态」与状态清单「接口状态唯一权威」口径；W1 基线 11 项与目标增量 21 项送审状态差；`openapi.workflow-definition.target.v1.yaml` 的 `x-workflow-first-phase-enabled: false` 与后续在线下架契约；[D1–D6 待决契约](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md)；1.0 旧图与 1.1 目标线规并存；公开 §42A 11 项仅三项受管适配 |
| 默认阻断 | 目标入口不宽松解码、不补造字段、不保留别名或双轨；候选默认关闭、不注册路由、不生成生产客户端；两份 OpenAPI 只读不改 |
| 责任域 | 契约联签方（Identity、BFF、Definition、统一权限、资源、任务中心、发布、审批、Engine） |
| 所需证据 | `BG-J*`／D1–D6 逐项签认、目标联调逐行「通过」记录、冻结清单；当前 `GATE_PENDING` |
| 关联规格 | `WDCA-01`、`WDCA-02`、`WDCA-08` |

## C-04 门禁冲突

| 项 | 内容 |
|---|---|
| 登记内容 | D1–D6、`WDDB-G1/G2`、A10／A11／A12 待登记项、设计态在线判权／W1 执行读权及对账治理／异步发布委托恢复／迁入依赖判权、静态多库组合兼容性证据缺项、`DEF-TEST-01` 生产参数未签认、§0 全部目标联调「待验收」 |
| 默认阻断 | 全部 `GATE_PENDING`、候选默认关闭；不自行编号、不推定冻结值、不提级证据、不宣称已验或已放行 |
| 责任域 | 联合评审方与各权威责任域 |
| 所需证据 | 责任域签认、真实组件夹具、隔离端到端与正式验收证据、同条件复测 |
| 关联规格 | `WDHA-06`、`WDVS-06`、`WDVS-07` |

## C-05 历史证据冲突

| 项 | 内容 |
|---|---|
| 登记内容 | 归档 `workflow-definition-api` 主规格未并入本变更 6 个增量规格；两份 `schema.sql` 为评审稿且 `WDDB-G1/G2` 未冻结；`schema/`／候选夹具缺项；`x-workflow-first-phase-enabled: false` 与后续下架目标契约并存；本机 `go1.27.5` 与冻结 `go 1.24.0` 基线不同 |
| 默认阻断 | 归档 delta 只作对齐依赖、需求编号另起；迁移前实现只作对照不作事实来源；缺 DSN／二进制与 arm64 同条件复测精确登记阻塞，不以 `t.Skip` 当作通过 |
| 责任域 | 规格责任人、数据责任人、发布责任域 |
| 所需证据 | `go 1.24.0` 同条件复测、真实组件夹具、冻结清单与评审结论 |
| 关联规格 | `WDHA-08` |

## C-06 版本状态冲突

| 项 | 内容 |
|---|---|
| 登记内容 | 技术方案「设计定稿／正式版 V1.0」vs「目标 API 未联签、目标联调待验收、代码未接线」；W1 基线／目标增量／首期禁用三种状态并存；定稿与启用分离、移交 ≠ 解除 ≠ 启用 |
| 默认阻断 | 制品统一写「目标档／内部设计基线定稿／候选默认关闭」，不把定版写成已启用、已部署或生产放行 |
| 责任域 | 发布责任域 |
| 所需证据 | 冻结清单、同条件复测、正式验收与生产放行回执 |
| 关联规格 | `WDHA-06`、`WDHA-08` |

## 阶段边界

本台账随开发线交付，不勾选销项；静态校验、隔离测试与 `openspec validate --strict` 只证明材料满足工具校验。归档不解除 `GATE_PENDING`，6 个增量规格不并入 `openspec/specs/`，不宣称联签、真实联验或生产放行。
