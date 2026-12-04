import React from 'react';
import { Typography } from 'antd';

/**
 * MarkdownText -- a controlled Markdown-subset renderer (zero deps, zero HTML injection surface).
 *
 * Background (the #50 system-announcement review): announcement contentMd promises Markdown,
 * but consumers previously only did pre-wrap plain-text display, with `**bold**` and similar
 * syntax leaking verbatim. Pulling in react-markdown would mean adding the whole
 * unified/remark ESM ecosystem to jest transformIgnorePatterns package by package (brittle),
 * so a controlled subset is hand-written: React elements rendered directly (naturally
 * escaped), raw HTML unsupported (shown as plain text, no XSS surface).
 *
 * Supported syntax (block level):
 * - `# / ## / ###` headings (in the modal context scaled to Title level 4/5 and a bold paragraph)
 * - unordered lists starting with `- ` or `* ` (consecutive lines grouped)
 * - ordered lists of the `1. ` form (consecutive lines grouped, numbers shown as written)
 * - blank lines split paragraphs; intra-paragraph line breaks preserved
 * Supported inline syntax:
 * - `**bold**`, `*italic*` (** matched first to avoid being swallowed), `` `inline code` ``
 * - `[text](http(s)://...)` links -- http/https only, everything else as plain text; new window +
 *   rel="noopener noreferrer"
 * Unsupported (shown literally): nested structures, code blocks, escape sequences, raw HTML, tables, images.
 */

const { Text, Title, Paragraph } = Typography;

/** Inline node: the React key is derived by the render layer from the index (parsing is stateless) */
export type InlineNode =
  | { kind: 'text'; value: string }
  | { kind: 'bold'; children: InlineNode[] }
  | { kind: 'italic'; children: InlineNode[] }
  | { kind: 'code'; value: string }
  | { kind: 'link'; label: string; url: string };

export type Block =
  | { kind: 'heading'; level: 1 | 2 | 3; children: InlineNode[] }
  | { kind: 'paragraph'; children: InlineNode[] }
  | { kind: 'list'; ordered: boolean; items: InlineNode[][] };

const LINK_PROTOCOL = /^https?:\/\//i;

/** Parses [label](url); the url accepts only http/https (guards against javascript: and similar injection) */
function matchLink(
  text: string,
  start: number,
): { label: string; url: string; end: number } | null {
  if (text[start] !== '[') return null;
  const closeBracket = text.indexOf('](', start + 1);
  if (closeBracket < 0) return null;
  const openParen = closeBracket + 1;
  const closeParen = text.indexOf(')', openParen + 1);
  if (closeParen < 0) return null;
  const url = text.slice(openParen + 1, closeParen).trim();
  const label = text.slice(start + 1, closeBracket);
  if (!label || !url || !LINK_PROTOCOL.test(url)) return null;
  return { label, url, end: closeParen + 1 };
}

/** Inline parsing: bold/italic/inline code/links; remaining characters accumulate into text nodes */
export function parseInline(text: string): InlineNode[] {
  const nodes: InlineNode[] = [];
  let plain = '';
  const flush = () => {
    if (plain) {
      nodes.push({ kind: 'text', value: plain });
      plain = '';
    }
  };
  let i = 0;
  while (i < text.length) {
    // inline code: backticks pair up (no further syntax parsed inside)
    if (text[i] === '`') {
      const close = text.indexOf('`', i + 1);
      if (close > i + 1) {
        flush();
        nodes.push({ kind: 'code', value: text.slice(i + 1, close) });
        i = close + 1;
        continue;
      }
    }
    // links are decided before bold/italic ([ and * do not conflict, but the position check must precede the wildcard match)
    if (text[i] === '[') {
      const link = matchLink(text, i);
      if (link) {
        flush();
        nodes.push({ kind: 'link', label: link.label, url: link.url });
        i = link.end;
        continue;
      }
    }
    if (text.startsWith('**', i)) {
      const close = text.indexOf('**', i + 2);
      if (close > i + 2) {
        flush();
        nodes.push({ kind: 'bold', children: parseInline(text.slice(i + 2, close)) });
        i = close + 2;
        continue;
      }
    }
    if (text[i] === '*') {
      const close = text.indexOf('*', i + 1);
      if (close > i + 1) {
        flush();
        nodes.push({ kind: 'italic', children: parseInline(text.slice(i + 1, close)) });
        i = close + 1;
        continue;
      }
    }
    plain += text[i];
    i += 1;
  }
  flush();
  return nodes;
}

