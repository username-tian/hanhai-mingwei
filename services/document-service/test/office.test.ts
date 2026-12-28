/**
 * The file writers, without a browser: PowerPoint (editable and image), Word
 * from a conversation, Markdown reading, the ZIP container and the PDF page
 * count. The documents are read back from their ZIP/XML, the way Office would.
 */
import { readFileSync } from 'node:fs';
import { describe, expect, it, vi } from 'vitest';
import { buildZip, jsonBytes } from '../src/export/zip.js';
import { buildEditablePptx, buildImagePptx } from '../src/export/pptx.js';
import { buildDocxFromMessages, formatMessageTime, parseMessagesRequest } from '../src/export/docx.js';
import { inlineMarkdown, parseMarkdown } from '../src/export/markdown.js';
import { ServiceError } from '../src/errors.js';
import { countPdfPages } from '../src/render/pdf.js';
import { officeDefect } from '../src/render/filecheck.js';
import { DEFAULT_DPI, MAX_DPI, MAX_PAGES, MIN_DPI, pageFile, parseRenderRequest, type RenderRequest } from '../src/render/contract.js';
import type { DrawItem, TextItem } from '../src/inpage/extract.js';
import { SERVICE_VERSION } from '../src/version.js';
import { decodeXml, docxParagraphs, readZip, slideFiles, slideSize, slideTexts, textBoxes, xmlText, type ZipEntries } from './helpers.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const EMU_PER_PX = 914400 / 96;
const pack = (png: Uint8Array): string => `data:image/png;base64,${Buffer.from(png).toString('base64')}`;
const expectError = (work: () => unknown, status: number, code: string): ServiceError => {
  try {
    work();
  } catch (err) {
    expect(err).toBeInstanceOf(ServiceError);
    const failure = err as ServiceError;
    expect(failure.status).toBe(status);
    expect(failure.code).toBe(code);
    return failure;
  }
  throw new Error(`expected ${code}, but the call succeeded`);
};

const text = (overrides: Partial<TextItem> = {}): TextItem => ({
  type: 'text', x: 100, y: 50, w: 300, h: 40, lines: 1, align: 'left', lineHeightMultiple: 1.5,
  runs: [{ text: '季度工作回顾', bold: true, italic: false, underline: false, strike: false, color: '1E3A8A', fontSizePx: 38, fontFamily: 'Microsoft YaHei' }],
  ...overrides,
});
const shape = (overrides: Partial<Extract<DrawItem, { type: 'shape' }>> = {}): DrawItem => ({ type: 'shape', x: 0, y: 0, w: 1280, h: 720, fill: 'FFFFFF', radius: 0, ...overrides });
const image: DrawItem = { type: 'image', x: 10, y: 10, w: 200, h: 100, src: PNG, alt: '图' };

