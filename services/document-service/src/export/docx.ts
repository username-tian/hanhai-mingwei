/**
 * Word export. Two producers share one toolbox:
 *  - `buildDocxFromPages`: a rendered page document becomes native paragraphs,
 *    heading levels, lists, tables and pictures. Word re-flows the text itself,
 *    so structure and emphasis are carried over, never pixel positions.
 *  - `buildDocxFromMessages`: a conversation export, one block per message, the
 *    reasoning in a separate shaded block of its own.
 * Every timestamp written is a real one: file properties hold the generation
 * time, message times come from the messages, nothing is hard-coded.
 */
import {
  AlignmentType, BorderStyle, Document, Footer, Header, HeadingLevel, ImageRun, LevelFormat, Packer, PageNumber, PageOrientation,
  Paragraph, ShadingType, Table, TableCell, TableRow, TextRun, WidthType,
} from 'docx';
import { badRequest, unprocessable } from '../errors.js';
import type { PageBlocks, RunInfo } from '../inpage/blocks.js';
import { parseDataImage } from '../document/images.js';
import { parseMarkdown, type MdInline } from './markdown.js';

const FONT = 'Microsoft YaHei';
const ACCENT = '1E3A8A';
const MUTED = '595959';
/** A4 in twips: 210mm by 297mm as the portrait page has them. */
const PAGE_WIDTH_TWIPS = 11906;
const PAGE_HEIGHT_TWIPS = 16838;
const PAGE_MARGIN_TWIPS = 1440;
/** CSS px → half-points, rounded to whole points. */
const halfPoints = (sizePx: number): number => Math.max(12, Math.round(sizePx * 0.75) * 2);

type Flow = Paragraph | Table;

interface RunStyle {
  color?: string;
  bold?: boolean;
  sizePx?: number;
}

const toRuns = (runs: RunInfo[], style: RunStyle = {}): TextRun[] =>
  runs
    .filter((run) => run.text.trim().length > 0)
    .map(
      (run) =>
        new TextRun({
          text: run.text,
          bold: style.bold ?? run.bold,
          italics: run.italic,
          color: style.color ?? run.color,
          size: halfPoints(style.sizePx ?? run.sizePx),
          font: FONT,
        }),
    );

const mdRuns = (runs: MdInline[], style: { color?: string; sizePx: number } = { sizePx: 16 }): TextRun[] =>
  runs.map(
    (run) =>
      new TextRun({
        text: run.text,
        bold: run.bold,
        italics: run.italic,
        strike: run.strike,
        color: style.color ?? (run.code ? '9C2A2A' : '000000'),
        size: halfPoints(style.sizePx),
        font: run.code ? 'Consolas' : FONT,
        shading: run.code ? { type: ShadingType.CLEAR, color: 'auto', fill: 'F3F4F6' } : undefined,
      }),
  );

const SIDE_BORDER = { style: BorderStyle.SINGLE, size: 4, color: 'BFBFBF' } as const;
const CELL_BORDERS = { top: SIDE_BORDER, bottom: SIDE_BORDER, left: SIDE_BORDER, right: SIDE_BORDER };
const NO_BORDER = { style: BorderStyle.NONE, size: 0, color: 'FFFFFF' } as const;

interface Cell {
  runs: RunInfo[];
  shaded: boolean;
}

function tableOf(head: RunInfo[][][], rows: Cell[][], columns: number, headFill: string): Table {
  const cellOf = (runs: RunInfo[], fill: string, head: boolean): TableCell =>
    new TableCell({
      borders: CELL_BORDERS,
      shading: { type: ShadingType.CLEAR, color: 'auto', fill },
      margins: { top: 80, bottom: 80, left: 120, right: 120 },
      children: [new Paragraph({ spacing: { line: 276 }, children: toRuns(runs, { sizePx: 18, ...(head ? { bold: true, color: 'FFFFFF' } : {}) }) })],
    });
  const fit = (count: number): number => Math.max(count, 0);
  const headRows = head.map(
    (cells) =>
      new TableRow({
        tableHeader: true,
        children: Array.from({ length: columns }, (_, i) => cellOf(cells[i] ?? [], headFill, true)),
      }),
  );
  const bodyRows = rows.map(
    (cells) =>
      new TableRow({
        cantSplit: true,
        children: Array.from({ length: fit(columns) }, (_, i) => cellOf(cells[i]?.runs ?? [], cells[i]?.shaded ? 'F3F6FB' : 'FFFFFF', false)),
      }),
  );
  return new Table({ width: { size: 100, type: WidthType.PERCENTAGE }, rows: [...headRows, ...bodyRows] });
}

