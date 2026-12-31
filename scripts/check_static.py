#!/usr/bin/env python3
"""开发线静态检查：04 §5 代码质量门禁 + 契约/门禁红线断言。

用法：
  python3 scripts/check_static.py            检查整仓结构红线与本次改动手写 Go 代码
  python3 scripts/check_static.py --selftest 注入反例验证脚本会非零退出
  python3 scripts/check_static.py --file X.go 对单个注入文件执行完整质量检查

只检查仓内 Go 代码；正式方案、API 分册、OpenAPI、schema.sql 与主规格一律只读核对。
"""

import re
import subprocess
import sys
import tempfile
import unicodedata
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MAX_COLUMNS = 120
MAX_FUNCTION_LINES = 80
MIN_COMMENT_RATIO = 0.30
# 已登记码表：registeredErrors 12 项 + 401002（上游确认过期）+ 500001（兜底）。
FALLBACK_CODES = {401002, 500001}
# 允许创建裸错误的具名哨兵声明与启动期诊断文件；其余层间错误必须沿用哨兵或 %w 包装。
SENTINEL_FILES = {
    'internal/domain/definition.go',
    'internal/transport/http.go',
    'cmd/workflow-definition/main.go',
}
# import 依次按 Golang 标准库／业务代码库／第三方库分组，组间以空行分隔。
MODULE_PATH = 'github.com/dashu-ai-lab/dashu-workflow-definition/'
IMPORT_GROUP_ORDER = {'S': 0, 'B': 1, 'T': 2}


def display_width(line):
    """按显示列计：Tab 展开为 8 列制表位，全角字符占 2 列。"""
    expanded = line.expandtabs(8)
    return sum(2 if unicodedata.east_asian_width(c) in ('W', 'F') else 1 for c in expanded)


def go_files():
    return sorted(p for p in ROOT.rglob('*.go') if '.git' not in p.parts)


def changed_go_files():
    """04 §5 只作用于新增或修改的手写 Go 代码。

    机械的模块名／导入前缀整体替换不算语义修改：这类 diff 的增删行只含旧前缀，
    否则一次改名就会把全部历史存量误纳入质量门禁，与设计 D14 的取舍相悖。
    """
    old_prefix = 'dashu-ai-workflow-definition'
    names, mechanical = set(), set()
    diff = subprocess.run(['git', 'diff', '--name-only', 'HEAD'], cwd=ROOT,
                          capture_output=True, text=True)
    for line in diff.stdout.splitlines():
        if line.endswith('.go') and line.startswith(('cmd/', 'internal/')):
            names.add(line)
            patch = subprocess.run(['git', 'diff', '--unified=0', 'HEAD', '--', line],
                                   cwd=ROOT, capture_output=True, text=True)
            minus = [l[1:] for l in patch.stdout.splitlines()
                     if l.startswith('-') and not l.startswith('---')]
            plus = [l[1:] for l in patch.stdout.splitlines()
                    if l.startswith('+') and not l.startswith('+++')]
            if minus and [l.replace(old_prefix, old_prefix.replace('dashu-ai-', 'dashu-'))
                          for l in minus] == plus:
                mechanical.add(line)
    other = subprocess.run(['git', 'ls-files', '--others', '--exclude-standard'],
                           cwd=ROOT, capture_output=True, text=True)
    for line in other.stdout.splitlines():
        if line.endswith('.go') and line.startswith(('cmd/', 'internal/')):
            names.add(line)
    tracked = names - mechanical
    result = []
    for name in sorted(tracked):
        path = ROOT / name
        if not path.exists():
            continue
        if name in other.stdout.splitlines():
            result.append((path, None))  # 新增文件：全文件按 04 §5 检查。
            continue
        patch = subprocess.run(['git', 'diff', '--unified=0', 'HEAD', '--', name],
                               cwd=ROOT, capture_output=True, text=True)
        added, current = set(), 0
        for line in patch.stdout.splitlines():
            if line.startswith('@@'):
                match = re.search(r'\+(\d+)(?:,(\d+))?', line)
                current = int(match.group(1)) if match else 0
            elif line.startswith('+') and not line.startswith('+++'):
                added.add(current)
                current += 1
            elif line.startswith(' ') and current:
                current += 1
        result.append((path, added))
    return result


def strip_non_code(line):
    """去掉行内注释与字符串字面量，避免把中文注释里的数字当魔幻数字。"""
    return re.sub(r'"(?:\\.|[^"\\])*"|`[^`]*`|//.*', '', line)