describe('editable PowerPoint', () => {
  it('writes one slide per page, in order, and keeps a slide for an empty page', async () => {
    const zip = readZip(await buildEditablePptx([[shape()], [], [shape(), text()]], 'slides', '标题'));
    expect(slideFiles(zip)).toEqual(['ppt/slides/slide1.xml', 'ppt/slides/slide2.xml', 'ppt/slides/slide3.xml']);
    expect(slideTexts(xmlText(zip['ppt/slides/slide3.xml'] ?? new Uint8Array()))).toEqual(['季度工作回顾']);
    expect(slideSize(zip)).toEqual({ cx: 12192000, cy: 6858000 });
    expect(xmlText(zip['docProps/core.xml'] ?? new Uint8Array())).toContain('<dc:title>标题</dc:title>');
  });

  it('carries every run with its formatting, and a line break as the end of a paragraph', async () => {
    const base = { bold: true, italic: false, underline: false, strike: false, color: '1F2937', fontSizePx: 24, fontFamily: 'Microsoft YaHei' };
    const item = text({
      lines: 2,
      runs: [{ ...base, text: '第一段' }, { ...base, br: true }, { ...base, text: 'second', bold: false, italic: true, underline: true, strike: true, color: '2563EB', fontSizePx: 20 }],
    });
    const slide = xmlText(readZip(await buildEditablePptx([[item]], 'slides', ''))['ppt/slides/slide1.xml'] ?? new Uint8Array());
    expect(slideTexts(slide)).toEqual(['第一段', 'second']);
    const paragraphs = [...slide.matchAll(/<a:p>[\s\S]*?<\/a:p>/g)].map((match) => match[0] ?? '');
    // One paragraph per browser line: a valid paragraph holds its properties once, at the start.
    expect(paragraphs).toHaveLength(2);
    for (const paragraph of paragraphs) expect(paragraph.match(/<a:pPr/g)).toHaveLength(1);
    expect(paragraphs[0]).toMatch(/<a:rPr[^>]*b="1"/);
    expect(paragraphs[1]).toMatch(/<a:rPr[^>]*i="1"[^>]*strike="sngStrike"/);
    expect(paragraphs[1]).toMatch(/<a:rPr[^>]*u="sng"/);
    expect(paragraphs[1]).toContain('<a:srgbClr val="2563EB"/>');
    expect(paragraphs[1]).toMatch(/sz="1500"/);
    // Positions are the browser's, in English Metric Units.
    expect(slide).toContain(`<a:off x="${Math.round(100 * EMU_PER_PX)}" y="${Math.round(50 * EMU_PER_PX)}"/>`);
  });

  it('a line break that opens the text and one in the middle of a run are both kept', async () => {
    const base = { bold: false, italic: false, underline: false, strike: false, color: '000000', fontSizePx: 24, fontFamily: 'Microsoft YaHei' };
    const slide = xmlText(readZip(await buildEditablePptx([[text({ lines: 2, runs: [{ ...base, br: true }, { ...base, text: '上' }, { ...base, br: true }, { ...base, text: '下\n再一行' }] })]], 'slides', ''))['ppt/slides/slide1.xml'] ?? new Uint8Array());
    // An empty first line, then one paragraph per browser line.
    const paragraphs = [...slide.matchAll(/<a:p>[\s\S]*?<\/a:p>/g)].map((match) => slideTexts(match[0] ?? '').join(''));
    expect(paragraphs).toEqual(['', '上', '下', '再一行']);
    expect(slide).not.toMatch(/<\/a:r>(<a:pPr[^/])*<a:pPr/);
  });

  it('gives multi-line text an exact line pitch and single-line text a wide box that cannot wrap', async () => {
    const zip = readZip(await buildEditablePptx([[text({ lines: 3, y: 10 })], [text({ lines: 1, y: 400 })]], 'slides', ''));
    const multi = xmlText(zip['ppt/slides/slide1.xml'] ?? new Uint8Array());
    const single = xmlText(zip['ppt/slides/slide2.xml'] ?? new Uint8Array());
    // 38 px at a 1.5 multiple is 42.75 pt, written in hundredths of a point.
    expect(multi).toMatch(/<a:lnSpc><a:spcPts val="4280"\/><\/a:lnSpc>/);
    expect(multi).toContain('<a:bodyPr wrap="square"');
    expect(multi).not.toContain('<a:normAutofit');
    expect(single).toContain('<a:bodyPr wrap="none"');
    expect(single).not.toContain('lnSpc');
    // The box is widened by 0.6 in (548640 EMU) so another font cannot force a wrap.
    const box = textBoxes(single)[0];
    expect(box?.cx).toBe(Math.round((300 / 96 + 0.6) * 914400));
  });

  it('never writes a text box that runs past the slide', async () => {
    const pages: DrawItem[][] = [
      [shape(), text({ x: 1100, w: 200, align: 'left' })],
      [shape(), text({ x: 1100, w: 200, align: 'right' })],
      [shape(), text({ x: 500, w: 600, align: 'center' })],
      [shape(), text({ x: 1270, w: 10, align: 'center' })],
    ];
    const zip = readZip(await buildEditablePptx(pages, 'slides', ''));
    const size = slideSize(zip);
    for (const file of slideFiles(zip)) {
      for (const box of textBoxes(xmlText(zip[file] ?? new Uint8Array()))) {
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.cx).toBeLessThanOrEqual(size.cx);
        expect(box.y + box.cy).toBeLessThanOrEqual(size.cy);
      }
    }
  });

  it('draws borders side by side, so a one-sided accent bar stays one-sided', async () => {
    // What the browser reports for a card with only a left border: the fill and one thin bar.
    const leftOnly = [shape({ x: 72, y: 300, w: 400, h: 80, fill: 'F3F6FB', radius: 8 }), shape({ x: 72, y: 300, w: 5, h: 80, fill: '1E3A8A' })];
    // A fully framed box: four bars, one per side.
    const framed = [shape({ x: 600, y: 300, w: 400, h: 80, fill: 'FFFFFF' }), shape({ x: 600, y: 300, w: 400, h: 2, fill: 'DBE3EF' }), shape({ x: 600, y: 378, w: 400, h: 2, fill: 'DBE3EF' }), shape({ x: 600, y: 300, w: 2, h: 80, fill: 'DBE3EF' }), shape({ x: 998, y: 300, w: 2, h: 80, fill: 'DBE3EF' })];
    const zip = readZip(await buildEditablePptx([leftOnly, framed], 'slides', ''));
    const shapes = (file: string): Array<{ x: number; w: number; h: number; fill: string; kind: string }> => [...xmlText(zip[file] ?? new Uint8Array()).matchAll(/<p:sp>[\s\S]*?<\/p:sp>/g)].map((block) => {
      const body = block[0] ?? '';
      const box = /<a:off x="(\d+)" y="\d+"\/><a:ext cx="(\d+)" cy="(\d+)"\/>/.exec(body);
      return { x: Number(box?.[1]), w: Number(box?.[2]), h: Number(box?.[3]), fill: /<a:srgbClr val="([0-9A-F]{6})"\/>/.exec(body)?.[1] ?? '', kind: /prstGeom prst="(\w+)"/.exec(body)?.[1] ?? '' };
    });
    const first = shapes('ppt/slides/slide1.xml');
    expect(first).toHaveLength(2);
    expect(first[1]).toMatchObject({ x: Math.round(72 * EMU_PER_PX), w: Math.round(5 * EMU_PER_PX), h: Math.round(80 * EMU_PER_PX), fill: '1E3A8A' });
    expect(first[0]?.kind).toBe('roundRect');
    expect(shapes('ppt/slides/slide2.xml').filter((item) => item.fill === 'DBE3EF')).toHaveLength(4);
  });

  it('turns circles and rounded corners into the matching shapes, and embeds images as pictures', async () => {
    const zip = readZip(await buildEditablePptx([[shape({ x: 100, y: 100, w: 20, h: 20, fill: '2563EB', radius: 10, ellipse: true }), image, shape({ x: 10, y: 200, w: 50, h: 10, fill: 'FFFFFF' })]], 'slides', ''));
    const slide = xmlText(zip['ppt/slides/slide1.xml'] ?? new Uint8Array());
    expect(slide).toContain('prstGeom prst="ellipse"');
    expect(slide).toContain('<p:pic>');
    const media = Object.keys(zip).filter((name) => /^ppt\/media\/[^/]+$/.test(name));
    expect(media).toEqual(['ppt/media/image-1-1.png']);
    expect(decodeXml(pack(zip['ppt/media/image-1-1.png'] ?? new Uint8Array()))).toBe(PNG);
    // An image type PowerPoint does not take everywhere is left out rather than written broken.
    const webp = readZip(await buildEditablePptx([[{ ...image, src: 'data:image/webp;base64,UklGRg==' }]], 'slides', ''));
    expect(xmlText(webp['ppt/slides/slide1.xml'] ?? new Uint8Array())).not.toContain('<p:pic>');
  });

  it('maps fonts onto ones the target machine has, and uses a portrait A4 slide for documents', async () => {
    const serif = text({ runs: [{ text: '宋体标题', bold: false, italic: false, underline: false, strike: false, color: '000000', fontSizePx: 30, fontFamily: '"Noto Serif CJK SC"' }] });
    const slides = readZip(await buildEditablePptx([[serif]], 'slides', ''));
    expect(xmlText(slides['ppt/slides/slide1.xml'] ?? new Uint8Array())).toContain('typeface="SimSun"');
    const document = readZip(await buildEditablePptx([[text({ x: 80, y: 100, w: 600, h: 40 })]], 'document', ''));
    const size = slideSize(document);
    expect(Math.round(size.cx / EMU_PER_PX)).toBe(794);
    expect(Math.round(size.cy / EMU_PER_PX)).toBe(1123);
    // Single-line text keeps its 0.6 in of slack so it cannot wrap.
    expect(textBoxes(xmlText(document['ppt/slides/slide1.xml'] ?? new Uint8Array()))[0]?.cx).toBe(Math.round((600 / 96 + 0.6) * 914400));
  });

  it('writes the arrow between two steps as a block arrow shape, and keeps letter spacing', async () => {
    const tracked = text({ runs: [{ text: '01 栏目', bold: true, italic: false, underline: false, strike: false, color: '1E3A8A', fontSizePx: 18, fontFamily: 'Microsoft YaHei', spacingPx: 2 }] });
    const slide = xmlText(readZip(await buildEditablePptx([[shape({ x: 500, y: 300, w: 20, h: 14, fill: '2563EB', arrow: true }), tracked]], 'slides', ''))['ppt/slides/slide1.xml'] ?? new Uint8Array());
    // One shape for the arrow and one for the text, nothing else.
    expect(slide.match(/<p:sp>/g)).toHaveLength(2);
    expect(slide).toContain('prstGeom prst="rightArrow"');
    // 2 px of tracking is 1.5 pt, written in hundredths of a point.
    expect(slide).toMatch(/<a:rPr[^>]*spc="150"/);
  });
});