function imageOf(src: string, width: number, height: number, caption: string, pageBreak = false): Flow[] {
  const image = parseDataImage(src);
  if (!image) return [];
  const type = image.extension === 'jpg' ? 'jpg' : image.extension === 'gif' ? 'gif' : image.extension === 'bmp' ? 'bmp' : 'png';
  const shown = Math.min(600, width || 600);
  const ratio = width > 0 ? (height || width) / width : 1;
  const out: Flow[] = [
    new Paragraph({
      pageBreakBefore: pageBreak,
      alignment: AlignmentType.CENTER,
      spacing: { before: 120, after: caption ? 60 : 160 },
      children: [new ImageRun({ type, data: Buffer.from(image.base64, 'base64'), transformation: { width: shown, height: Math.max(1, Math.round(shown * ratio)) } })],
    }),
  ];
  if (caption) {
    out.push(new Paragraph({ alignment: AlignmentType.CENTER, spacing: { after: 160 }, children: [new TextRun({ text: caption, color: MUTED, size: 21, font: FONT })] }));
  }
  return out;
}

/** One block of a page → Word elements. `pageBreak` makes the first paragraph open a new Word page. */
function elementsOfBlock(block: PageBlocks['blocks'][number], ctx: { slide: boolean; accent: string }, options: { pageBreak?: boolean } = {}): Flow[] {
  const pageBreak = options.pageBreak === true;
  switch (block.type) {
    case 'heading': {
      const sizePx = ctx.slide ? [28, 22, 18][block.level - 1] : [26, 21, 18][block.level - 1] ?? 20;
      return [
        new Paragraph({
          heading: [HeadingLevel.HEADING_1, HeadingLevel.HEADING_2, HeadingLevel.HEADING_3][block.level - 1],
          pageBreakBefore: pageBreak,
          spacing: { before: 240, after: 120 },
          children: toRuns(block.runs, { bold: true, color: ctx.accent, sizePx }),
        }),
      ];
    }
    case 'paragraph': {
      const callout = block.shade !== null;
      return [
        new Paragraph({
          pageBreakBefore: pageBreak,
          alignment: block.align === 'center' ? AlignmentType.CENTER : block.align === 'right' ? AlignmentType.RIGHT : AlignmentType.LEFT,
          spacing: { line: 360, after: 120, ...(callout ? { before: 160 } : {}) },
          indent: block.indent ? { firstLine: 480 } : undefined,
          shading: callout ? { type: ShadingType.CLEAR, color: 'auto', fill: block.shade ?? 'F3F6FB' } : undefined,
          border: callout ? { left: { style: BorderStyle.SINGLE, size: 18, color: ctx.accent, space: 8 }, top: NO_BORDER, bottom: NO_BORDER, right: NO_BORDER } : undefined,
          children: toRuns(block.runs),
        }),
      ];
    }
    case 'list': {
      const reference = block.ordered ? 'docsvc-numbers' : 'docsvc-bullets';
      return block.items.map(
        (runs, i) =>
          new Paragraph({
            numbering: { reference, level: 0 },
            pageBreakBefore: pageBreak && i === 0,
            spacing: { line: 340, after: i === block.items.length - 1 ? 140 : 60 },
            children: toRuns(runs),
          }),
      );
    }
    case 'table': {
      const columns = Math.max(1, ...block.head.map((cells) => cells.length), ...block.rows.map((cells) => cells.length));
      // A table cannot carry the break itself: an empty paragraph in front opens the page.
      const lead: Flow[] = pageBreak ? [new Paragraph({ pageBreakBefore: true, spacing: { after: 0 }, children: [] })] : [];
      return [...lead, tableOf(block.head, block.rows, columns, ctx.accent), new Paragraph({ spacing: { after: 120 }, children: [] })];
    }
    case 'image':
      return imageOf(block.src, block.width, block.height, block.caption, pageBreak);
    default:
      return [];
  }
}

