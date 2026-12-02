#!/usr/bin/env python3
"""Lexical comment/docstring span extraction (C++ / Lua / Python / Go /
TS-JS / Dart / Java / C#).

One API for the i18n campaign tooling:

    spans = comment_spans(path, src)   # [(start, end, kind), ...]
    has_cjk(text)                      # True when text contains CJK ideographs

kinds: "comment" (// /* */ -- #[[ ]]) or "docstring" (Python docstrings only).

C++: line/ block comments, string and char literals with escapes, raw strings
R"delim(...)delim".  Lua: -- line, --[[...]] / --[=[...]=] blocks, short and
long strings.  Python: tokenize-based; COMMENT tokens plus docstrings (the
first string statement of a module / class / function).  Go: line/ block
comments, interpreted and raw strings, rune literals.

TS/JS/JSX: line/ block comments, ' " strings, ` templates with ${...}
interpolation (mode stack), regex literals via a prev-token heuristic
(line-bounded scan honouring [...] classes).  JSX text/attribute values are
copy or strings, never comments.  Dart: // /// /* */ (nestable), single /
double / triple-quoted strings with $x / ${...} interpolation, r'...' raw
strings.  Java: line/ block comments, strings, char literals, triple-quoted
text blocks.  C#: line/ block comments, strings, @"..." verbatim, $"..."
interpolated (brace nesting), triple-quoted raw strings, char literals.

Strings are NOT spans: Chinese string literals (log / UI / error copy) must
stay byte-identical by campaign rule.
"""
from __future__ import annotations

import io
import re
import sys
import tokenize

# CJK unified ideographs + ext A + compat ideographs
_CJK_RE = re.compile("[㐀-䶿一-鿿豈-﫿]")
ALLOW_MARK = "i18n-allow"


def has_cjk(text: str) -> bool:
    return bool(_CJK_RE.search(text))


def line_of_offset(src: str, off: int) -> int:
    return src.count("\n", 0, off) + 1


def _cpp_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and i + 1 < n:
            if src[i + 1] == "/":
                j = i + 2
                while j < n and src[j] != "\n":
                    if src[j] == "\\" and j + 1 < n and src[j + 1] == "\n":
                        j += 2  # line continuation: // comment spills to next line
                        continue
                    j += 1
                spans.append((i, j, "comment"))
                i = j
                continue
            if src[i + 1] == "*":
                j = src.find("*/", i + 2)
                j = n if j < 0 else j + 2
                spans.append((i, j, "comment"))
                i = j
                continue
        if c == '"':
            # C++11 raw string R"delim( ... )delim": the scanner sits on the
            # opening quote, so look back for the R of the prefix (R"/uR"/
            # UR"/u8R"/LR") that is not itself part of a longer identifier.
            p = i - 1
            if p >= 0 and src[p] == "R":
                q = p - 1
                while q >= 0 and src[q] in "uU8L":
                    q -= 1
                if q < 0 or not (src[q].isalnum() or src[q] == "_"):
                    m = re.match(r'"([^()\\ \t\n]*)\(', src[i:])
                    if m:  # raw string R"delim( ... )delim"
                        closer = ')' + m.group(1) + '"'
                        j = src.find(closer, i + m.end())
                        j = n if j < 0 else j + len(closer)
                        i = j
                        continue
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == '"' or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        if c == "'":
            # C++14 digit separator (60'000): the quote between alnum chars is
            # not a char-literal opener; skip one char and keep scanning.
            if i > 0 and i + 1 < n and src[i - 1] in "0123456789ABCDEFabcdef_" and (src[i + 1].isalnum() or src[i + 1] == "_"):
                i += 1
                continue
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == "'" or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        i += 1
    return spans


def _lua_long_level(src: str, i: int) -> int | None:
    """If src[i:] starts a long-bracket open [[ or [=[, return its level."""
    m = re.match(r"\[(=*)\[", src[i:])
    return len(m.group(1)) if m else None