describe('an exported file carries the moment it was written', () => {
  it('is byte for byte the same only while the clock does not move: two files with one hash are one file, or two written in the same second', async () => {
    vi.useFakeTimers({ toFake: ['Date'] });
    try {
      vi.setSystemTime(new Date('2026-12-25T08:00:00Z'));
      const first = await buildEditablePptx([[shape(), text()]], 'slides', '');
      const again = await buildEditablePptx([[shape(), text()]], 'slides', '');
      expect(again.byteLength).toBe(first.byteLength);
      expect(Buffer.from(again).equals(Buffer.from(first))).toBe(true);
      // Three seconds later the same content gives another file: the creation time is written into it.
      vi.setSystemTime(new Date('2026-12-25T08:00:03Z'));
      const later = await buildEditablePptx([[shape(), text()]], 'slides', '');
      expect(later.byteLength).toBe(first.byteLength);
      expect(Buffer.from(later).equals(Buffer.from(first))).toBe(false);
      expect(xmlText(readZip(later)['docProps/core.xml'] ?? new Uint8Array())).not.toBe(xmlText(readZip(first)['docProps/core.xml'] ?? new Uint8Array()));
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('image PowerPoint', () => {
  it('puts one full-bleed picture on each slide and keeps an empty slide for a page that was not captured', async () => {
    const shot = Buffer.from(PNG.split(',')[1] ?? '', 'base64');
    const zip = readZip(await buildImagePptx([new Uint8Array(shot), new Uint8Array(0), new Uint8Array(shot)], 'slides', '标题'));
    const files = slideFiles(zip);
    expect(files).toHaveLength(3);
    for (const [index, file] of files.entries()) {
      const slide = xmlText(zip[file] ?? new Uint8Array());
      expect(slide.match(/<p:pic>/g) ?? []).toHaveLength(index === 1 ? 0 : 1);
    }
    expect(xmlText(zip[files[0] ?? ''] ?? new Uint8Array())).toMatch(/<a:off x="0" y="0"\/>\s*<a:ext cx="12192000" cy="6858000"\/>/);
    expect(Object.keys(zip).filter((name) => /^ppt\/media\/[^/]+$/.test(name))).toHaveLength(2);
  });
});

describe('timestamps are real', () => {
  const now = Date.now();
  const minutesAgo = (iso: string): number => (now - Date.parse(iso)) / 60_000;

  it('PowerPoint and Word files carry the generation time', async () => {
    const core = (zip: ZipEntries): string => xmlText(zip['docProps/core.xml'] ?? new Uint8Array());
    const pptx = core(readZip(await buildEditablePptx([[shape()]], 'slides', '')));
    const docx = core(readZip(await buildDocxFromMessages({ title: 't', messages: [{ role: 'user', content: '你好' }] })));
    for (const xml of [pptx, docx]) {
      const created = /<dcterms:created[^>]*>([^<]+)</.exec(xml)?.[1] ?? '';
      const modified = /<dcterms:modified[^>]*>([^<]+)</.exec(xml)?.[1] ?? '';
      expect(minutesAgo(created)).toBeGreaterThanOrEqual(-1);
      expect(minutesAgo(created)).toBeLessThan(2);
      expect(minutesAgo(modified)).toBeLessThan(2);
    }
  });
});

describe('Word from a conversation', () => {
  const messages = {
    title: '关于试点的讨论',
    messages: [
      { role: 'user', content: '请总结试点的效果。', time: 1700000000 },
      { role: 'assistant', author: '小助手', content: '## 效果\n查找时间从 **20 分钟** 降到 1 分钟。\n\n- 接入 12 个系统\n- 满意度 `96%`\n\n> 引用一句话\n\n| 项目 | 数值 |\n|---|---|\n| 文档 | 3 万 |', thinking: '先看三个指标：\n查找时间、接入数量、满意度。', time: '2026-12-12T02:03:04Z' },
      { role: 'system', content: '会话已归档。', time: '1700001234' },
      { role: 'tool', content: '查询完成。', time: 'not a time' },
    ],
    meta: { source: '试点群', round: 2 },
  };

  /** The same instant shown in this machine's local zone, which is what the export writes. */
  const localTime = (epochMs: number): string => {
    const date = new Date(epochMs);
    const pad = (value: number): string => String(value).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
  };
  const askedAt = Date.parse('2026-12-12T02:03:04Z');
  const asked = localTime(askedAt);
  const firstAsked = localTime(1700000000 * 1000);

  it('gives every message a heading with its role, author and real time', async () => {
    const before = Math.floor(Date.now() / 1000);
    const paragraphs = docxParagraphs(readZip(await buildDocxFromMessages(parseMessagesRequest(messages))));
    const after = Math.ceil(Date.now() / 1000);
    expect(paragraphs[0]).toBe('关于试点的讨论');
    // The export time is the moment of the export, to the second, in the local zone.
    const exported = paragraphs.find((line) => line.startsWith('导出时间：'))?.slice('导出时间：'.length) ?? '';
    expect(exported).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
    // Read back as a local time, it is the moment of the export.
    const exportedEpoch = new Date(exported.replace(' ', 'T')).getTime() / 1000;
    expect(exportedEpoch).toBeGreaterThanOrEqual(before - 1);
    expect(exportedEpoch).toBeLessThanOrEqual(after + 1);
    expect(paragraphs).toContain('消息条数：4');
    expect(paragraphs).toContain('source：试点群');
    expect(paragraphs).toContain('round：2');
    expect(paragraphs).toContain(`用户    ${firstAsked}`);
    expect(paragraphs).toContain(`小助手    ${asked}`);
    expect(paragraphs.some((line) => line.startsWith('系统'))).toBe(true);
    expect(paragraphs.some((line) => line.startsWith('工具'))).toBe(true);
    // A time that cannot be read leaves no time text behind.
    expect(paragraphs.some((line) => line.startsWith('工具') && line.includes('not a time'))).toBe(false);
  });

  it('keeps the reasoning in a separate shaded block of its own, before the answer', async () => {
    const zip = readZip(await buildDocxFromMessages(parseMessagesRequest(messages)));
    const paragraphs = docxParagraphs(zip);
    const document = xmlText(zip['word/document.xml'] ?? new Uint8Array());
    const blocks = [...document.matchAll(/<w:p[ >][\s\S]*?<\/w:p>/g)].map((match) => match[0] ?? '');
    const heading = blocks.find((paragraph) => paragraph.includes('小助手')) ?? '';
    const thinking = blocks.find((paragraph) => paragraph.includes('思考过程')) ?? '';
    // The message is marked by a coloured bar on its heading; the reasoning is a shaded, indented paragraph.
    expect(heading).toMatch(/<w:pBdr><w:top [^/]*\/><w:left w:val="single" w:color="0F766E" w:sz="18"/);
    expect(thinking).toMatch(/<w:shd w:fill="F3F4F6"/);
    expect(thinking).toMatch(/<w:ind w:left="240"\/>/);
    expect(thinking).toMatch(/<w:i\/>/);
    expect(thinking).toContain('先看三个指标：');
    const at = paragraphs.indexOf(`小助手    ${asked}`);
    expect(paragraphs[at + 1]).toBe('思考过程先看三个指标：查找时间、接入数量、满意度。');
    expect(paragraphs[at + 2]).toBe('效果');
  });

  it('turns Markdown into native Word structure', async () => {
    const zip = readZip(await buildDocxFromMessages({ title: 't', messages: [{ role: 'user', content: messages.messages[1]?.content ?? '' }] }));
    const document = xmlText(zip['word/document.xml'] ?? new Uint8Array());
    expect(document).toContain('<w:pStyle w:val="Heading2"/>');
    expect(document).toContain('<w:pStyle w:val="ListParagraph"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr>');
    expect(document).toContain('<w:tbl>');
    expect(document).toContain('Consolas');
    expect(document).toContain('<w:b/>');
    expect(document).toMatch(/<w:pBdr><w:top w:val="none"[^/]*\/><w:left w:val="single" w:color="BFBFBF"/);
    const paragraphs = docxParagraphs(zip);
    expect(paragraphs).toContain('效果');
    expect(paragraphs).toContain('查找时间从 20 分钟 降到 1 分钟。');
    expect(paragraphs).toContain('接入 12 个系统');
    expect(paragraphs).toContain('引用一句话');
  });

  it('reads times in the forms APIs use, in the local zone, and refuses what is not a time', () => {
    expect(formatMessageTime(1700000000)).toBe(firstAsked);
    // Milliseconds, and the same instant in an ISO string.
    expect(formatMessageTime(1700000000 * 1000 + 123)).toBe(firstAsked);
    expect(formatMessageTime('2026-12-12T02:03:04Z')).toBe(asked);
    expect(formatMessageTime(askedAt)).toBe(asked);
    // A bare number in a string field is an epoch value too.
    expect(formatMessageTime('1700001234')).toBe(localTime(1700001234 * 1000));
    expect(formatMessageTime('2026-12-12 10:03')).toMatch(/^2026-12-12 \d{2}:03:00$/);
    for (const bad of ['not a time', '', null, undefined, Number.NaN, '2026-13-45']) expect(formatMessageTime(bad as null)).toBeNull();
  });

  it('validates the request and never drops a message silently', () => {
    expect(() => parseMessagesRequest({ title: 'x', messages: [] })).toThrow(expect.objectContaining({ code: 'INVALID_MESSAGES' }));
    expectError(() => parseMessagesRequest({ title: 42, messages: [{ role: 'user', content: 'a' }] }), 400, 'INVALID_TITLE');
    expectError(() => parseMessagesRequest({ messages: ['a'] }), 400, 'INVALID_MESSAGE');
    expectError(() => parseMessagesRequest({ messages: [{ role: 'user', content: 'a' }, { role: 'user' }] }), 400, 'EMPTY_MESSAGE');
    expectError(() => parseMessagesRequest({ messages: [{ role: 'user', content: 'a', time: {} }] }), 400, 'INVALID_TIME');
    expectError(() => parseMessagesRequest('text'), 400, 'INVALID_BODY');
    const parsed = parseMessagesRequest({ messages: [{ role: 'user', content: 'a' }, { role: 'assistant', content: '', thinking: '只想不说' }] });
    expect(parsed.title).toBe('');
    expect(parsed.messages).toHaveLength(2);
  });
});

describe('Markdown reading', () => {
  it('splits inline emphasis, code, strikes and links', () => {
    expect(inlineMarkdown('a **b** `c` *d* ~~e~~ [t](http://x)')).toEqual([
      { text: 'a ' }, { text: 'b', bold: true }, { text: ' ' }, { text: 'c', code: true }, { text: ' ' },
      { text: 'd', italic: true }, { text: ' ' }, { text: 'e', strike: true }, { text: ' ' }, { text: 't' },
    ]);
    expect(inlineMarkdown('2 < 3 且 a * b')).toEqual([{ text: '2 < 3 且 a * b' }]);
  });

  it('recognises headings, paragraphs, lists, code, quotes, tables and rules', () => {
    const blocks = parseMarkdown('# 一\n\n第一行\n第二行\n\n## 二\n\n- 甲\n- 乙\n\n1. 一\n2. 二\n\n```js\nlet a = 1\n```\n\n> 引用\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n---\n\n尾段');
    expect(blocks.map((block) => block.type)).toEqual(['heading', 'paragraph', 'heading', 'list', 'list', 'code', 'quote', 'table', 'rule', 'paragraph']);
    expect(blocks[0]).toMatchObject({ level: 1, runs: [{ text: '一' }] });
    expect(blocks[1]).toMatchObject({ lines: [[{ text: '第一行' }], [{ text: '第二行' }]] });
    expect(blocks[3]).toMatchObject({ ordered: false, items: [[{ text: '甲' }], [{ text: '乙' }]] });
    expect(blocks[4]).toMatchObject({ ordered: true });
    expect(blocks[5]).toMatchObject({ text: 'let a = 1' });
    const header = [[{ text: 'a' }], [{ text: 'b' }]];
    const row = [[{ text: '1' }], [{ text: '2' }]];
    expect(blocks[7]).toMatchObject({ rows: [header, row] });
  });
});

describe('ZIP container', () => {
  it('writes the manifest first, stores files as they are and compresses JSON', () => {
    const bytes = new Uint8Array(5000).fill(7);
    const zip = buildZip([{ path: 'manifest.json', data: jsonBytes({ a: 1 }) }, { path: 'document.pdf', data: bytes }, { path: pageFile(1), data: bytes }]);
    const entries = readZip(zip);
    expect(Object.keys(entries)).toEqual(['manifest.json', 'document.pdf', 'pages/001.png']);
    expect(JSON.parse(new TextDecoder().decode(entries['manifest.json']))).toEqual({ a: 1 });
    expect(entries['document.pdf']).toEqual(bytes);
    // An incompressible file is stored; the ZIP stays about the size of its contents.
    expect(zip.byteLength).toBeLessThan(bytes.byteLength * 2 + 1000);
  });

  it('refuses entry names that could escape the archive root', () => {
    expect(() => buildZip([{ path: '../etc/passwd', data: new Uint8Array(1) }])).toThrow(/unsafe zip path/);
    expect(() => buildZip([{ path: '/abs', data: new Uint8Array(1) }])).toThrow(/unsafe zip path/);
  });
});

describe('PDF page count', () => {
  const pdf = (...pages: string[]): Uint8Array => new TextEncoder().encode(`%PDF-1.4\n1 0 obj\n<</Type /Pages /Kids [2 0 R 3 0 R] /Count ${pages.length} /Parent 4 0 R>>\nendobj\n${pages.map((body, i) => `${i + 2} 0 obj\n<</Type /Page /Parent 1 0 R /Contents 9 0 R${body}>>\nendobj\n`).join('')}%%EOF`);

  it('counts page objects and is not fooled by the page tree', () => {
    expect(countPdfPages(pdf('', '', ''))).toBe(3);
    expect(countPdfPages(pdf())).toBe(0);
    expect(countPdfPages(pdf('/Annots [5 0 R]'))).toBe(1);
  });

  it('returns 0 for anything that is not a PDF instead of guessing', () => {
    expect(countPdfPages(new TextEncoder().encode('<html></html>'))).toBe(0);
    expect(countPdfPages(new Uint8Array(0))).toBe(0);
    expect(countPdfPages(new TextEncoder().encode('%PDF-1.4 4 0 obj <</Type/Pages/Kids[7 0 R]/Count 2>>'))).toBe(0);
  });
});

describe('a finished file is checked from the outside', () => {
  it('passes what the exporters write, and names what a damaged file lacks', async () => {
    const deck = await buildEditablePptx([[shape()], [], [shape(), text()]], 'slides', '标题');
    expect(officeDefect('pptx', deck, 3)).toBe('');
    expect(officeDefect('pptx', deck, 10)).toBe('the PowerPoint file has 3 slides for 10 pages');
    const word = await buildDocxFromMessages({ title: '标题', messages: [{ role: 'user', content: '一句话' }] });
    expect(officeDefect('docx', word)).toBe('');
    // A PowerPoint file offered as a Word file lacks the part Word opens by.
    expect(officeDefect('docx', deck)).toBe('the docx file lacks parts it cannot open without: word/document.xml');
    // The same deck with its content types taken out is no file Office can open.
    const parts = readZip(deck);
    const holey = buildZip(Object.entries(parts).filter(([path]) => path !== '[Content_Types].xml').map(([path, data]) => ({ path, data })));
    expect(officeDefect('pptx', holey, 3)).toBe('the pptx file lacks parts it cannot open without: [Content_Types].xml');
    expect(officeDefect('pptx', new Uint8Array(0))).toMatch(/^the pptx file is not an archive Office can open: it does not unpack \(/);
    expect(officeDefect('pptx', new Uint8Array([1, 2, 3, 4]))).toMatch(/does not unpack \(/);
  });
});

describe('render request validation', () => {
  const html = '<section class="page"><p>x</p></section>';

  it('fills in the defaults and removes duplicate formats', () => {
    expect(parseRenderRequest({ html, formats: ['pdf', 'pptx', 'pdf'] })).toEqual({ html, formats: ['pdf', 'pptx'], dpi: DEFAULT_DPI, screenshot: true, fitPages: null, vary: false });
  });

  // A document asked to print as exactly a number of pages names that number; anything else is refused.
  it('reads the count of pages to fit, and nothing else', () => {
    expect(parseRenderRequest({ html, formats: ['pdf'], fit_pages: 5 })).toEqual({ html, formats: ['pdf'], dpi: DEFAULT_DPI, screenshot: true, fitPages: 5, vary: false });
    expect(parseRenderRequest({ html, formats: ['pdf'], fit_pages: MAX_PAGES })).toMatchObject({ fitPages: MAX_PAGES });
    expect(parseRenderRequest({ html, formats: ['pdf'], fit_pages: null })).toMatchObject({ fitPages: null });
  });

  const cases: Array<[string, Record<string, unknown>, string]> = [
    ['html missing', { formats: ['pdf'] }, 'INVALID_HTML'],
    ['html not a string', { html: { page: 1 }, formats: ['pdf'] }, 'INVALID_HTML'],
    ['html blank', { html: '  ', formats: ['pdf'] }, 'INVALID_HTML'],
    ['no formats', { html, formats: [] }, 'INVALID_FORMATS'],
    ['an unknown format', { html, formats: ['docx', 'xlsx'] }, 'INVALID_FORMATS'],
    ['formats not a list', { html, formats: 'pdf' }, 'INVALID_FORMATS'],
    ['dpi too small', { html, formats: ['pdf'], dpi: MIN_DPI - 1 }, 'INVALID_DPI'],
    ['dpi too large', { html, formats: ['pdf'], dpi: MAX_DPI + 1 }, 'INVALID_DPI'],
    ['dpi not an integer', { html, formats: ['pdf'], dpi: 96.5 }, 'INVALID_DPI'],
    ['screenshot not a boolean', { html, formats: ['pdf'], screenshot: 'yes' }, 'INVALID_SCREENSHOT'],
    ['no pages to fit', { html, formats: ['pdf'], fit_pages: 0 }, 'INVALID_FIT_PAGES'],
    ['too many pages to fit', { html, formats: ['pdf'], fit_pages: MAX_PAGES + 1 }, 'INVALID_FIT_PAGES'],
    ['pages to fit not an integer', { html, formats: ['pdf'], fit_pages: 2.5 }, 'INVALID_FIT_PAGES'],
    ['pages to fit not a number', { html, formats: ['pdf'], fit_pages: '5' }, 'INVALID_FIT_PAGES'],
    ['vary not a boolean', { html, formats: ['pdf'], vary: 'yes' }, 'INVALID_VARY'],
  ];
  it.each(cases)('%s is 400 %s', (_name, request, code) => {
    expectError(() => parseRenderRequest(request as unknown as RenderRequest), 400, code);
  });

  it('null dpi and null screenshot mean "default"', () => {
    expect(parseRenderRequest({ html, formats: ['pdf'], dpi: null, screenshot: null })).toEqual({ html, formats: ['pdf'], dpi: DEFAULT_DPI, screenshot: true, fitPages: null, vary: false });
  });

  it('a deck is re-laid only where the caller says so, and a null says no', () => {
    expect(parseRenderRequest({ html, formats: ['pdf'], vary: true }).vary).toBe(true);
    expect(parseRenderRequest({ html, formats: ['pdf'], vary: null }).vary).toBe(false);
    expect(parseRenderRequest({ html, formats: ['pdf'] }).vary).toBe(false);
  });
});

describe('version', () => {
  it('the version in the code is the version of the package', () => {
    const pkg = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')) as { version: string };
    expect(SERVICE_VERSION).toBe(pkg.version);
    expect(MAX_PAGES).toBeGreaterThan(10);
  });
});
