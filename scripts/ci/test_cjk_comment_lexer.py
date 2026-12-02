#!/usr/bin/env python3
"""Mutation self-test for cjk_comment_lexer span extraction.

Positive cases (CJK in comments -> flagged) and negative cases (CJK in
strings / JSX text / regex / interpolation -> NOT flagged) for every
supported language.  Chinese appears only inside test input literals, never
in this file's own comments or docstrings (the i18n gate scans them).

Run:  cd scripts/ci && python3 -m unittest test_cjk_comment_lexer -v
"""
from __future__ import annotations

import unittest

from cjk_comment_lexer import cjk_comment_spans, comment_spans

TS_LINE = "// 中文注释\nconst a = 1;\n"
TS_BLOCK = "/* 中文块注释 */\nconst a = 1;\n"
TS_STR = 'const a = "中文文案";\n'
TS_URL = "const u = 'http://x/中文路径';\n"
TS_TPL = "const s = `前缀 ${obj['键名']} 后缀`;\n"
TS_TPL_COMMENT = "const s = `${x /* 中文插值注释 */} y`;\n"
TS_REGEX_CLASS = "const re = /a[/]b\\/c/; // 中文尾注释\n"
TS_DIVISION = "const q = a / b / c; // 中文除号后注释\n"
TS_REGEX_RETURN = "function f() {\n  return /中文模式/;\n}\n"
TS_APOSTROPHE = "// don't 使用中文\n"
TS_JSX = 'const el = <div title="中文标题">中文文本</div>;\n'
TS_JSX_COMMENT = "const el = <div>{/* 中文JSX注释 */}</div>;\n"
TS_ESCAPED = 'const s = "中文\\"带引号\\"";\n'
TS_REGEX_FLAGS = "const m = str.match(/x/gi); // 中文flags后注释\n"
TS_TEMPLATE_NESTED = "const s = `a${ `内${q['嵌']}套` }b`;\n"

DART_DOC = "/// 中文文档注释\nfinal x = 1;\n"
DART_STR = "final s = '中文字符串';\n"
DART_NESTED_BLOCK = "/* a /* 中文嵌套 */ c */\nfinal x = 1;\n"
DART_INTERP = "final s = '值 ${map['键']} 尾';\n"
DART_RAW = "final p = r'$不插值$';\n"
DART_TRIPLE = "final doc = '''中文多行\n字符串''';\n"
DART_INTERP_COMMENT = "final s = 'x ${y /* 中文插值注释 */} z';\n"

JAVA_LINE = "// 中文注释\nint a = 1;\n"
JAVA_STR = 'String s = "中文字符";\n'
JAVA_TEXTBLOCK = 'String t = """\n    中文行\n    """;\n'
JAVA_CHAR = "char q = '\"';\nString s = \"后续中文串\";\n"

CS_LINE = "// 中文注释\nint a = 1;\n"
CS_VERBATIM = 'var p = @"C:\\路径 中文";\n'
CS_VERBATIM_QUOTES = 'var s = @"他说""中文""了";\n'
CS_INTERP = 'var s = $"值 {dict["键"]} 尾";\n'
CS_INTERP_COMMENT = 'var s = $"x {y /* 中文插值注释 */} z";\n'
CS_BRACE_ESCAPE = 'var s = $"{{中文原样}}";\n'
CS_RAW = 'var r = """\n中文原始串\n""";\n'

GO_LINE = "// 中文注释\nvar a = 1\n"
GO_RAW = "s := `原始串 中文`\n"
PY_DOC = 'def f():\n    "中文docstring"\n'
CPP_RAW = 'auto s = R"(中文原始串)"; // 中文注释\n'
LUA_BLOCK = "--[[ 中文块注释 ]]\nlocal s = '中文串'\n"


def spans_text(path: str, src: str) -> list[str]:
    return [src[s:e] for s, e, _ in cjk_comment_spans(path, src)]