def function_spans(lines):
    """返回函数声明行至闭合花括号的物理行区间，包含空行与注释。"""
    spans, start, depth = [], None, 0
    for number, line in enumerate(lines, 1):
        if re.match(r'^func\s', line):
            start, depth = number, line.count('{') - line.count('}')
        elif start is not None:
            depth += line.count('{') - line.count('}')
            if depth <= 0:
                spans.append((start, number))
                start = None
    return spans


def quality_issues(path, changed_lines=None):
    """检查手写 Go 文件的行宽、函数长度、注释比例、具名常量与打桩禁用。

    新增文件按全文件检查；既有文件的局部改动只检查改动行及其所在函数，
    避免为凑注释比例一次性改写历史存量（设计 D14 明确不选该做法）。
    """
    rel = path.relative_to(ROOT).as_posix()
    text = path.read_text(encoding='utf-8')
    lines = text.splitlines()
    scope = changed_lines if changed_lines is not None else set(range(1, len(lines) + 1))
    issues = []
    for number, line in enumerate(lines, 1):
        if number in scope and display_width(line) > MAX_COLUMNS:
            issues.append(f'{rel}:{number} 行宽超过 {MAX_COLUMNS} 列')
    for start, end in function_spans(lines):
        if end - start + 1 > MAX_FUNCTION_LINES and any(n in scope for n in range(start, end + 1)):
            issues.append(f'{rel}:{start} 函数超过 {MAX_FUNCTION_LINES} 行')
    if 'gomonkey' in text:
        issues.append(f'{rel} 禁用 gomonkey 等运行时打桩')
    if changed_lines is None and not rel.endswith('_test.go'):
        nonempty = [l for l in lines if l.strip()]
        comments = [l for l in nonempty if l.strip().startswith('//')
                    and not l.strip().startswith('//go:')]
        if nonempty and len(comments) / len(nonempty) < MIN_COMMENT_RATIO:
            issues.append(f'{rel} 简体中文有效注释比例不足 {MIN_COMMENT_RATIO:.0%}')
    if not rel.endswith('_test.go'):
        for number, line in enumerate(lines, 1):
            if number not in scope or line.strip().startswith('//'):
                continue
            for literal in re.findall(r'(?<![\w.])\d{3,}(?![\w.])', strip_non_code(line)):
                if int(literal) not in FALLBACK_CODES and not literal.startswith(('400', '401', '403',
                                                                                  '404', '409', '412',
                                                                                  '500', '503')):
                    issues.append(f'{rel}:{number} 魔幻数字 {literal} 应使用具名常量')
    if rel.endswith('_test.go') and 't.Run(' not in text:
        issues.append(f'{rel} 缺少表驱动 t.Run 子场景')
    return issues


def import_group(path):
    """按导入路径判别类别：本 module 为业务代码库，首段含点的为第三方库，其余为标准库。"""
    if path.startswith(MODULE_PATH):
        return 'B'
    if '.' in path.split('/')[0]:
        return 'T'
    return 'S'


def import_group_issues(rel, text):
    """核对 import 块按标准库／业务代码库／第三方库依次分组，且组间空行分隔。"""
    match = re.search(r'^import \(\n(.*?)^\)', text, re.M | re.S)
    if not match:
        return []
    issues = []
    sections = [s for s in re.split(r'\n\s*\n', match.group(1).strip('\n')) if s.strip()]
    previous = -1
    for section in sections:
        paths = []
        for line in section.splitlines():
            entry = re.match(r'^\s*(?:[A-Za-z_][\w]*\s+)?"([^"]+)"\s*$', line)
            if not entry:
                return []  # 行内注释等复杂写法不纳入本断言，由 gofmt 处理。
            paths.append(entry.group(1))
        ranks = {IMPORT_GROUP_ORDER[import_group(path)] for path in paths}
        if len(ranks) != 1:
            issues.append(f'{rel} import 同一分组内混入不同类别的库')
            continue
        rank = ranks.pop()
        if rank <= previous:
            issues.append(f'{rel} import 分组顺序应为 Golang 标准库／业务代码库／第三方库')
        previous = rank
    return issues


