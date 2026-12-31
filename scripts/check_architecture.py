#!/usr/bin/env python3
"""分层与归属红线断言：反向依赖、纯领域规则混入连接池、跨领域 SQL／共享写角色。

用法：
  python3 scripts/check_architecture.py            检查当前仓库
  python3 scripts/check_architecture.py --selftest 注入三类反例验证断言按预期失败

代码组织与分层规范 04 §2、技术方案 §2「禁止跨领域 SQL、外键、共享写角色、
跨领域事务或通用跨模块权限」与设计 D3/D11 的执行口径。
"""

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DOMAIN_IMPORT_BAN = ('internal/transport', 'internal/bootstrap',
                     'internal/infrastructure', 'database/sql', 'github.com/jackc/pgx')
APPLICATION_IMPORT_BAN = ('internal/transport', 'internal/bootstrap', 'database/sql')
SCHEMAS = ('workflow_definition', 'workflow_component_catalog')


def source_issues(rel, text):
    """对单个 Go 源文件执行分层与归属断言。"""
    issues = []
    if rel.startswith('internal/domain/'):
        for banned in DOMAIN_IMPORT_BAN:
            if f'"{banned}' in text or f'"{banned}/' in text:
                issues.append(f'{rel} 领域层反向依赖 {banned}')
        if '*sql.DB' in text or 'pgx.Conn' in text:
            issues.append(f'{rel} 纯领域规则混入连接池')
    if rel.startswith('internal/application/'):
        for banned in APPLICATION_IMPORT_BAN:
            if f'"{banned}' in text or f'"{banned}/' in text:
                issues.append(f'{rel} 应用层反向依赖 {banned}')
    # 同一 Go 文件同时引用两个库 Schema 即视为跨领域 SQL；目录库只允许 HTTP 适配。
    if rel.endswith('.go') and not rel.endswith('_test.go'):
        found = {s for s in SCHEMAS if f'{s}.' in text}
        if len(found) > 1:
            issues.append(f'{rel} 出现跨领域 SQL 引用')
        if 'JOIN workflow_' in text:
            issues.append(f'{rel} 出现跨领域 JOIN')
    return issues


def sql_issues(rel, text):
    """对单个空库基线执行单库归属与共享写角色断言。"""
    own = next((s for s in SCHEMAS if f'CREATE SCHEMA {s}' in text), None)
    issues = []
    if not own:
        issues.append(f'{rel} 缺少本库 CREATE SCHEMA 声明')
        return issues
    for other in SCHEMAS:
        if other != own and re.search(rf'{other}\.', text):
            issues.append(f'{rel} 出现跨领域外键或 {other} 引用')
    if re.search(r'GRANT\s+[^\n;]*\b(?:INSERT|UPDATE|DELETE|ALL)\b[^\n;]*\b(?:TO|ON)\b',
                 text, re.I):
        issues.append(f'{rel} 基线内登记共享写角色，应由 grants/ 单独配置')
    return issues


def architecture_issues():
    issues = []
    for path in sorted(ROOT.rglob('*.go')):
        if '.git' in path.parts:
            continue
        issues.extend(source_issues(path.relative_to(ROOT).as_posix(),
                                    path.read_text(encoding='utf-8')))
    for path in sorted((ROOT / 'database').rglob('*.sql')):
        issues.extend(sql_issues(path.relative_to(ROOT).as_posix(),
                                 path.read_text(encoding='utf-8')))
    return issues


def selftest():
    """注入三类反例，确认每条断言都能检出，再确认合规样例不误报。"""
    samples = {
        '领域层反向依赖': ('internal/domain/bad.go',
                   'package domain\n\nimport "internal/transport"\nvar _ = transport.X\n'),
        '纯领域规则混入连接池': ('internal/domain/bad2.go',
                       'package domain\n\nimport "database/sql"\nfunc F(db *sql.DB) {}\n'),
        '出现跨领域 SQL 引用': ('internal/infrastructure/bad.go',
                       'package infrastructure\n\nconst q = "SELECT * FROM workflow_definition.drafts '
                       'JOIN workflow_component_catalog.component_definition"\n'),
        '应用层反向依赖': ('internal/application/bad.go',
                   'package application\n\nimport "internal/bootstrap"\nvar _ = bootstrap.X\n'),
        '出现跨领域外键': ('database/workflow_definition/bad.sql',
                    'CREATE SCHEMA workflow_definition;\nREFERENCES workflow_component_catalog.x;\n'),
        '基线内登记共享写角色': ('database/workflow_definition/bad2.sql',
                       'CREATE SCHEMA workflow_definition;\nGRANT INSERT ON ALL TABLES TO shared;\n'),
    }
    for marker, (rel, text) in samples.items():
        hits = sql_issues(rel, text) if rel.endswith('.sql') else source_issues(rel, text)
        if not any(marker in hit for hit in hits):
            print(f'架构自检失败：反例「{marker}」未被检出', file=sys.stderr)
            return 1
    clean = source_issues('internal/domain/canonical.go', 'package domain\nfunc C() {}\n')
    clean += sql_issues('database/workflow_definition/schema.sql',
                        'CREATE SCHEMA workflow_definition;\nCREATE TABLE workflow_definition.x ();\n')
    if clean:
        print('架构自检失败：合规样例被误报：' + '; '.join(clean), file=sys.stderr)
        return 1
    print('架构自检通过：反向依赖／连接池进领域／跨领域 SQL 与共享写角色三类反例全部被检出')
    return 0


def main():
    if '--selftest' in sys.argv:
        return selftest()
    issues = architecture_issues()
    if issues:
        for item in issues:
            print('架构红线失败：' + item, file=sys.stderr)
        return 1
    print('架构红线通过：领域与应用单向依赖、两库独立归属、无跨领域 SQL 与共享写角色')
    return 0


if __name__ == '__main__':
    sys.exit(main())
