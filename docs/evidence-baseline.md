# 开发线证据基线

> 依据 [WDHA-08](../../openspec/changes/dashu-workflow-definition-dev/specs/workflow-definition-host-assembly/spec.md) 与 [design.md](../../openspec/changes/dashu-workflow-definition-dev/design.md) D14。
> 证据等级：① 模拟 ② 真实组件集成 ③ 隔离端到端 ④ 正式验收。本页所有条目均为 ① 模拟／开发线静态证据，不作联签、真实联验或生产放行证据。
> 复核入口（在 `dashu-workflow-definition/` 下执行，OpenSpec 命令在仓库根执行）：

```bash
go version
gofmt -l .
go test ./... -count=1
go vet ./...
go test -race ./...
python3 scripts/check_static.py
python3 scripts/check_static.py --selftest
openspec validate dashu-workflow-definition-dev --strict
```

## 基线记录（2026-12-31）

| 编号 | 命令 | 结果 | 证据等级 | 备注 |
|---|---|---|---|---|
| `WD-E01` | `go version` | `go version go1.27.5 darwin/arm64` | ① | 与冻结基线 `go 1.24.0` 不同，同条件复测单列为 `WG-G11` 阻塞 |
| `WD-E02` | `go test ./... -count=1` | 通过：9 个包 `ok`（在原 6 包之外新增 `internal/designstate`、`internal/handoff`、`internal/spaces`） | ① | 全部为仓内可复验表驱动单元测试，无外部 DSN／二进制依赖计入 |
| `WD-E03` | `go vet ./...` | 通过（无输出） | ① | 静态检查 |
| `WD-E04` | `gofmt -l .` | 通过（无输出） | ① | 格式化检查 |
| `WD-E05` | `go test -race ./... -count=1` | 通过：9 个包均 `ok` | ① | 并发装配、恢复循环、封存与投影并发路径覆盖 |
| `WD-E06` | `python3 scripts/check_static.py` | 通过：改动手写 Go 文件 84 个；`gofmt`／结构红线／候选默认关闭／改动代码质量门禁 | ① | 含行宽、函数长度、注释比例、具名常量、带码错误与 import 分组（标准库／业务代码库／第三方库）红线 |
| `WD-E07` | `python3 scripts/check_static.py --selftest` | 通过 | ① | 六类质量反例、带码错误三类反例与 import 分组混排／逆序两类反例全部检出且合规样例不误报 |
| `WD-E08` | `openspec validate dashu-workflow-definition-dev --strict` | `Change 'dashu-workflow-definition-dev' is valid` | ① | 规格工具校验，非责任域联签 |
| `WD-E09` | `python3 scripts/check_architecture.py` | 通过 | ① | 领域与应用单向依赖、两库独立归属、无跨领域 SQL 与共享写角色 |
| `WD-E10` | `python3 scripts/check_architecture.py --selftest` | 通过 | ① | 反向依赖／连接池进领域／跨领域 SQL 与共享写角色三类反例检出 |
| `WD-E11` | `python3 scripts/check_sql_layout.py` | 通过：两库 8+2 张表、每库唯一 `schema.sql` | ① | 无跨库引用、无别名、候选不入基线 |
| `WD-E12` | `python3 scripts/check_contract_review.py` | 通过 | ① | 32 项状态／差异／责任域齐全，`GATE_PENDING` 未提级 |
| `WD-E13` | `python3 scripts/integration_entry.py` | 仓内命令 6/6 通过；真实夹具缺项 7 项 | ① | 报告见 [integration-report.md](integration-report.md)，真实联验仍阻塞 |

## 跳过用例与外部夹具

- 仓内集成型用例以注入式 Fake／Stub 复验，不使用 `t.Skip` 冒充通过；需外部 DSN、真实组件夹具或独立二进制的验证一律按 [fixture-blockers.md](fixture-blockers.md) 登记阻塞，共 `WD-B01`–`WD-B07` 七项。
- 本机架构 `darwin/arm64`、Go `go1.27.5`；冻结基线 `go 1.24.0` 的同条件复测缺失，按 `WG-G11` 保持 `GATE_PENDING`；缺 DSN／二进制与 arm64 同条件复测均登记为阻塞，不计作通过。

