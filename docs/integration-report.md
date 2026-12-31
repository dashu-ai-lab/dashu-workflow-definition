# 隔离联调入口报告

> 由 `python3 scripts/integration_entry.py` 生成；只记录环境变量名与命令结果，不记录密钥、DSN、源码或敏感正文。
> 证据等级：① 模拟／② 真实组件集成／③ 隔离端到端／④ 正式验收。本页当前结论为 ① 模拟／阻塞，不构成真实联验或生产放行。

## 联调流程（入口固定，真实步骤待夹具齐备）

1. 自动隔离环境：独立作用域与租户、独立连接与最小角色，不复用生产配置。
2. 用正式管理接口登记并回读组件／草稿／版本，补齐前置流程等待真实回执。
3. 覆盖边界：正常／无权／撤权／过期／重复／依赖失败；无权与撤权断言拒绝后的状态与副作用。
4. 复测与收尾：原键恢复、租约回收、临时对象清理与证据归档。

## 仓内可复验命令（① 模拟）

| 命令 | 结果 | 证据等级 |
|---|---|---|
| `go test ./... -count=1` | 通过 | ① 模拟 |
| `go test -race ./... -count=1` | 通过 | ① 模拟 |
| `python3 scripts/check_static.py` | 通过 | ① 模拟 |
| `python3 scripts/check_architecture.py` | 通过 | ① 模拟 |
| `python3 scripts/check_sql_layout.py` | 通过 | ① 模拟 |
| `python3 scripts/check_contract_review.py` | 通过 | ① 模拟 |

## 真实组件夹具状态（阻塞项）

- 缺失：WORKFLOW_DEFINITION_TEST_DSN（WD-B02 两库空库基线与最小权限角色） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE（WD-B02 运行角色围栏） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_ENGINE_ENDPOINT（WD-B03 引擎能力批查真实组件） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_RESOURCE_ENDPOINT（WD-B03 资源权威） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_PERMISSION_ENDPOINT（WD-B03 统一权限在线判权） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_APPROVAL_ENDPOINT（WD-B05 审批／发布／任务中心私有线规） → `GATE_PENDING`，不提级证据、不勾选销项
- 缺失：WORKFLOW_DEFINITION_CODE_SANDBOX（WD-B04 双语言隔离沙箱） → `GATE_PENDING`，不提级证据、不勾选销项

## 结论

- 本入口可重复执行；静态与隔离测试只证明仓内可复验边界，不作责任域联签、真实联验或生产放行证据。
- 缺项见 [fixture-blockers.md](fixture-blockers.md) 与 [gate-pending.md](gate-pending.md)；归档不解除门禁。
