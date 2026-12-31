# 夹具缺项与阻塞登记

> 依据 [WDHA-08](../../openspec/changes/dashu-workflow-definition-dev/specs/workflow-definition-host-assembly/spec.md) 与 [design.md](../../openspec/changes/dashu-workflow-definition-dev/design.md) D14。
> 缺项一律单列为阻塞或 `GATE_PENDING`，不提级证据、不以 `t.Skip` 当作通过、不勾选销项。

| 编号 | 阻塞项 | 影响范围 | 证据等级 | 责任域 | 解除所需证据 |
|---|---|---|---|---|---|
| `WD-B01` | 冻结基线 `go 1.24.0` 与本机 `go1.27.5 darwin/arm64` 不同 | 六项开发线门禁的「同条件复测」 | ①（现状） | 发布责任域 | 冻结 Go 版本下重跑 `gofmt -l`、`go test ./... -count=1`、`go vet ./...`、`go test -race ./...`、`openspec validate … --strict` 与静态脚本 |
| `WD-B02` | 两库空库基线的真实 DSN、最小权限角色与 `grants/` 授权缺项 | 8+2 张表落库、`Transact`／`Replay` 真实提交与重放 | ①（现状） | DBA、数据责任人 | 隔离环境空库执行两份 `schema.sql` 并回读角色边界、事务与并发用例 |
| `WD-B03` | 真实组件夹具（Engine 能力批查、资源权威、知识域组合资格、Identity／统一权限在线判权） | 目标环境能力确认、静态多库组合证据门禁、可用性四项 `PASS/FAIL` | ①（现状） | 各权威责任域 | 真实组件集成与隔离端到端报告；取证契约联签 |
| `WD-B04` | `code` 节点 Python3／JavaScript 双语言沙箱及独立隔离验收 | 双语言准入、`DISABLED` 与 DEBUG 单试 | ①（现状） | 引擎、桌面沙箱责任域 | 双语言 `a=2,b=3 → total=5` 留证、超时／取消／沙箱未就绪反例 |
| `WD-B05` | 发布域／审批域／任务中心私有线规与真实回执 | 五类交接状态、准入 `OPEN`／`CLOSED`、原键对账 | ①（现状） | 发布、审批、任务中心 | 丢响应、撤权、已见 ID 后 `ABSENT`、迟到写与并发重交实测 |
| `WD-B06` | 目标联调 32 项逐行「通过」记录、责任域联签与生产放行 | 32 项目录 `目标联调` 状态、候选启用 | ①（现状） | 联合评审方、发布责任域 | 验收日期、环境、版本、用例或报告链接；冻结清单 |
| `WD-B07` | `migrations/` 迁移前路径与候选夹具缺项 | 迁移前实现的对照验证（`C-02-L2`／`C-02-L3`） | ①（现状） | 文档维护方、规格责任人 | 迁移接管门禁与旧图兼容复测，不恢复旧路径 |

## 复核入口

```bash
python3 scripts/check_static.py
python3 scripts/check_static.py --selftest
go test ./... -count=1
go test -race ./...
```

以上命令只产生 ① 模拟／开发线静态证据；解除任一阻塞须由责任域给出更高等级证据并另案签认，本文件不自行勾销。