## 分组结论登记

> 每完成 `tasks.md` 一组，追加该组的测试命令、输出摘要、证据等级与阻塞项；不把静态结果写成真实联验或放行。

| 组 | 命令摘要 | 结果 | 证据等级 |
|---|---|---|---|
| 1 | `python3 scripts/check_static.py --selftest`、`openspec validate … --strict` | 见 `WD-E07`／`WD-E08` | ① |
| 2 | `go test ./... -count=1`、`go test -race ./... -count=1`、`check_architecture.py --selftest` | 模块名归位、`Load/Validate/assemble`、四模块窄端口、租约恢复与宿主分面测试通过 | ① |
| 3 | `go test ./internal/transport -count=1`、`check_contract_review.py` | 32 项目录与 33／12 处 `operationId`、首期禁用、三字段信封、公共头、幂等键域、强标签与 `DEF-TEST-01` 边界档表驱动断言通过 | ① |
| 4 | `go test ./internal/domain -count=1` | 声明登记事务、语法 V1、目录分页与四项可用性、code／工具／实例规则、能力批查与 1.1 图边界表驱动断言通过 | ① |
| 5 | `go test ./internal/designstate -count=1`、`go test -race ./internal/designstate -count=1` | 版本优先、强标签保存与丢回执恢复、只读诊断、封存双摘要与 100 项上限、静态多库组合资格门禁、DEBUG 投影／准入、对账与执行读权隔离表驱动断言通过；该包语句覆盖 78.3%，无零覆盖函数 | ① |
| 6 | `go test ./internal/spaces -count=1`、`go test -race ./internal/spaces -count=1` | 个人空间唯一初始化、角色模板与强 ETag、迁入边界、生命周期门禁持久阻断与归档前置表驱动断言通过；无零覆盖函数 | ① |
| 7 | `go test ./internal/handoff -count=1`、`go test -race ./internal/handoff -count=1` | 发布准备、提交边界、四态状态机、严格重交、准入 `OPEN/CLOSED` 与五类回执投影表驱动断言通过；无零覆盖函数 | ① |
| 8 | `check_sql_layout.py`、`check_architecture.py`、`check_static.py`、`check_contract_review.py` | 两库 8+2 表唯一 `schema.sql`；10 个具名哨兵与 14 个已登记码映射、层间带码裁决；32 项设计侧核对无提级；四本台账已给出可重复入口与四级标注 | ① |
| 9 | `integration_entry.py` | 仓内门禁与阻塞项写入 `docs/integration-report.md`，真实夹具缺项按 `WD-B01`–`WD-B07` 登记 | ① |

## 可重复执行入口

| 入口 | 作用 | 证据等级 |
|---|---|---|
| `python3 scripts/check_static.py` | 04 §5 门禁、带码错误、候选默认关闭、台账未提级 | ① |
| `python3 scripts/check_static.py --selftest` | 故意注入反例验证脚本非零退出 | ① |
| `python3 scripts/check_architecture.py` | 层间单向依赖与两库独立归属红线 | ① |
| `python3 scripts/check_architecture.py --selftest` | 反向依赖／连接池进领域／跨领域 SQL 三类反例 | ① |
| `go test ./... -count=1` | 9 个包表驱动用例（覆盖第 2–8 组） | ① |
| `go test -race ./... -count=1` | 并发装配、恢复循环、封存与准入结算路径 | ① |
| `python3 scripts/check_sql_layout.py` | 两库唯一 `schema.sql` 与单库归属 | ① |
| `python3 scripts/check_contract_review.py` | 32 项设计侧状态／差异／责任域核对 | ① |
| `python3 scripts/integration_entry.py` | 可重复隔离联调入口与四级证据报告 | ①（真实联验仍阻塞） |

## 未提级声明

以上全部为 ① 模拟／开发线静态证据；缺真实组件夹具、`go 1.24.0` 同条件复测、责任域联签与生产放行，一律保持 `GATE_PENDING`，详见 [fixture-blockers.md](fixture-blockers.md) 与 [gate-pending.md](gate-pending.md)。
