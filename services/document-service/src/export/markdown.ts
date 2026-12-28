/**
 * A small Markdown reader for chat messages: enough to turn what a chat model
 * writes (headings, emphasis, lists, code, pipe tables) into native Word
 * structure. It never interprets HTML: tags in a message stay visible as text.
 */

export interface MdInline {
  text: string;
  bold?: boolean;
  italic?: boolean;
  strike?: boolean;
  code?: boolean;
}

export type MdBlock =
  | { type: 'paragraph'; lines: MdInline[][] }
  | { type: 'heading'; level: number; runs: MdInline[] }
  | { type: 'list'; ordered: boolean; items: MdInline[][] }
  | { type: 'code'; text: string }
  | { type: 'quote'; lines: MdInline[][] }
  | { type: 'table'; rows: MdInline[][][] }
  | { type: 'rule' };

const INLINE = /(`[^`\n]+`)|(\*\*[^*\n]+\*\*)|(__[^_\n]+__)|(\*[^*\s][^*\n]*\*)|(~~[^~\n]+~~)|(!?\[([^\]\n]*)\]\([^)\n]*\))/g;

export function inlineMarkdown(text: string): MdInline[] {
  const out: MdInline[] = [];
  let last = 0;
  for (const match of text.matchAll(INLINE)) {
    const at = match.index ?? 0;
    if (at > last) out.push({ text: text.slice(last, at) });
    const token = match[0];
    if (match[1]) out.push({ text: token.slice(1, -1), code: true });
    else if (match[2] || match[3]) out.push({ text: token.slice(2, -2), bold: true });
    else if (match[4]) out.push({ text: token.slice(1, -1), italic: true });
    else if (match[5]) out.push({ text: token.slice(2, -2), strike: true });
    else out.push({ text: match[7] ?? '' });
    last = at + token.length;
  }
  if (last < text.length) out.push({ text: text.slice(last) });
  return out;
}

const HEADING = /^(#{1,6})\s+(.*?)\s*#*\s*$/;
const RULE = /^\s*(?:-{3,}|\*{3,}|_{3,})\s*$/;
const BULLET = /^\s*[-*+•]\s+(.*)$/;
const NUMBERED = /^\s*\d+[.)]\s+(.*)$/;
const QUOTE = /^\s*>\s?(.*)$/;
const TABLE_SEPARATOR = /^\s*\|?\s*:?-{2,}[-|\s:]*$/;
const hasPipe = (line: string): boolean => /\|/.test(line);

const cells = (line: string): MdInline[][] => {
  const trimmed = line.trim().replace(/^\|/, '').replace(/\|$/, '');
  return trimmed.split('|').map((cell) => inlineMarkdown(cell.trim()));
};

/** Splits a message into blocks. Consecutive text lines form one paragraph joined by line breaks, as chat windows show them. */
export function parseMarkdown(text: string): MdBlock[] {
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const blocks: MdBlock[] = [];
  let paragraph: MdInline[][] = [];
  let quote: MdInline[][] = [];
  let list: { ordered: boolean; items: MdInline[][] } | null = null;

  const flush = (): void => {
    if (paragraph.length) blocks.push({ type: 'paragraph', lines: paragraph });
    if (quote.length) blocks.push({ type: 'quote', lines: quote });
    if (list) blocks.push({ type: 'list', ordered: list.ordered, items: list.items });
    paragraph = [];
    quote = [];
    list = null;
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? '';
    const heading = HEADING.exec(line);
    const bullet = BULLET.exec(line);
    const numbered = NUMBERED.exec(line);
    const quoted = QUOTE.exec(line);
    const nextIsSeparator = i + 1 < lines.length && hasPipe(line) && TABLE_SEPARATOR.test(lines[i + 1] ?? '');

    if (nextIsSeparator) {
      flush();
      const rows: MdInline[][][] = [cells(line)];
      i += 1;
      while (i + 1 < lines.length && hasPipe(lines[i + 1] ?? '')) {
        i += 1;
        rows.push(cells(lines[i] ?? ''));
      }
      blocks.push({ type: 'table', rows });
      continue;
    }
    if (heading) {
      flush();
      blocks.push({ type: 'heading', level: heading[1]?.length ?? 1, runs: inlineMarkdown(heading[2] ?? '') });
      continue;
    }
    if (RULE.test(line) && !paragraph.length && !quote.length) {
      flush();
      blocks.push({ type: 'rule' });
      continue;
    }
    if (line.trim().startsWith('```')) {
      flush();
      const code: string[] = [];
      i += 1;
      while (i < lines.length && !(lines[i] ?? '').trim().startsWith('```')) {
        code.push(lines[i] ?? '');
        i += 1;
      }
      blocks.push({ type: 'code', text: code.join('\n') });
      continue;
    }
    if (bullet || numbered) {
      if (list && list.ordered !== !!numbered) flush();
      if (!list) list = { ordered: !!numbered, items: [] };
      list.items.push(inlineMarkdown((bullet ?? numbered)?.[1] ?? ''));
      continue;
    }
    if (quoted) {
      if (!quote.length) flush();
      quote.push(inlineMarkdown(quoted[1] ?? ''));
      continue;
    }
    if (!line.trim()) {
      flush();
      continue;
    }
    if (!paragraph.length) flush();
    paragraph.push(inlineMarkdown(line));
  }
  flush();
  return blocks;
}