class TsLexerTest(unittest.TestCase):
    def test_line_and_block_comments_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_LINE), ["// 中文注释"])
        self.assertEqual(spans_text("a.tsx", TS_BLOCK), ["/* 中文块注释 */"])

    def test_strings_not_flagged(self):
        for src in (TS_STR, TS_URL, TS_ESCAPED):
            self.assertEqual(spans_text("a.ts", src), [])

    def test_template_interpolation_string_not_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_TPL), [])
        self.assertEqual(spans_text("a.ts", TS_TEMPLATE_NESTED), [])

    def test_comment_inside_interpolation_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_TPL_COMMENT),
                         ["/* 中文插值注释 */"])

    def test_regex_with_class_and_slash_not_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_REGEX_CLASS), ["// 中文尾注释"])

    def test_division_chain_only_comment_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_DIVISION), ["// 中文除号后注释"])

    def test_cjk_regex_pattern_not_a_comment(self):
        self.assertEqual(spans_text("a.ts", TS_REGEX_RETURN), [])

    def test_apostrophe_in_comment_flagged(self):
        self.assertEqual(spans_text("a.ts", TS_APOSTROPHE), ["// don't 使用中文"])

    def test_jsx_text_and_attrs_not_flagged(self):
        self.assertEqual(spans_text("a.tsx", TS_JSX), [])

    def test_jsx_brace_comment_flagged(self):
        self.assertEqual(spans_text("a.tsx", TS_JSX_COMMENT),
                         ["/* 中文JSX注释 */"])

    def test_regex_flags_then_comment(self):
        self.assertEqual(spans_text("a.ts", TS_REGEX_FLAGS), ["// 中文flags后注释"])

    def test_unterminated_string_bails_without_crash(self):
        self.assertEqual(spans_text("a.ts", 'const s = "abc'), [])

    def test_comment_spans_dispatch_by_extension(self):
        self.assertTrue(comment_spans("a.mjs", TS_LINE))
        self.assertTrue(comment_spans("a.jsx", TS_LINE))
        self.assertEqual(comment_spans("a.md", TS_LINE), [])


class DartLexerTest(unittest.TestCase):
    def test_doc_comment_flagged(self):
        self.assertEqual(spans_text("a.dart", DART_DOC), ["/// 中文文档注释"])

    def test_string_and_raw_and_triple_not_flagged(self):
        for src in (DART_STR, DART_RAW, DART_TRIPLE):
            self.assertEqual(spans_text("a.dart", src), [])

    def test_nested_block_comment_flagged_as_one_span(self):
        self.assertEqual(len(spans_text("a.dart", DART_NESTED_BLOCK)), 1)

    def test_interpolation_string_not_flagged(self):
        self.assertEqual(spans_text("a.dart", DART_INTERP), [])

    def test_comment_inside_interpolation_flagged(self):
        self.assertEqual(spans_text("a.dart", DART_INTERP_COMMENT),
                         ["/* 中文插值注释 */"])


class JavaLexerTest(unittest.TestCase):
    def test_line_comment_flagged_string_not(self):
        self.assertEqual(spans_text("A.java", JAVA_LINE), ["// 中文注释"])
        self.assertEqual(spans_text("A.java", JAVA_STR), [])

    def test_text_block_content_not_flagged(self):
        self.assertEqual(spans_text("A.java", JAVA_TEXTBLOCK), [])

    def test_char_quote_does_not_break_pairing(self):
        self.assertEqual(spans_text("A.java", JAVA_CHAR), [])


class CsLexerTest(unittest.TestCase):
    def test_line_comment_flagged(self):
        self.assertEqual(spans_text("A.cs", CS_LINE), ["// 中文注释"])

    def test_verbatim_strings_not_flagged(self):
        self.assertEqual(spans_text("A.cs", CS_VERBATIM), [])
        self.assertEqual(spans_text("A.cs", CS_VERBATIM_QUOTES), [])

    def test_interpolation_string_not_flagged(self):
        self.assertEqual(spans_text("A.cs", CS_INTERP), [])
        self.assertEqual(spans_text("A.cs", CS_BRACE_ESCAPE), [])

    def test_comment_inside_interpolation_flagged(self):
        self.assertEqual(spans_text("A.cs", CS_INTERP_COMMENT),
                         ["/* 中文插值注释 */"])

    def test_raw_string_not_flagged(self):
        self.assertEqual(spans_text("A.cs", CS_RAW), [])


class RegressionTest(unittest.TestCase):
    def test_go(self):
        self.assertEqual(spans_text("a.go", GO_LINE), ["// 中文注释"])
        self.assertEqual(spans_text("a.go", GO_RAW), [])

    def test_python_docstring_flagged(self):
        got = spans_text("a.py", PY_DOC)
        self.assertEqual(len(got), 1)
        self.assertIn("中文docstring", got[0])

    def test_cpp_raw_string_vs_comment(self):
        self.assertEqual(spans_text("a.cpp", CPP_RAW), ["// 中文注释"])

    def test_lua(self):
        self.assertEqual(spans_text("a.lua", LUA_BLOCK),
                         ["--[[ 中文块注释 ]]"])


if __name__ == "__main__":
    unittest.main()