def _lua_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if c == "-" and src[i + 1 : i + 2] == "-":
            lvl = _lua_long_level(src, i + 2)
            if lvl is not None:  # block comment --[[ ... ]] / --[=[ ... ]=]
                closer = "]" + "=" * lvl + "]"
                j = src.find(closer, i + 2)
                j = n if j < 0 else j + len(closer)
                spans.append((i, j, "comment"))
                i = j
                continue
            j = i + 2
            while j < n and src[j] != "\n":
                j += 1
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == '"' or c == "'":
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == c or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        lvl = _lua_long_level(src, i)
        if lvl is not None:  # long string [[ ... ]] (no preceding --)
            closer = "]" + "=" * lvl + "]"
            j = src.find(closer, i + 1)
            j = n if j < 0 else j + len(closer)
            i = j
            continue
        i += 1
    return spans


def _py_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    lines = src.splitlines(keepends=True)
    line_starts = [0]
    for line in lines:
        line_starts.append(line_starts[-1] + len(line))

    # Python 3.14 AST col_offset / end_col_offset are UTF-8 BYTE offsets
    # within the line; older versions use character offsets.  tokenize's
    # positions are always character offsets.  Convert both to absolute
    # character offsets so comment/docstring spans are exact on any version.
    def off(pos: tuple[int, int], *, byte_col: bool = False) -> int:
        line, col = pos
        start = line_starts[line - 1]
        if not byte_col:
            return start + col
        raw = lines[line - 1].encode("utf-8")
        return start + len(raw[:col].decode("utf-8", errors="ignore"))

    try:
        for tok in tokenize.generate_tokens(io.StringIO(src).readline):
            if tok.type == tokenize.COMMENT:
                spans.append((off(tok.start), off(tok.end), "comment"))
    except (tokenize.TokenError, IndentationError, TabError, SyntaxError):
        pass
    # Docstrings: authoritative via AST (first string statement of module /
    # class / function). Treated as translatable documentation, not strings.
    try:
        import ast

        tree = ast.parse(src)
        byte_cols = sys.version_info >= (3, 14)
        for node in ast.walk(tree):
            if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)):
                body = node.body
                if (
                    body
                    and isinstance(body[0], ast.Expr)
                    and isinstance(body[0].value, ast.Constant)
                    and isinstance(body[0].value.value, str)
                ):
                    a = body[0]
                    spans.append(
                        (
                            off((a.lineno, a.col_offset), byte_col=byte_cols),
                            off((a.end_lineno, a.end_col_offset), byte_col=byte_cols),
                            "docstring",
                        )
                    )
    except SyntaxError:
        pass
    spans.sort()
    return spans



def _go_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and src[i + 1 : i + 2] == "/":
            j = src.find("\n", i + 2)
            j = n if j < 0 else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and src[i + 1 : i + 2] == "*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == '"':
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == '"' or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        if c == "`":
            j = src.find("`", i + 1)
            j = n if j < 0 else j
            i = j + 1
            continue
        if c == "'":
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == "'" or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        i += 1
    return spans


_TS_REGEX_KEYWORDS = {
    "return", "typeof", "instanceof", "in", "of", "new", "delete", "void",
    "do", "else", "case", "yield", "await", "throw",
}
# After these the `/` cannot start a regex literal (division or plain slash).
_TS_REGEX_DENY = {")", "]", "}", "++", "--"}


def _ts_regex_end(src: str, i: int) -> int | None:
    """End offset (past closing / and flags) of the regex literal at src[i],
    or None when no same-line closer exists (then it is not a regex)."""
    n = len(src)
    j = i + 1
    in_class = False
    while j < n:
        c = src[j]
        if c == "\\":
            j += 2
            continue
        if c == "\n":
            return None  # regex literals are single-line
        if in_class:
            if c == "]":
                in_class = False
        elif c == "[":
            in_class = True
        elif c == "/":
            j += 1
            while j < n and (src[j].isalpha() or src[j] == "$" or src[j] == "_"):
                j += 1  # flags (gimsuyvd…); stop before punctuation/identifiers
            return j
        j += 1
    return None


