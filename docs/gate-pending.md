# GATE_PENDING 与候选开关清单

> 依据 [WDHA-06](../../openspec/changes/dashu-workflow-definition-dev/specs/workflow-definition-host-assembly/spec.md) 与 [design.md](../../openspec/changes/dashu-workflow-definition-dev/design.md) D4/D6/D7/D14/D15。
> 全部条目默认阻断、候选默认关闭；移交 ≠ 解除 ≠ 启用。静态校验、隔离测试与 `openspec validate --strict` 不构成销项证据。
> 复核命令：`python3 scripts/check_static.py`（含 `x-workflow-first-phase-enabled: false`、无禁用入口注册、无提级断言）。
> 证据等级：① 模拟／② 真实组件集成／③ 隔离端到端／④ 正式验收；`WG-*` 条目当前均为 ① 模拟／静态登记，不作放行结论。
> 阻塞原因：责任域未签认、目标联调「待验收」、真实组件夹具与 `go 1.24.0` 同条件复测缺项，见 [fixture-blockers.md](fixture-blockers.md)。

## 1. 候选开关（默认关闭，不注册、不授权、不生成生产客户端）

| 编号 | 候选 | 默认阻断 | 责任域 | 所需证据 |
|---|---|---|---|---|
| `WG-C01` | `deprecateWorkflowComponentVersion`（`x-workflow-first-phase-enabled: false`） | 不注册路由、不授权、旧路径/脚本/直写均不可绕过 | 契约联签方、Definition、发布责任域 | 首期禁用验收、后续开放的竞态/接管/迟到写入验证 |
| `WG-C02` | 异步发布委托恢复分支 | 未联签不启用；委托失效或续取失败不构成永久拒绝 | Identity、Definition、发布、审批 | 异步委托签认、原意图账本与恢复实测 |
| `WG-C03` | 1.1 目标增量路由与未接线窄端口 | 只在 32 项目录标注「待验收、未接线」，不注册可用路由 | 契约联签方、各权威责任域 | 逐项目标联调「通过」记录 |
| `WG-C04` | 企业上下文类别 / 静态多库组合封存 | 仅按显式配置，缺省不启用；缺知识域组合资格证据不放行 | 企业知识、资源、联合评审方 | 取证契约联签、目标环境能力与组合资格证据 |
| `WG-C05` | 组件在线下架阻断表 `component_seal_block` | 不进入两库空库基线，不产生目录写入口 | 数据责任人、发布责任域 | 后续开放门槛逐项验收 |
| `WG-C06` | W3 历史回执兼容 / 旧 `workflow-node-capabilities` 改形 | 只作迁移对照，不原地改形、不补造字段 | 控制面、任务中心、Definition | §42A 候选文字签认、Location 与错误映射联测 |

## 2. 待决契约与门禁（`GATE_PENDING`）

| 编号 | 门禁 | 状态 | 责任域 | 所需证据 |
|---|---|---|---|---|
| `WG-G01` | [D1–D6 待决契约及签认单](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md) | `GATE_PENDING` | Identity、BFF、Definition、统一权限、资源、任务中心、发布、审批、控制面 | 逐项联签与反例实测 |
| `WG-G02` | `WDDB-G1/G2`（两份 `schema.sql` 结构未冻结） | `GATE_PENDING` | 数据责任人、DBA | 冻结清单、空库基线复验 |
| `WG-G03` | A10 治理核验 / A11 门禁核对 / A12 调试输入 | `GATE_PENDING` | 任务中心、Engine、Definition | 契约登记与同条件联测 |
| `WG-G04` | 设计态在线判权、W1 执行读权及对账治理证据截止 | `GATE_PENDING` | 统一权限、Identity、任务中心、Engine | 生产凭据档枚举/受众/撤权与判定点签认 |
| `WG-G05` | 迁入依赖判权（目标空间可授权性） | `GATE_PENDING` | Definition、统一权限、资源 | 目标空间主体映射、证据读回与判定点 |
| `WG-G06` | W1 基线 11 项与目标增量 21 项送审状态差 | `GATE_PENDING` | 契约联签方 | 逐项送审结论与目标联调 |
| `WG-G07` | API §0 全部 32 项目标联调「待验收」、在线下架「首期不适用」 | `GATE_PENDING` | 各调用方与部署方 | 验收日期、环境、版本、用例或报告链接 |
| `WG-G08` | 静态多库组合兼容性证据缺项 | `GATE_PENDING` | 企业知识、资源 | 原资源版本、目标环境及组合资格证据 |
| `WG-G09` | `DEF-TEST-01` 生产参数（10,000 ms／65,536 字节／600 秒游标／7 天键保留） | `GATE_PENDING` | 控制面、Definition、上下游部署方 | 真实网关联测、最小有效上限与正式公布值 |
| `WG-G10` | 25 项权限动作联合登记、责任域联签与生产放行 | `GATE_PENDING` | 联合评审方、发布责任域 | 责任域签认、正式验收与放行回执 |
| `WG-G11` | `go 1.24.0` 冻结基线同条件复测（本机 `go1.27.5`） | `GATE_PENDING`（阻塞） | 发布责任域 | 冻结 Go 版本下的六项门禁输出 |

## 3. 默认关闭断言与复核入口

- `python3 scripts/check_static.py`：断言 `x-workflow-first-phase-enabled: false`、无 `true` 提级、无 `deprecations` 路由注册、import 依次按标准库／业务代码库／第三方库分组、本文件无 `- [x]` 提级条目。
- `python3 scripts/check_static.py --selftest`：注入行宽／函数长度／注释比例／具名常量／运行时打桩／`t.Run` 六类反例并确认脚本非零退出。
- `openspec validate dashu-workflow-definition-dev --strict`：仅证明规格满足工具校验，不改变本台账状态。

## 阶段边界

归档不解除门禁；候选仍默认关闭，6 个增量规格不并入 `openspec/specs/`，不宣称联签、真实联验或生产放行。责任域取值由签认方给出首份交付物，不代签、不自行编号、不推定冻结值。
