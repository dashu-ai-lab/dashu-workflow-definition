#!/usr/bin/env python3
"""只读核对 docs/contract-review.md 与 API 分册 §0 的 32 项逐操作状态。

用法：
  python3 scripts/check_contract_review.py              核对行数、operationId 与状态
  python3 scripts/check_contract_review.py --generate  由分册重新生成设计侧核对页

分册状态是唯一权威；本脚本不改写分册、状态清单或 OpenSpec 制品。
"""

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
API = ROOT.parent / 'dashu-document/03-接口协议/02-服务 API 分册' / \
    '大树 Workflow Definition API 接口详细设计-正式版-V1.0.md'
DOC = ROOT / 'docs/contract-review.md'
OWNERS = {
    'deprecateWorkflowComponentVersion': ('首期禁用，仅核验不注册/不授权/无旧入口旁路',
                                          '契约联签方、Definition、发布责任域'),
    'updateWorkflowDebugAdmission': ('门禁坐标与在途事实待联合验收', '任务中心、发布、Definition'),
    'updateWorkflowPublicationAdmission': ('门禁坐标与在途事实待联合验收', '任务中心、发布、Definition'),
    'transferWorkflowToSharedSpace': ('迁入依赖判权／调试专用受众待联签',
                                      '统一权限、资源、任务中心、Definition'),
    'projectWorkflowDebugScope': ('迁入依赖判权／调试专用受众待联签',
                                  '统一权限、资源、任务中心、Definition'),
    'getWorkflowVersion': ('W1 执行读权及对账治理证据截止待联签（D2）',
                           '任务中心、Engine、Identity、Definition'),
    'submitWorkflowPublication': ('异步发布委托恢复未联签（D3）', 'Identity、Definition、发布、审批'),
    'createWorkflowDefinition': ('设计态在线判权待联签（D1）', 'Identity、BFF、Definition、统一权限'),
}
DEFAULT_DIFF = ('目标宿主接线与目标联调证据缺项', '契约联签方、各调用方与部署方')


def api_rows():
    rows = []
    for line in API.read_text(encoding='utf-8').splitlines()[20:55]:
        match = re.match(r'\| (§[^|]+) \| `([^`]+)` \| `([^`]+)` \| ([^|]+) \| ([^|]+) \|$',
                         line.strip())
        if match:
            rows.append([x.strip() for x in match.groups()])
    return rows


def render(rows):
    out = ['# 32 项内部契约设计侧判据核对', '',
           '> 依据 [API 分册 §0](../../dashu-document/03-接口协议/02-服务%20API%20分册/'
           '大树%20Workflow%20Definition%20API%20接口详细设计-正式版-V1.0.md)、'
           '[接口评审状态清单](../../dashu-document/03-接口协议/04-索引与台账/接口评审状态清单.md) 与 '
           '[D1–D6 签认单](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md)。',
           '> 生成方式：`python3 scripts/check_contract_review.py --generate`（只读解析分册 §0）。',
           '> 本页只作设计侧判据核对，证据等级为 ① 模拟／静态，不是责任域联签、目标联调「通过」、'
           '真实联验或生产放行证据；`GATE_PENDING` 不提级。',
           '', '| # | 接口 | 方法与相对路径 | operationId | 设计评审 | 目标联调 | 差异 | 责任域 | 状态 |',
           '|---|---|---|---|---|---|---|---|---|']
    for index, (name, path, op, review, joint) in enumerate(rows, 1):
        diff, owner = OWNERS.get(op, DEFAULT_DIFF)
        state = '`GATE_PENDING`（首期不适用）' if '首期不适用' in joint else '`GATE_PENDING`'
        out.append(f'| {index} | {name} | `{path}` | `{op}` | {review} | {joint} | {diff} | {owner} | {state} |')
    out += ['', '## 结论', '',
            '- 32 项均为「设计评审通过」，目标联调状态按分册 §0 原样保留；'
            'W1 基线 11 项与目标增量 21 项的送审状态差不由本页改写。',
            '- [状态清单](../../dashu-document/03-接口协议/04-索引与台账/接口评审状态清单.md)、'
            '[D1–D6 签认单](../../openspec/changes/archive/2026-12-28-workflow-definition-api-joint-contracts/design.md) '
            '与本页差异均保持 `GATE_PENDING`；无条目提级或勾选。',
            '- 静态核对不构成联签、真实联验或生产放行；归档不解除门禁。', '']
    return '\n'.join(out)


def main():
    rows = api_rows()
    if len(rows) != 32:
        print(f'分册 §0 解析异常：{len(rows)} 项', file=sys.stderr)
        return 1
    expected = render(rows)
    if '--generate' in sys.argv:
        DOC.write_text(expected, encoding='utf-8')
        print('已由分册 §0 重新生成 docs/contract-review.md')
        return 0
    if not DOC.exists():
        print('缺少 docs/contract-review.md', file=sys.stderr)
        return 1
    actual = DOC.read_text(encoding='utf-8')
    if actual != expected:
        print('设计侧核对页与分册 §0 不一致，请运行 --generate', file=sys.stderr)
        return 1
    if '`GATE_PENDING`' not in actual or '[x]' in actual:
        print('台账状态被提级或勾选', file=sys.stderr)
        return 1
    print(f'设计侧判据核对通过：{len(rows)} 项状态／差异／责任域齐全，GATE_PENDING 未提级')
    return 0


if __name__ == '__main__':
    sys.exit(main())