def _ts_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    # ("code", brace_depth) inside ${...} interpolation, or ("str", quote)
    stack: list[tuple[str, int]] = [("code", 0)]
    prev = ""  # last significant token in code mode: identifier or punct char
    i, n = 0, len(src)
    while i < n:
        mode, depth = stack[-1]
        c = src[i]
        if mode == "str":
            if c == "\\":
                i += 2
                continue
            if c == "$" and src[i + 1 : i + 2] == "{" and stack[-1][1] == "`":
                stack.append(("code", 0))
                prev = ""
                i += 2
                continue
            if c == "\n" and stack[-1][1] != "`":
                stack.pop()  # unterminated single-line string: bail to code
                continue
            if c == stack[-1][1]:
                stack.pop()
                prev = "x"  # a closed literal denies a following regex
                i += 1
                continue
            i += 1
            continue
        if c == "/" and src[i + 1 : i + 2] == "/":
            j = src.find("\n", i + 2)
            j = n if j < 0 else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and src[i + 1 : i + 2] == "*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and (prev == "" or prev in _TS_REGEX_KEYWORDS
                         or (not (prev[0].isalnum() or prev[0] in "_$.")
                             and prev not in _TS_REGEX_DENY)):
            end = _ts_regex_end(src, i)
            if end is not None:
                prev = "x"
                i = end
                continue
        if c in "'\"`":
            stack.append(("str", c))
            i += 1
            continue
        if c == "{":
            i += 1
            prev = c
            # brace depth tracked only to keep ${...} frames balanced
            if len(stack) > 1:
                stack[-1] = ("code", depth + 1)
            continue
        if c == "}":
            if len(stack) > 1 and depth == 0:
                stack.pop()  # close the ${...} interpolation
                continue  # reprocess in the enclosing string frame
            i += 1
            prev = c
            if len(stack) > 1:
                stack[-1] = ("code", depth - 1)
            continue
        if c.isalnum() or c in "_$":
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] in "_$"):
                j += 1
            prev = src[i:j]
            i = j
            continue
        prev = c
        i += 1
    return spans


def _dart_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    # ("code", brace_depth, _, _) or ("str", quote, triple, raw)
    stack: list[tuple[str, int, bool, bool]] = [("code", 0, False, False)]
    i, n = 0, len(src)
    while i < n:
        frame = stack[-1]
        mode = frame[0]
        c = src[i]
        if mode == "str":
            _, quote, triple, raw = frame
            if not raw and c == "\\":
                i += 2
                continue
            if c == "$" and src[i + 1 : i + 2] == "{":
                stack.append(("code", 0, False, False))
                i += 2
                continue
            if triple and src[i : i + 3] == quote * 3:
                stack.pop()
                i += 3
                continue
            if not triple and c == quote:
                stack.pop()
                i += 1
                continue
            i += 1
            continue
        depth = frame[1]
        if c == "/" and src[i + 1 : i + 2] == "/":
            j = src.find("\n", i + 2)
            j = n if j < 0 else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and src[i + 1 : i + 2] == "*":
            level = 1  # Dart block comments nest
            j = i + 2
            while j < n and level:
                if src[j : j + 2] == "/*":
                    level += 1
                    j += 2
                elif src[j : j + 2] == "*/":
                    level -= 1
                    j += 2
                else:
                    j += 1
            j = n if (level and j >= n) else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c in "rR" and src[i + 1 : i + 2] in ("'", '"'):
            stack.append(("str", src[i + 1], False, True))
            i += 2
            continue
        if c in "'\"":
            triple = src[i : i + 3] == c * 3
            stack.append(("str", c, triple, False))
            i += 3 if triple else 1
            continue
        if c == "{":
            i += 1
            if len(stack) > 1:
                stack[-1] = ("code", depth + 1, False, False)
            continue
        if c == "}":
            if len(stack) > 1 and depth == 0:
                stack.pop()  # close the ${...} interpolation
                continue
            i += 1
            if len(stack) > 1:
                stack[-1] = ("code", depth - 1, False, False)
            continue
        i += 1
    return spans


def _java_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    i, n = 0, len(src)
    while i < n:
        c = src[i]
        if c == "/" and src[i + 1 : i + 2] == "/":
            j = src.find("\n", i + 2)
            j = n if j < 0 else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and src[i + 1 : i + 2] == "*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == '"' and src[i : i + 3] == '"""':
            j = i + 3  # text block (Java 15+), escapes still apply
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j : j + 3] == '"""':
                    j += 3
                    break
                j += 1
            i = j
            continue
        if c == '"':
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == '"' or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        if c == "'":
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == "'" or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        i += 1
    return spans