def registered_codes():
    """从 registeredErrors 提取已登记码并校验 floor(code/1000)==HTTP。"""
    text = (ROOT / 'internal/transport/commands.go').read_text(encoding='utf-8')
    table = re.search(r'var registeredErrors = \[\]struct \{.*?\n\}\{(.*?)\n\}', text, re.S)
    issues, codes = [], set(FALLBACK_CODES)
    if not table:
        return {'500001'}, ['registeredErrors 码表缺失']
    for status, code in re.findall(r'\{\s*\w+(?:\.\w+)?,\s*(\d{3}),\s*(\d{6}),', table.group(1)):
        codes.add(int(code))
        if int(code) // 1000 != int(status):
            issues.append(f'已登记码 {code} 与 HTTP {status} 不满足 floor(code/1000)==HTTP')
    return codes, issues


def layer_red_lines(rel, text, codes):
    """层间带码错误红线：沿用哨兵、只使用已登记码、不造第二套错误框架。"""
    issues = []
    if rel.endswith('_test.go'):
        return issues
    for number, line in enumerate(text.splitlines(), 1):
        if rel not in SENTINEL_FILES and re.search(r'errors\.New\(|fmt\.Errorf\((?!.*%w)', line):
            issues.append(f'{rel}:{number} 层间裸错误上抛，须沿用具名哨兵或 %w 包装')
        for literal in re.findall(r'(?<![\w.])[45]\d{5}(?![\w.])', strip_non_code(line)):
            if int(literal) not in codes:
                issues.append(f'{rel}:{number} 未登记六位错误码 {literal}')
        for banned in ('internal/specconst', 'internal/errcode', 'internal/apierror'):
            if banned in line:
                issues.append(f'{rel}:{number} 出现第二套错误框架 {banned}')
    return issues


def structural_issues():
    """整仓红线：gofmt、打桩、裸错误跨层、未登记码、候选默认关闭、台账未提级。"""
    issues = []
    files = go_files()
    result = subprocess.run(['gofmt', '-l'] + [str(p) for p in files],
                            capture_output=True, text=True)
    for line in result.stdout.splitlines():
        issues.append(f'{Path(line).relative_to(ROOT)} 未通过 gofmt')
    codes, code_issues = registered_codes()
    issues.extend(code_issues)
    for path in files:
        rel = path.relative_to(ROOT).as_posix()
        issues.extend(import_group_issues(rel, path.read_text(encoding='utf-8')))
    for path in files:
        rel = path.relative_to(ROOT).as_posix()
        if rel.endswith('_test.go') or '.git' in path.parts:
            continue
        text = path.read_text(encoding='utf-8')
        if 'gomonkey' in text:
            issues.append(f'{rel} 禁用 gomonkey 等运行时打桩')
        issues.extend(layer_red_lines(rel, text, codes))
    target = (ROOT / 'openapi.workflow-definition.target.v1.yaml').read_text(encoding='utf-8')
    if 'x-workflow-first-phase-enabled: false' not in target:
        issues.append('目标 OpenAPI 缺少 x-workflow-first-phase-enabled: false')
    if 'x-workflow-first-phase-enabled: true' in target:
        issues.append('目标 OpenAPI 首期开关被提级为 true')
    for path in files:
        if path.name.endswith('_test.go'):
            continue
        if re.search(r'Handle(?:Func)?\([^\n]*deprecations', path.read_text(encoding='utf-8')):
            issues.append(f'{path.relative_to(ROOT)} 注册了首期禁用的在线下架入口')
    gate = ROOT / 'docs/gate-pending.md'
    if not gate.exists():
        issues.append('缺少 docs/gate-pending.md 门禁台账')
    elif any(line.startswith(('| `WG-', '- [')) and '- [x]' in line
             for line in gate.read_text(encoding='utf-8').splitlines()):
        issues.append('docs/gate-pending.md 出现被提级的 GATE_PENDING 条目')
    return issues


