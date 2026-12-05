#!/usr/bin/env python3
"""Mutation self-test for check_no_cjk_comments.py.

Drives scan_text() on synthetic sources per drained face and asserts the
gate catches injected CJK comments, exempts string literals / code / the
`i18n-allow` mark, and that every gated extension has lexer coverage.
Run from scripts/ci/ (same import style as the gate itself).
"""
from __future__ import annotations

import sys

import cjk_comment_lexer as lexer
import check_no_cjk_comments as gate

FAILURES: list[str] = []


def check(name: str, cond: bool, detail: str = "") -> None:
    if not cond:
        FAILURES.append(f"{name}: {detail}")


# 1) Extension/lexer coverage: the gate must never list an extension the
#    lexer cannot parse (that would silently stop scanning that face).
for ext in gate.EXTENSIONS:
    check(
        f"lexer-covers-{ext}",
        f".{ext}" in lexer._LEXERS,
        "gated extension has no lexer entry",
    )

# 2) Per-face CJK line comment must be caught; the same CJK inside a string
#    literal must not be (copy in strings is allowed by design).
CASES = {
    "ts":    ('const a = 1;\n// 这是中文注释\nconst b = 2;\n', 'const s = "这是中文文案";\n'),
    "tsx":   ('const x = <div />;\n{/* 这是中文注释 */}\n', 'const x = <div title="中文文案" />;\n'),
    "js":    ('const a = 1;\n// 这是中文注释\n', 'const s = \'这是中文文案\';\n'),
    "jsx":   ('const x = <div />;\n// 这是中文注释\n', 'const x = <div>中文文案</div>;\n'),
    "mjs":   ('// 这是中文注释\nexport default 1;\n', 'export const s = "这是中文文案";\n'),
    "cjs":   ('// 这是中文注释\nmodule.exports = 1;\n', 'module.exports.s = "这是中文文案";\n'),
    "cs":    ('class A {}\n// 这是中文注释\n', 'class A { string S = "这是中文文案"; }\n'),
    "java":  ('class A {}\n// 这是中文注释\n', 'class A { String s = "这是中文文案"; }\n'),
    "dart":  ('void main() {}\n// 这是中文注释\n', 'void main() { print("这是中文文案"); }\n'),
    "go":    ('package a\n// 这是中文注释\n', 'package a\nvar s = "这是中文文案"\n'),
    "py":    ('# 这是中文注释\n', 's = "这是中文文案"\n'),
    "lua":   ('-- 这是中文注释\n', 's = "这是中文文案"\n'),
    "cpp":   ('// 这是中文注释\nint x;\n', 'const char* s = "这是中文文案";\n'),
    "h":     ('// 这是中文注释\nint x;\n', 'static const char* s = "这是中文文案";\n'),
}
for ext, (bad, good) in CASES.items():
    path = f"src/sample.{ext}"
    findings = gate.scan_text(path, bad)
    check(
        f"catches-{ext}",
        len(findings) == 1,
        f"expected 1 finding for injected CJK comment, got {findings}",
    )
    findings = gate.scan_text(path, good)
    check(
        f"exempts-string-{ext}",
        findings == [],
        f"string-literal CJK must not be flagged, got {findings}",
    )

# 3) Block comments per face.
BLOCK_CASES = {
    "ts":   "/* 这是中文块注释 */\nconst a = 1;\n",
    "java": "/**\n * 这是中文块注释\n */\nclass A {}\n",
    "cs":   "/*\n * 这是中文块注释\n */\nclass A {}\n",
    "dart": "/* 这是中文块注释 */\nvoid main() {}\n",
    "go":   "/*\n这是中文块注释\n*/\npackage a\n",
}
for ext, src in BLOCK_CASES.items():
    findings = gate.scan_text(f"src/sample.{ext}", src)
    check(f"catches-block-{ext}", len(findings) >= 1, f"got {findings}")

# 4) i18n-allow exemption.
findings = gate.scan_text("src/sample.ts", "// 这是中文注释 i18n-allow\n")
check("i18n-allow-exempt", findings == [], f"marked comment must be exempt, got {findings}")

# 5) Generated-path exclusion classes stay declared.
for prefix in ("pkg/pb/", "sdks/go/pkg/pb/"):
    check(f"excludes-{prefix}", prefix in gate.GENERATED_PREFIXES, "missing from GENERATED_PREFIXES")
check(
    "is-generated",
    gate.is_generated("pkg/pb/x.go") and gate.is_generated("sdks/go/pkg/pb/x.go")
    and not gate.is_generated("internal/x.go"),
    "is_generated filtering wrong",
)

if FAILURES:
    print(f"MUTATION-TEST FAIL ({len(FAILURES)}):")
    for f in FAILURES:
        print(f"  - {f}")
    sys.exit(1)
print(f"MUTATION-TEST OK ({len(CASES)} line faces + {len(BLOCK_CASES)} block faces + 4 gate rules)")