const HEADING_RE = /^(#{1,3})\s+(.*)$/;
const UL_RE = /^[-*]\s+(.*)$/;
const OL_RE = /^(\d+)[.、]\s+(.*)$/;

/** Block parsing: headings/lists (consecutive lines grouped)/blank-line paragraph splits; intra-paragraph line breaks are kept as separate lines */
export function parseBlocks(source: string): Block[] {
  const blocks: Block[] = [];
  const lines = source.replace(/\r\n?/g, '\n').split('\n');
  let paragraph: string[] = [];
  let list: { ordered: boolean; items: InlineNode[][] } | null = null;

  const flushParagraph = () => {
    if (paragraph.length) {
      blocks.push({ kind: 'paragraph', children: parseInline(paragraph.join('\n')) });
      paragraph = [];
    }
  };
  const flushList = () => {
    if (list) {
      blocks.push({ kind: 'list', ordered: list.ordered, items: list.items });
      list = null;
    }
  };

  for (const raw of lines) {
    const line = raw.trimEnd();
    const heading = HEADING_RE.exec(line);
    if (heading) {
      flushParagraph();
      flushList();
      const level = heading[1].length as 1 | 2 | 3;
      blocks.push({ kind: 'heading', level, children: parseInline(heading[2].trim()) });
      continue;
    }
    if (!line.trim()) {
      flushParagraph();
      flushList();
      continue;
    }
    const ul = UL_RE.exec(line);
    if (ul) {
      flushParagraph();
      if (!list || list.ordered) {
        flushList();
        list = { ordered: false, items: [] };
      }
      list.items.push(parseInline(ul[1].trim()));
      continue;
    }
    const ol = OL_RE.exec(line);
    if (ol) {
      flushParagraph();
      if (!list || !list.ordered) {
        flushList();
        list = { ordered: true, items: [] };
      }
      list.items.push(parseInline(ol[2].trim()));
      continue;
    }
    // a plain text line: closes an unclosed list and starts a paragraph
    flushList();
    paragraph.push(line);
  }
  flushParagraph();
  flushList();
  return blocks;
}

/** Inline node -> React element (key derived from position; text escaped by React, no injection surface) */
export function renderInline(nodes: InlineNode[]): React.ReactNode[] {
  return nodes.map((node, idx) => {
    switch (node.kind) {
      case 'bold':
        return <strong key={idx}>{renderInline(node.children)}</strong>;
      case 'italic':
        return <em key={idx}>{renderInline(node.children)}</em>;
      case 'code':
        return (
          <Text key={idx} code>
            {node.value}
          </Text>
        );
      case 'link':
        // a native anchor: the antd Text link form renders very differently across versions; the native form is directly controllable
        return (
          <a
            key={idx}
            href={node.url}
            target="_blank"
            rel="noopener noreferrer"
            style={{ color: 'var(--brand-2)' }}
          >
            {node.label}
          </a>
        );
      default:
        return <React.Fragment key={idx}>{node.value}</React.Fragment>;
    }
  });
}

export type MarkdownTextProps = {
  source: string;
  /** Container className (passed through to the outermost div) */
  className?: string;
};

/** Render entry: block structure -> Typography elements; nothing rendered when source is empty */
export function MarkdownText({ source, className }: MarkdownTextProps) {
  if (!source || !source.trim()) return null;
  const blocks = parseBlocks(source);
  return (
    <div className={className} data-testid="markdown-text">
      {blocks.map((block, idx) => {
        switch (block.kind) {
          case 'heading':
            // modal-context scaling: # -> Title 4, ## -> Title 5, ### -> bold text
            if (block.level === 1) {
              return (
                <Title key={idx} level={4} style={{ marginTop: 0 }}>
                  {renderInline(block.children)}
                </Title>
              );
            }
            if (block.level === 2) {
              return (
                <Title key={idx} level={5} style={{ marginTop: 0 }}>
                  {renderInline(block.children)}
                </Title>
              );
            }
            return (
              <Paragraph key={idx} style={{ marginBottom: 4 }}>
                <Text strong>{renderInline(block.children)}</Text>
              </Paragraph>
            );
          case 'list': {
            const ListTag = block.ordered ? 'ol' : 'ul';
            return (
              <ListTag key={idx} style={{ margin: '0 0 8px', paddingLeft: 20 }}>
                {block.items.map((item, itemIdx) => (
                  <li key={itemIdx}>{renderInline(item)}</li>
                ))}
              </ListTag>
            );
          }
          default:
            return (
              <Paragraph key={idx} style={{ whiteSpace: 'pre-wrap', marginBottom: 8 }}>
                {renderInline(block.children)}
              </Paragraph>
            );
        }
      })}
    </div>
  );
}

export default MarkdownText;