def _cs_spans(src: str) -> list[tuple[int, int, str]]:
    spans: list[tuple[int, int, str]] = []
    # ("code", brace_depth, _, _) or ("str", quote, verbatim, interp)
    stack: list[tuple[str, int, bool, bool]] = [("code", 0, False, False)]
    i, n = 0, len(src)
    while i < n:
        frame = stack[-1]
        mode = frame[0]
        c = src[i]
        if mode == "str":
            _, _, verbatim, interp = frame
            if verbatim and c == '"':
                if src[i + 1 : i + 2] == '"':  # "" is a literal quote
                    i += 2
                    continue
                stack.pop()
                i += 1
                continue
            if not verbatim and c == "\\":
                i += 2
                continue
            if interp and c == "{":
                if src[i + 1 : i + 2] == "{":  # {{ literal brace
                    i += 2
                    continue
                stack.append(("code", 0, False, False))
                i += 1
                continue
            if interp and c == "}" and src[i + 1 : i + 2] == "}":
                i += 2
                continue
            if c == '"':
                stack.pop()
                i += 1
                continue
            i += 1
            continue
        depth = frame[1]
        if c == "/" and src[i + 1 : i + 2] == "/":
            j = src.find("\n", i + 2)
            j = n if j < 0 else j
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "/" and src[i + 1 : i + 2] == "*":
            j = src.find("*/", i + 2)
            j = n if j < 0 else j + 2
            spans.append((i, j, "comment"))
            i = j
            continue
        if c == "$" and src[i + 1 : i + 2] == '"':  # $"..." interpolated
            stack.append(("str", '"', False, True))
            i += 2
            continue
        if c == "$" and src[i + 1 : i + 3] == '@"':  # $@"..." both
            stack.append(("str", '"', True, True))
            i += 3
            continue
        if c == "@" and src[i + 1 : i + 2] == '"':  # @"..." verbatim
            stack.append(("str", '"', True, False))
            i += 2
            continue
        if c == "@" and src[i + 1 : i + 3] == '$"':  # @$"..." both
            stack.append(("str", '"', False, True))
            i += 3
            continue
        if c == '"' and src[i : i + 3] == '"""':  # C# 11 raw string
            j = src.find('"""', i + 3)
            i = n if j < 0 else j + 3
            continue
        if c == '"':
            stack.append(("str", '"', False, False))
            i += 1
            continue
        if c == "'":
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == "'" or src[j] == "\n":
                    break
                j += 1
            i = j + 1
            continue
        if c == "{":
            i += 1
            if len(stack) > 1:
                stack[-1] = ("code", depth + 1, False, False)
            continue
        if c == "}":
            if len(stack) > 1 and depth == 0:
                stack.pop()  # close the interpolated {expr}
                continue
            i += 1
            if len(stack) > 1:
                stack[-1] = ("code", depth - 1, False, False)
            continue
        i += 1
    return spans


_LEXERS = {
    ".cpp": _cpp_spans,
    ".cc": _cpp_spans,
    ".cxx": _cpp_spans,
    ".h": _cpp_spans,
    ".hh": _cpp_spans,
    ".hpp": _cpp_spans,
    ".hxx": _cpp_spans,
    ".inl": _cpp_spans,
    ".ipp": _cpp_spans,
    ".go": _go_spans,
    ".lua": _lua_spans,
    ".py": _py_spans,
    ".ts": _ts_spans,
    ".tsx": _ts_spans,
    ".js": _ts_spans,
    ".jsx": _ts_spans,
    ".mjs": _ts_spans,
    ".cjs": _ts_spans,
    ".mts": _ts_spans,
    ".cts": _ts_spans,
    ".dart": _dart_spans,
    ".java": _java_spans,
    ".cs": _cs_spans,
}


def comment_spans(path: str, src: str) -> list[tuple[int, int, str]]:
    """[(start, end, kind)] for the given path's language, sorted by start."""
    dot = path.rsplit(".", 1)[-1].lower()
    lexer = _LEXERS.get("." + dot)
    if lexer is None:
        return []
    return lexer(src)


def cjk_comment_spans(path: str, src: str) -> list[tuple[int, int, str]]:
    return [s for s in comment_spans(path, src) if has_cjk(src[s[0] : s[1]])]