def selftest():
    """构造故意注入的反例，验证每条质量红线都能被检出，再验证基线样例通过。"""
    expected = {
        '行宽超过': 'package sample\n\n' + '// ' + '注' * 70 + '\nvar X = 1\n',
        '函数超过': 'package sample\n\nfunc Long() {\n' + '\tvar x = 1\n' * 90 + '}\n',
        '简体中文有效注释比例不足': 'package sample\n\nfunc Bare() int { return 7 }\n',
        '魔幻数字': 'package sample\n\n// 说明\n// 边界\n// 语义\nfunc Limit() int { return 65536 }\n',
        '运行时打桩': 'package sample\n\n// 说明\n// 边界\n// 语义\nimport "github.com/agiledragon/gomonkey/v2"\nvar _ = gomonkey.ApplyFunc\n',
        '缺少表驱动': 'package sample\n\nimport "testing"\n\nfunc TestX(t *testing.T) { _ = t }\n',
    }
    with tempfile.TemporaryDirectory(prefix='.tmp-check-static-', dir=ROOT) as tmp:
        folder = Path(tmp)
        found = set()
        for marker, content in expected.items():
            target = folder / ('sample_test.go' if marker == '缺少表驱动' else 'sample.go')
            target.write_text(content, encoding='utf-8')
            hits = quality_issues(target)
            if any(marker in hit for hit in hits):
                found.add(marker)
        missing = set(expected) - found
        if missing:
            print('静态自检失败：以下反例未被检出：' + '、'.join(sorted(missing)), file=sys.stderr)
            return 1
        good = folder / 'good.go'
        good.write_text('package sample\n\n// 说明边界。\n// 语义与失败处理。\n'
                        '// 并发与事务边界。\nconst limit = 10\n\n// Read 返回受管上限。\n'
                        'func Read() int { return limit }\n', encoding='utf-8')
        clean = quality_issues(good)
        if clean:
            print('静态自检失败：合规样例被误报：' + '; '.join(clean), file=sys.stderr)
            return 1
    codes, _ = registered_codes()
    error_samples = {
        '层间裸错误上抛': ('internal/application/bad.go',
                    'package application\n\nimport "errors"\nfunc F() error { return errors.New("x") }\n'),
        '未登记六位错误码': ('internal/infrastructure/bad.go',
                     'package infrastructure\n\nconst code = 509999\n'),
        '出现第二套错误框架': ('internal/bootstrap/bad.go',
                      'package bootstrap\n\nimport "github.com/dashu-ai-lab/dashu-workflow-definition/internal/specconst"\nvar _ = specconst.X\n'),
    }
    for marker, (rel, content) in error_samples.items():
        if not any(marker in hit for hit in layer_red_lines(rel, content, codes)):
            print(f'静态自检失败：带码错误反例「{marker}」未被检出', file=sys.stderr)
            return 1
    if layer_red_lines('internal/application/good.go',
                       'package application\n\nfunc F(err error) error { return fmt.Errorf("包装: %w", err) }\n',
                       codes):
        print('静态自检失败：%w 包装沿用原码被误报', file=sys.stderr)
        return 1
    ordered = ['package application', '', 'import (', '\t"context"', '',
               '\t"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"', '',
               '\t"go.opentelemetry.io/otel/trace"', ')', '']
    reversed_groups = ordered.copy()
    reversed_groups[5], reversed_groups[7] = reversed_groups[7], reversed_groups[5]
    mixed = ['package application', '', 'import (', '\t"context"',
             '\t"github.com/dashu-ai-lab/dashu-workflow-definition/internal/domain"', '',
             '\t"go.opentelemetry.io/otel/trace"', ')', '']
    if not any('import 分组顺序' in hit
               for hit in import_group_issues('internal/application/order.go', '\n'.join(reversed_groups))):
        print('静态自检失败：import 分组逆序反例未被检出', file=sys.stderr)
        return 1
    if not any('import 同一分组内混入' in hit
               for hit in import_group_issues('internal/application/order.go', '\n'.join(mixed))):
        print('静态自检失败：import 分组混排反例未被检出', file=sys.stderr)
        return 1
    if import_group_issues('internal/application/order.go', '\n'.join(ordered)):
        print('静态自检失败：合规 import 分组被误报', file=sys.stderr)
        return 1
    print('静态自检通过：行宽／函数长度／注释比例／具名常量／打桩／t.Run、带码错误三类反例'
          '与 import 分组两类反例全部被检出')
    return 0


def main():
    if '--selftest' in sys.argv:
        return selftest()
    if '--file' in sys.argv:
        index = sys.argv.index('--file')
        issues = quality_issues(Path(sys.argv[index + 1]).resolve())
    else:
        issues = structural_issues()
        changed = changed_go_files()
        for path, lines in changed:
            issues.extend(quality_issues(path, lines))
        print(f'改动手写 Go 文件 {len(changed)} 个；红线断言见输出')
    if issues:
        for item in issues:
            print('静态检查失败：' + item, file=sys.stderr)
        print(f'共 {len(issues)} 项', file=sys.stderr)
        return 1
    print('静态检查通过：gofmt／结构红线／候选默认关闭／改动代码质量门禁')
    return 0


if __name__ == '__main__':
    sys.exit(main())
