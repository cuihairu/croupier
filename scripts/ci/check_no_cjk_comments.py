#!/usr/bin/env python3
"""Anti-regression gate: no Chinese (CJK) text in comments or docstrings.

Covers every drained first-party face: C++/Lua/Python/Go plus the TS/JS/JSX
(web, sdks/js), C#, Java and Dart (mobile) faces drained by the I18N-DRAIN
campaign.  Scans tracked source files; text inside string literals is NOT
flagged — Chinese user-facing copy (log / UI / error text, fixtures) is
allowed by design; comments and docstrings must be English.

A comment containing `i18n-allow` is exempt (rare, reviewed by hand).
Exit code 1 when any CJK comment text is found.
"""
from __future__ import annotations

import subprocess
import sys

from cjk_comment_lexer import ALLOW_MARK, comment_spans, has_cjk, line_of_offset

# Single source of truth for both the git ls-files globs and the lexer
# coverage check.  The lexer (cjk_comment_lexer.py) must support every
# extension listed here — test_no_cjk_gate_mutation.py asserts that.
EXTENSIONS = (
    # C++
    "cpp", "cc", "cxx", "h", "hh", "hpp", "hxx", "inl", "ipp",
    # scripting / Go
    "lua", "py", "go",
    # TS / JS / JSX (web, sdks/js, scripts)
    "ts", "tsx", "js", "jsx", "mjs", "cjs", "mts", "cts",
    # game SDKs / mobile
    "cs", "java", "dart",
)

# Generated protobuf output is committed under pkg/pb/ (mirrored in
# sdks/go/pkg/pb/); its comments come from .proto sources, not hand-written
# code, so the gate skips them (same exclusion as the review checklists in
# CLAUDE.md).  Other generated faces (sdks/cpp/vcpkg, web/src/.umi*) are not
# tracked by git, so `git ls-files` already skips them.
GENERATED_PREFIXES = ("pkg/pb/", "sdks/go/pkg/pb/")


def is_generated(path: str) -> bool:
    return path.startswith(GENERATED_PREFIXES)


def scan_text(path: str, src: str) -> list[str]:
    """CJK-comment findings for one file as `line: CJK in kind: text` strings."""
    findings = []
    for start, end, kind in comment_spans(path, src):
        text = src[start:end]
        if has_cjk(text) and ALLOW_MARK not in text:
            label = "docstring" if kind == "docstring" else "comment"
            findings.append(
                f"{line_of_offset(src, start)}: CJK in {label}: {text.strip()[:120]}"
            )
    return findings


def main() -> int:
    globs = [f"*.{ext}" for ext in EXTENSIONS]
    out = subprocess.run(
        ["git", "ls-files", *globs],
        capture_output=True, text=True, check=True,
    )
    files = [p for p in out.stdout.splitlines() if p]
    files = [p for p in files if not is_generated(p)]
    total = 0
    for path in files:
        try:
            with open(path, "r", encoding="utf-8", errors="replace") as f:
                src = f.read()
        except OSError as e:
            print(f"error: cannot read {path}: {e}", file=sys.stderr)
            total += 1
            continue
        for msg in scan_text(path, src):
            total += 1
            print(f"{path}:{msg}")
    if total:
        print(f"\ni18n gate: {total} CJK comment occurrence(s) found — comments must be English.")
        return 1
    print("i18n gate: OK (no CJK in comments)")
    return 0


if __name__ == "__main__":
    sys.exit(main())