function coverElements(title: string, lines: string[], accent: string): Flow[] {
  const out: Flow[] = [
    new Paragraph({ alignment: AlignmentType.CENTER, spacing: { before: 4200 }, children: [new TextRun({ text: title, bold: true, size: 44, font: FONT, color: accent })] }),
  ];
  for (const line of lines.filter(Boolean)) {
    out.push(new Paragraph({ alignment: AlignmentType.CENTER, spacing: { before: 200 }, children: [new TextRun({ text: line, color: MUTED, size: 26, font: FONT })] }));
  }
  return out;
}

function tocElements(title: string, entries: string[]): Flow[] {
  return [
    new Paragraph({ alignment: AlignmentType.CENTER, spacing: { before: 240, after: 320 }, children: [new TextRun({ text: title, bold: true, size: 36, font: FONT })] }),
    ...entries.map((entry, i) =>
      new Paragraph({
        spacing: { after: 80 },
        indent: { left: 360, hanging: 360 },
        children: [new TextRun({ text: `${i + 1}. ${entry}`, size: 26, font: FONT, color: '000000' })],
      }),
    ),
  ];
}

const headingStyle = (id: (typeof HeadingLevel)[keyof typeof HeadingLevel], sizePt: number, level: number, accent: string) => ({
  id,
  name: id,
  basedOn: 'Normal',
  next: 'Normal',
  quickFormat: true,
  run: { font: FONT, size: sizePt * 2, bold: true, color: accent },
  paragraph: { spacing: { before: 240, after: 120 }, outlineLevel: level },
});

const NUMBERING = {
  config: [
    { reference: 'docsvc-bullets', levels: [{ level: 0, format: LevelFormat.BULLET, text: '\u2022', alignment: AlignmentType.LEFT, style: { paragraph: { indent: { left: 720, hanging: 360 } } } }] },
    { reference: 'docsvc-numbers', levels: [{ level: 0, format: LevelFormat.DECIMAL, text: '%1.', alignment: AlignmentType.LEFT, style: { paragraph: { indent: { left: 720, hanging: 360 } } } }] },
  ],
};

/** The page a Word file is written for. A landscape page is given to the library by its portrait sides and the orientation, and it writes the long side as the width, as Word itself does. */
function runningSection(title: string, firstPageBare: boolean, turned: boolean) {
  const empty = new Paragraph({ children: [] });
  const size = { width: PAGE_WIDTH_TWIPS, height: PAGE_HEIGHT_TWIPS, ...(turned ? { orientation: PageOrientation.LANDSCAPE } : {}) };
  return {
    properties: {
      titlePage: firstPageBare,
      page: { size, margin: { top: PAGE_MARGIN_TWIPS, right: PAGE_MARGIN_TWIPS, bottom: PAGE_MARGIN_TWIPS, left: PAGE_MARGIN_TWIPS } },
    },
    headers: {
      default: new Header({
        children: [new Paragraph({ alignment: AlignmentType.RIGHT, border: { bottom: { style: BorderStyle.SINGLE, size: 4, color: 'D9D9D9', space: 4 } }, children: [new TextRun({ text: title, color: '808080', size: 18, font: FONT })] })],
      }),
      ...(firstPageBare ? { first: new Header({ children: [empty] }) } : {}),
    },
    footers: {
      default: new Footer({
        children: [
          new Paragraph({
            alignment: AlignmentType.CENTER,
            children: [
              new TextRun({ children: ['第 ', PageNumber.CURRENT, ' 页 · 共 ', PageNumber.TOTAL_PAGES, ' 页'], font: FONT, size: 18, color: '808080' }),
            ],
          }),
        ],
      }),
      ...(firstPageBare ? { first: new Footer({ children: [new Paragraph({ children: [] })] }) } : {}),
    },
  };
}

