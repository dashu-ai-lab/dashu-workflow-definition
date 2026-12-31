# 32 项内部契约设计侧判据核对

> 依据 [API 分册 §0](../../dashu-document/03-接口协议/02-服务%20API%20分册/大树%20Workflow%20Definition%20API%20接口详细设计-正式版-V1.0.md)、[接口评审状态清单](../../dashu-document/03-接口协议/04-索引与台账/接口评审状态清单.md) 与 [D1–D6 签认单](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md)。
> 生成方式：`python3 scripts/check_contract_review.py --generate`（只读解析分册 §0）。
> 本页只作设计侧判据核对，证据等级为 ① 模拟／静态，不是责任域联签、目标联调「通过」、真实联验或生产放行证据；`GATE_PENDING` 不提级。

| # | 接口 | 方法与相对路径 | operationId | 设计评审 | 目标联调 | 差异 | 责任域 | 状态 |
|---|---|---|---|---|---|---|---|---|
| 1 | §2.1 新建定义 | `POST /workflow-definitions` | `createWorkflowDefinition` | 通过 | 待验收 | 设计态在线判权待联签（D1） | Identity、BFF、Definition、统一权限 | `GATE_PENDING` |
| 2 | §2.2 列出定义 | `GET /workflow-definitions` | `listWorkflowDefinitions` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 3 | §2.3 读取定义元数据 | `GET /workflow-definitions/{workflow_id}` | `getWorkflowDefinition` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 4 | §2.4 读取草稿 | `GET /workflow-definitions/{workflow_id}/draft` | `getWorkflowDraft` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 5 | §2.5 保存草稿 | `PUT /workflow-definitions/{workflow_id}/draft` | `replaceWorkflowDraft` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 6 | §2.6 校验草稿 | `POST /workflow-definitions/{workflow_id}/validations` | `validateWorkflowDraft` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 7 | §2.7 封存版本 | `POST /workflow-definitions/{workflow_id}/versions` | `createWorkflowVersion` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 8 | §2.8 列出版本 | `GET /workflow-definitions/{workflow_id}/versions` | `listWorkflowVersions` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 9 | §2.9 读取确切版本 | `GET /workflow-definitions/{workflow_id}/versions/{version_id}` | `getWorkflowVersion` | 通过 | 待验收 | W1 执行读权及对账治理证据截止待联签（D2） | 任务中心、Engine、Identity、Definition | `GATE_PENDING` |
| 10 | §2.10 提交发布 | `POST /workflow-definitions/{workflow_id}/versions/{version_id}/publications` | `submitWorkflowPublication` | 通过 | 待验收 | 异步发布委托恢复未联签（D3） | Identity、Definition、发布、审批 | `GATE_PENDING` |
| 11 | §2.11 查询操作 | `GET /workflow-definition-operations/{operation_id}` | `getWorkflowDefinitionOperation` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 12 | §2B.1 列出组件 | `GET /workflow-components` | `listWorkflowComponents` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 13 | §2B.1 读取组件版本 | `GET /workflow-components/{type}/versions/{node_version}` | `getWorkflowComponentVersion` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 14 | §2B.1 登记组件版本 | `PUT /workflow-components/{type}/versions/{node_version}` | `registerWorkflowComponentVersion` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 15 | §2B.1 检查组件可用性 | `GET /workflow-components/{type}/versions/{node_version}/availability` | `getWorkflowComponentAvailability` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 16 | §2B.1 弃用组件版本 | `POST /workflow-components/{type}/versions/{node_version}/deprecations` | `deprecateWorkflowComponentVersion` | 通过（后续目标契约） | 首期不适用，后续开放另验；首期仅核验不注册、不授权、旧入口不可绕过 | 首期禁用，仅核验不注册/不授权/无旧入口旁路 | 契约联签方、Definition、发布责任域 | `GATE_PENDING`（首期不适用） |
| 17 | §2B.2 初始化个人空间 | `PUT /workflow-spaces/personal` | `ensurePersonalWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 18 | §2B.2 列出空间 | `GET /workflow-spaces` | `listWorkflowSpaces` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 19 | §2B.2 创建共享空间 | `POST /workflow-spaces` | `createWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 20 | §2B.2 读取空间 | `GET /workflow-spaces/{space_id}` | `getWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 21 | §2B.2 更新空间 | `PATCH /workflow-spaces/{space_id}` | `updateWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 22 | §2B.2 归档空间 | `POST /workflow-spaces/{space_id}/archives` | `archiveWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 23 | §2B.2 列出成员 | `GET /workflow-spaces/{space_id}/members` | `listWorkflowSpaceMembers` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 24 | §2B.2 添加成员 | `POST /workflow-spaces/{space_id}/members` | `addWorkflowSpaceMember` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 25 | §2B.2 更新成员角色 | `PATCH /workflow-spaces/{space_id}/members/{member_ref}` | `updateWorkflowSpaceMemberRole` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 26 | §2B.2 移除成员 | `DELETE /workflow-spaces/{space_id}/members/{member_ref}` | `removeWorkflowSpaceMember` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 27 | §2B.2 退出空间 | `POST /workflow-spaces/{space_id}/departures` | `leaveWorkflowSpace` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 28 | §2B.2 迁入共享空间 | `POST /workflow-definitions/{workflow_id}/space-transfers` | `transferWorkflowToSharedSpace` | 通过 | 待验收 | 迁入依赖判权／调试专用受众待联签 | 统一权限、资源、任务中心、Definition | `GATE_PENDING` |
| 29 | §2B.2 归档工作流 | `POST /workflow-definitions/{workflow_id}/archives` | `archiveWorkflowDefinition` | 通过 | 待验收 | 目标宿主接线与目标联调证据缺项 | 契约联签方、各调用方与部署方 | `GATE_PENDING` |
| 30 | §2B.3 读取调试投影 | `POST /workflow-definitions/{workflow_id}/versions/{version_id}/debug-projections` | `projectWorkflowDebugScope` | 通过 | 待验收 | 迁入依赖判权／调试专用受众待联签 | 统一权限、资源、任务中心、Definition | `GATE_PENDING` |
| 31 | §2B.3 调试受理门禁 | `PUT /workflow-definitions/{workflow_id}/debug-admissions/{admission_id}` | `updateWorkflowDebugAdmission` | 通过 | 待验收 | 门禁坐标与在途事实待联合验收 | 任务中心、发布、Definition | `GATE_PENDING` |
| 32 | §2B.4 发布受理门禁 | `PUT /workflow-definitions/{workflow_id}/publication-admissions/{admission_id}` | `updateWorkflowPublicationAdmission` | 通过 | 待验收 | 门禁坐标与在途事实待联合验收 | 任务中心、发布、Definition | `GATE_PENDING` |

## 结论

- 32 项均为「设计评审通过」，目标联调状态按分册 §0 原样保留；W1 基线 11 项与目标增量 21 项的送审状态差不由本页改写。
- [状态清单](../../dashu-document/03-接口协议/04-索引与台账/接口评审状态清单.md)、[D1–D6 签认单](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md) 与本页差异均保持 `GATE_PENDING`；无条目提级或勾选。
- 静态核对不构成联签、真实联验或生产放行；归档不解除门禁。
