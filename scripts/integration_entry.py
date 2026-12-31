#!/usr/bin/env python3
"""可重复隔离联调入口（04 §3.1、WDHA-08、tasks.md 9.2）。

用法：python3 scripts/integration_entry.py
只读取环境变量名与仓内可复验命令，不打印或写入任何密钥、DSN、源码或敏感正文。
缺真实组件夹具时精确登记为阻塞，不伪造联调通过、不把模拟证据提级。
"""

import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
REPORT = ROOT / 'docs/integration-report.md'
# 只登记变量名，不读取或输出变量值。
PREREQUISITES = {
    'WORKFLOW_DEFINITION_TEST_DSN': 'WD-B02 两库空库基线与最小权限角色',
    'WORKFLOW_DEFINITION_TEST_RUNTIME_ROLE': 'WD-B02 运行角色围栏',
    'WORKFLOW_DEFINITION_ENGINE_ENDPOINT': 'WD-B03 引擎能力批查真实组件',
    'WORKFLOW_DEFINITION_RESOURCE_ENDPOINT': 'WD-B03 资源权威',
    'WORKFLOW_DEFINITION_PERMISSION_ENDPOINT': 'WD-B03 统一权限在线判权',
    'WORKFLOW_DEFINITION_APPROVAL_ENDPOINT': 'WD-B05 审批／发布／任务中心私有线规',
    'WORKFLOW_DEFINITION_CODE_SANDBOX': 'WD-B04 双语言隔离沙箱',
}
BOUNDARIES = ('正常', '无权', '撤权', '过期', '重复', '依赖失败')
LEVELS = ('① 模拟', '② 真实组件集成', '③ 隔离端到端', '④ 正式验收')
LOCAL_TESTS = [['go', 'test', './...', '-count=1'], ['go', 'test', '-race', './...', '-count=1'],
               ['python3', 'scripts/check_static.py'], ['python3', 'scripts/check_architecture.py'],
               ['python3', 'scripts/check_sql_layout.py'],
               ['python3', 'scripts/check_contract_review.py']]


def run_local():
    """仓内可复验的模拟级边界用例；任一失败即报告失败并停止提级。"""
    results = []
    for command in LOCAL_TESTS:
        done = subprocess.run(command, cwd=ROOT, capture_output=True, text=True)
        results.append((' '.join(command), done.returncode == 0))
    return results


def main():
    missing = [f'{name}（{blocker}）' for name, blocker in PREREQUISITES.items()
               if not os.environ.get(name)]
    results = run_local()
    lines = ['# 隔离联调入口报告', '',
             '> 由 `python3 scripts/integration_entry.py` 生成；只记录环境变量名与命令结果，'
             '不记录密钥、DSN、源码或敏感正文。',
             '> 证据等级：' + '／'.join(LEVELS) + '。本页当前结论为 ① 模拟／阻塞，不构成真实联验或生产放行。',
             '', '## 联调流程（入口固定，真实步骤待夹具齐备）', '',
             '1. 自动隔离环境：独立作用域与租户、独立连接与最小角色，不复用生产配置。',
             '2. 用正式管理接口登记并回读组件／草稿／版本，补齐前置流程等待真实回执。',
             '3. 覆盖边界：' + '／'.join(BOUNDARIES) + '；无权与撤权断言拒绝后的状态与副作用。',
             '4. 复测与收尾：原键恢复、租约回收、临时对象清理与证据归档。', '',
             '## 仓内可复验命令（① 模拟）', '',
             '| 命令 | 结果 | 证据等级 |', '|---|---|---|']
    for command, ok in results:
        lines.append(f'| `{command}` | {"通过" if ok else "失败"} | ① 模拟 |')
    lines += ['', '## 真实组件夹具状态（阻塞项）', '']
    if missing:
        for item in missing:
            lines.append(f'- 缺失：{item} → `GATE_PENDING`，不提级证据、不勾选销项')
    else:
        lines.append('- 夹具齐备时由责任域按上述流程执行 ②／③／④ 级验收；本脚本不代签、不自动放行。')
    lines += ['', '## 结论', '',
              '- 本入口可重复执行；静态与隔离测试只证明仓内可复验边界，'
              '不作责任域联签、真实联验或生产放行证据。',
              '- 缺项见 [fixture-blockers.md](fixture-blockers.md) 与 [gate-pending.md](gate-pending.md)；'
              '归档不解除门禁。', '']
    REPORT.write_text('\n'.join(lines), encoding='utf-8')
    failed = [c for c, ok in results if not ok]
    print(f'隔离联调入口：仓内命令 {len(results) - len(failed)}/{len(results)} 通过；'
          f'真实夹具缺项 {len(missing)} 项；报告 docs/integration-report.md')
    if failed:
        print('仓内门禁失败：' + '、'.join(failed), file=sys.stderr)
        return 1
    return 0


if __name__ == '__main__':
    sys.exit(main())