/** Word file for a page document. Slides start on a new page each; documents flow and let Word paginate. */
export async function buildDocxFromPages(pages: PageBlocks[], options: { title: string; kind: 'slides' | 'document'; accent: string; landscape?: boolean }): Promise<Uint8Array> {
  const accent = options.accent.replace(/^#/, '').toUpperCase() || ACCENT;
  const ctx = { slide: options.kind === 'slides', accent };
  const children: Flow[] = [];
  let breakBefore = false;

  for (const page of pages) {
    if (page.cover) {
      const cover = page.blocks.find((block) => block.type === 'cover');
      children.push(...coverElements(cover?.type === 'cover' ? cover.title : page.title, cover?.type === 'cover' ? cover.lines : [], accent));
      breakBefore = true;
      continue;
    }
    if (page.layout === 'toc') {
      const toc = page.blocks.find((block) => block.type === 'toc');
      children.push(...tocElements(toc?.type === 'toc' ? toc.title : '目录', toc?.type === 'toc' ? toc.entries : []));
      breakBefore = true;
      continue;
    }
    let pageStarted = false;
    for (const block of page.blocks) {
      const first = children.length;
      // Every slide opens a new Word page; in a document only what follows the cover or the contents does.
      const opensPage = !pageStarted && (breakBefore || ctx.slide) && children.length > 0;
      children.push(...elementsOfBlock(block, ctx, { pageBreak: opensPage }));
      if (children.length > first) {
        pageStarted = true;
        breakBefore = false;
      }
    }
  }

  const firstIsCover = pages[0]?.cover === true;
  const doc = new Document({
    creator: 'document-service',
    title: options.title,
    description: '',
    lastModifiedBy: 'document-service',
    styles: {
      default: { document: { run: { font: FONT, size: 24, color: '000000' } } },
      paragraphStyles: [
        headingStyle(HeadingLevel.HEADING_1, ctx.slide ? 20 : 18, 0, accent),
        headingStyle(HeadingLevel.HEADING_2, 16, 1, accent),
        headingStyle(HeadingLevel.HEADING_3, 14, 2, accent),
      ],
    },
    numbering: NUMBERING,
    sections: [{ ...runningSection(options.title, firstIsCover, options.landscape === true && !ctx.slide), children }],
  });
  return new Uint8Array(await Packer.toBuffer(doc));
}

// ---- conversation export ----------------------------------------------------------------

export interface MessageInput {
  role: string;
  author?: string;
  content: string;
  thinking?: string;
  /** Epoch milliseconds/seconds or an ISO string. */
  time?: number | string | null;
}

export interface MessagesInput {
  title: string;
  messages: MessageInput[];
  meta?: Record<string, unknown>;
}

const ROLE_LABEL: Record<string, string> = { user: '用户', assistant: '助手', system: '系统', tool: '工具', human: '用户', ai: '助手', bot: '助手' };
const ROLE_COLOR: Record<string, string> = { user: '1E3A8A', assistant: '0F766E', system: '9A3412', tool: '6B7280' };

const pad = (value: number): string => String(value).padStart(2, '0');

/** Real local time text for a message timestamp; null when the value is missing or unusable. */
export function formatMessageTime(time: number | string | null | undefined): string | null {
  if (time === null || time === undefined || time === '') return null;
  let date: Date;
  if (typeof time === 'number') {
    if (!Number.isFinite(time)) return null;
    // Seconds (common in APIs) rather than milliseconds: anything before 1973 in ms is treated as seconds.
    date = new Date(Math.abs(time) < 1e11 ? time * 1000 : time);
  } else {
    const text = time.trim();
    // A bare number in a string field is an epoch value too.
    if (/^\d+$/.test(text)) return formatMessageTime(Number(text));
    date = new Date(text);
  }
  if (Number.isNaN(date.getTime())) return null;
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

const nowText = (): string => {
  const now = new Date();
  return `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())} ${pad(now.getHours())}:${pad(now.getMinutes())}:${pad(now.getSeconds())}`;
};

interface TextStyle {
  color?: string;
  size: number;
  italics?: boolean;
  bold?: boolean;
  font?: string;
}

/** Text split on line breaks into runs that carry real Word line breaks. */
function textRuns(text: string, style: TextStyle): TextRun[] {
  const { font, ...rest } = style;
  const lines = text.replace(/\r\n?/g, '\n').split('\n');
  const runs: TextRun[] = [];
  lines.forEach((line, i) => {
    if (i > 0) runs.push(new TextRun({ break: 1 }));
    if (line) runs.push(new TextRun({ text: line, font: font ?? FONT, ...rest }));
  });
  return runs;
}

function markdownElements(text: string): Flow[] {
  const out: Flow[] = [];
  for (const block of parseMarkdown(text)) {
    if (block.type === 'paragraph') {
      const runs: TextRun[] = [];
      block.lines.forEach((line, i) => {
        if (i > 0) runs.push(new TextRun({ break: 1 }));
        runs.push(...mdRuns(line));
      });
      if (runs.length) out.push(new Paragraph({ spacing: { line: 340, after: 140 }, children: runs }));
    } else if (block.type === 'heading') {
      out.push(new Paragraph({ heading: [HeadingLevel.HEADING_1, HeadingLevel.HEADING_2, HeadingLevel.HEADING_3][Math.min(3, block.level) - 1], spacing: { before: 200, after: 100 }, children: mdRuns(block.runs, { sizePx: [24, 21, 19][Math.min(3, block.level) - 1] ?? 18 }) }));
    } else if (block.type === 'list') {
      const reference = block.ordered ? 'docsvc-numbers' : 'docsvc-bullets';
      block.items.forEach((item) => out.push(new Paragraph({ numbering: { reference, level: 0 }, spacing: { line: 320, after: 60 }, children: mdRuns(item) })));
      if (out.length) out.push(new Paragraph({ spacing: { after: 80 }, children: [] }));
    } else if (block.type === 'code') {
      out.push(
        new Paragraph({
          shading: { type: ShadingType.CLEAR, color: 'auto', fill: 'F3F4F6' },
          spacing: { before: 80, after: 160, line: 276 },
          children: textRuns(block.text, { size: 18, color: '1F2937', font: 'Consolas' }),
        }),
      );
    } else if (block.type === 'quote') {
      out.push(
        new Paragraph({
          border: { left: { style: BorderStyle.SINGLE, size: 12, color: 'BFBFBF', space: 8 }, top: NO_BORDER, bottom: NO_BORDER, right: NO_BORDER },
          spacing: { after: 140 },
          children: block.lines.flatMap((line, i): TextRun[] => [...(i > 0 ? [new TextRun({ break: 1 })] : []), ...mdRuns(line, { color: MUTED, sizePx: 16 })]),
        }),
      );
    } else if (block.type === 'table') {
      const rows = block.rows.map((cells) => cells.map((runs) => ({ runs: runs.map((run) => ({ text: run.text, bold: !!run.bold, italic: !!run.italic, color: run.code ? '9C2A2A' : '000000', sizePx: 15 })), shaded: false })));
      const head = rows[0] ? [rows[0].map((cell) => cell.runs)] : [];
      const columns = Math.max(1, ...rows.map((cells) => cells.length));
      out.push(tableOf(head, rows.slice(1), columns, '4B5563'), new Paragraph({ spacing: { after: 120 }, children: [] }));
    } else if (block.type === 'rule') {
      out.push(new Paragraph({ thematicBreak: true, spacing: { before: 120, after: 120 } }));
    }
  }
  return out.length ? out : [];
}

/** Upper bound on messages in one export, so one request cannot build an unbounded document. */
export const MAX_MESSAGES = 5000;

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value);

/** Validates the request of `/v1/docx-from-messages`. A message with neither content nor thinking is refused, never dropped. */
export function parseMessagesRequest(body: unknown): MessagesInput {
  if (!isRecord(body)) throw badRequest('INVALID_BODY', 'request body must be a JSON object');
  let title = '';
  if (body.title !== undefined && body.title !== null) {
    if (typeof body.title !== 'string') throw badRequest('INVALID_TITLE', 'title must be a string');
    title = body.title.slice(0, 200);
  }
  if (!Array.isArray(body.messages) || body.messages.length === 0) throw badRequest('INVALID_MESSAGES', 'messages must be a non-empty array');
  if (body.messages.length > MAX_MESSAGES) throw unprocessable('TOO_MANY_MESSAGES', `at most ${MAX_MESSAGES} messages per export`, { max: MAX_MESSAGES });
  const messages: MessageInput[] = body.messages.map((raw, index) => {
    const where = `messages[${index}]`;
    if (!isRecord(raw)) throw badRequest('INVALID_MESSAGE', `${where} must be an object`);
    const content = typeof raw.content === 'string' ? raw.content : '';
    const thinking = typeof raw.thinking === 'string' ? raw.thinking : '';
    if (!content.trim() && !thinking.trim()) throw badRequest('EMPTY_MESSAGE', `${where} has neither content nor thinking`);
    if (raw.author !== undefined && raw.author !== null && typeof raw.author !== 'string') throw badRequest('INVALID_MESSAGE', `${where}.author must be a string`);
    let time: MessageInput['time'] = null;
    if (raw.time !== undefined && raw.time !== null) {
      if (typeof raw.time !== 'number' && typeof raw.time !== 'string') throw badRequest('INVALID_TIME', `${where}.time must be a number or a string`);
      time = raw.time;
    }
    return {
      role: typeof raw.role === 'string' ? raw.role.trim().slice(0, 40) : '',
      author: typeof raw.author === 'string' ? raw.author.trim().slice(0, 80) : undefined,
      content,
      thinking,
      time,
    };
  });
  const meta: Record<string, unknown> = {};
  if (isRecord(body.meta)) {
    for (const [key, value] of Object.entries(body.meta).slice(0, 30)) {
      if (typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean') meta[key.slice(0, 40)] = value;
    }
  }
  return { title, messages, meta };
}

/** Conversation export: title, real metadata, then one block per message. */
export async function buildDocxFromMessages(input: MessagesInput): Promise<Uint8Array> {
  const title = input.title.trim() || '对话记录';
  const children: Flow[] = [new Paragraph({ alignment: AlignmentType.CENTER, spacing: { after: 240 }, children: [new TextRun({ text: title, bold: true, size: 36, font: FONT })] })];

  const metaLines: string[] = [`导出时间：${nowText()}`, `消息条数：${input.messages.length}`];
  for (const [key, value] of Object.entries(input.meta ?? {})) {
    const text = typeof value === 'string' ? value.trim() : typeof value === 'number' || typeof value === 'boolean' ? String(value) : value !== null && value !== undefined ? JSON.stringify(value).slice(0, 200) : '';
    if (text) metaLines.push(`${key}：${text.slice(0, 300)}`);
  }
  for (const line of metaLines) {
    children.push(new Paragraph({ spacing: { after: 40 }, border: { left: { style: BorderStyle.SINGLE, size: 0, color: 'FFFFFF', space: 0 }, top: NO_BORDER, bottom: NO_BORDER, right: NO_BORDER }, children: [new TextRun({ text: line, color: MUTED, size: 20, font: FONT })] }));
  }

  for (const message of input.messages) {
    const role = String(message.role ?? '').trim().toLowerCase();
    const who = String(message.author ?? '').trim() || ROLE_LABEL[role] || role || '消息';
    const color = ROLE_COLOR[role] ?? '6B7280';
    const time = formatMessageTime(message.time);
    const head: TextRun[] = [new TextRun({ text: who, bold: true, color, size: 22, font: FONT })];
    if (time) head.push(new TextRun({ text: `    ${time}`, color: '808080', size: 18, font: FONT }));
    children.push(
      new Paragraph({
        spacing: { before: 280, after: 80 },
        border: { left: { style: BorderStyle.SINGLE, size: 18, color, space: 8 }, top: NO_BORDER, bottom: NO_BORDER, right: NO_BORDER },
        keepNext: true,
        children: head,
      }),
    );
    const thinking = String(message.thinking ?? '').trim();
    if (thinking) {
      // The reasoning is kept apart from the answer, in one visibly separate shaded block.
      children.push(
        new Paragraph({
          shading: { type: ShadingType.CLEAR, color: 'auto', fill: 'F3F4F6' },
          indent: { left: 240 },
          spacing: { after: 140, line: 300 },
          keepLines: true,
          children: [
            new TextRun({ text: '思考过程', bold: true, color: MUTED, size: 18, font: FONT }),
            new TextRun({ break: 1 }),
            ...textRuns(thinking, { size: 20, color: MUTED, italics: true }),
          ],
        }),
      );
    }
    const content = String(message.content ?? '');
    if (content.trim()) children.push(...markdownElements(content));
    else if (!thinking) children.push(new Paragraph({ spacing: { after: 60 }, children: [new TextRun({ text: '（空消息）', color: '9CA3AF', size: 20, font: FONT })] }));
  }

  const doc = new Document({
    creator: 'document-service',
    title,
    lastModifiedBy: 'document-service',
    styles: {
      default: { document: { run: { font: FONT, size: 22, color: '000000' } } },
      paragraphStyles: [headingStyle(HeadingLevel.HEADING_1, 16, 0, '1F2937'), headingStyle(HeadingLevel.HEADING_2, 14, 1, '1F2937'), headingStyle(HeadingLevel.HEADING_3, 12, 2, '1F2937')],
    },
    numbering: NUMBERING,
    sections: [{ ...runningSection(title, false, false), children }],
  });
  return new Uint8Array(await Packer.toBuffer(doc));
}