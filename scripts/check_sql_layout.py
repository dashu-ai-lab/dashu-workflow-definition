#!/usr/bin/env python3
"""两库唯一 schema.sql 入口与单库归属的只读核对（D11、WDHA-03）。

用法：python3 scripts/check_sql_layout.py
不改写任何 SQL、OpenAPI 或正式文档；只输出可复验的盘点结论。
"""

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EXPECTED = {'workflow_definition': 8, 'workflow_component_catalog': 2}


def main():
    issues, lines = [], []
    for name, expected_tables in sorted(EXPECTED.items()):
        folder = ROOT / 'database' / name
        entries = sorted(p.name for p in folder.iterdir() if p.is_file())
        if entries != ['schema.sql']:
            issues.append(f'database/{name}/ 应恰有 schema.sql，实际 {entries}')
            continue
        text = (folder / 'schema.sql').read_text(encoding='utf-8')
        tables = re.findall(r'^CREATE TABLE\s+([a-z_]+)\.([a-z_]+)', text, re.M)
        count = len(tables)
        lines.append(f'database/{name}/schema.sql：{count} 张表，唯一入口 schema.sql')
        if count != expected_tables:
            issues.append(f'database/{name}/schema.sql 表数应为 {expected_tables}，实际 {count}')
        if any(schema != name for schema, _ in tables):
            issues.append(f'database/{name}/schema.sql 出现跨库表引用')
        for other in EXPECTED:
            if other != name and re.search(rf'{other}\.', text):
                issues.append(f'database/{name}/schema.sql 引用另一逻辑库 {other}')
        if re.search(r'^CREATE TABLE[^\n]*component_seal_block', text, re.M):
            issues.append(f'database/{name}/schema.sql 含候选阻断表，候选默认关闭')
        if not re.search(rf'CREATE SCHEMA {name};', text):
            issues.append(f'database/{name}/schema.sql 缺少本库 SCHEMA 声明')
    other_sql = [p.relative_to(ROOT).as_posix()
                 for p in (ROOT / 'database').rglob('*.sql')
                 if p.name != 'schema.sql']
    if other_sql:
        issues.append('出现第二套 SQL 入口或别名：' + '、'.join(other_sql))
    for line in lines:
        print(line)
    if issues:
        for item in issues:
            print('SQL 布局核对失败：' + item, file=sys.stderr)
        return 1
    print('SQL 布局核对通过：两库独立归属、无跨库引用、无别名、候选不入基线')
    return 0


if __name__ == '__main__':
    sys.exit(main())
