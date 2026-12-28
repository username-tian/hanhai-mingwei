/**
 * A document's pages turned to A4 landscape when asked, and the size of the
 * paper read back out of the files, without a browser: the document carries the
 * turn, the stylesheet turns the page, Word and PowerPoint are written for the
 * turned page, and the box of a printed page is read off the PDF.
 */
import { describe, expect, it } from 'vitest';
import { composeDocument } from '../src/document/compose.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { buildDocxFromPages } from '../src/export/docx.js';
import { buildEditablePptx } from '../src/export/pptx.js';
import { designSystemCss } from '../src/design/css.js';
import type { PageBlocks } from '../src/inpage/blocks.js';
import { docxPageBox } from '../src/render/filecheck.js';
import { countPdfPages, pdfPageBoxes, turnedPages } from '../src/render/pdf.js';
import { readZip, slideSize, xmlText } from './helpers.js';

const report = {
  title: '试点总结报告',
  blocks: [
    { type: 'h2', text: '一、背景' }, { type: 'p', text: '正文。' },
    { type: 'h2', text: '二、成果' }, { type: 'p', text: '正文。' },
    { type: 'h2', text: '三、计划' }, { type: 'p', text: '正文。' },
  ],
};

describe('a document turned to A4 landscape', () => {
  it('carries the turn on itself: the stylesheet turns the page, and sanitising keeps it', () => {
    const turned = composeDocument({ content: report, kind: 'document', orientation: 'landscape' });
    expect(turned.warnings).toEqual([]);
    expect(turned.spec.orientation).toBe('landscape');
    expect(turned.html).toMatch(/<html[^>]*data-kind="document"[^>]*data-orientation="landscape"/);
    expect(turned.html).toContain('@page{size:A4 landscape;margin:0}');
    expect(turned.html).toContain("html[data-kind='document'][data-orientation='landscape'] section.page{width:297mm;height:210mm}");
    expect(turned.html).toContain("html[data-kind='document'][data-orientation='landscape']:not([data-paginated='true']) section.page[data-layout='flow']:last-of-type{min-height:calc(210mm - 28mm)}");
    expect(turned.decisions.at(-1)?.why).toBe('正文按章节分节，渲染时自动分页为 A4 横向');
    expect(sanitizeDocument(turned.html)).toMatchObject({ html: turned.html, spec: { orientation: 'landscape' } });
  });

  it('is portrait unless asked, and the portrait page and the slide are what they were', () => {
    const portrait = composeDocument({ content: report, kind: 'document' });
    expect(portrait.spec.orientation).toBeUndefined();
    expect(portrait.html).not.toContain('data-orientation');
    expect(portrait.html).toContain('@page{size:A4;margin:0}');
    expect(portrait.html).not.toContain('height:210mm');
    expect(portrait.decisions.at(-1)?.why).toBe('正文按章节分节，渲染时自动分页为 A4');
    // Told what it is anyway, the stylesheet comes out the same.
    expect(designSystemCss('document', true, undefined, 'portrait')).toBe(designSystemCss('document'));
    expect(designSystemCss('slides', true, undefined, 'landscape')).toBe(designSystemCss('slides'));
  });

  it("reads the ask in a caller's words, says what it cannot read, and a slide has no paper to turn", () => {
    for (const asked of ['横向', '横版', '横排', 'landscape', ' Landscape ']) {
      expect(composeDocument({ content: report, kind: 'document', orientation: asked }).spec.orientation, asked).toBe('landscape');
    }
    for (const asked of ['portrait', '纵向', '竖版', '']) {
      expect(composeDocument({ content: report, kind: 'document', orientation: asked }).spec.orientation, asked).toBeUndefined();
    }
    const unreadable = composeDocument({ content: report, kind: 'document', orientation: 'sideways' });
    expect(unreadable.spec.orientation).toBeUndefined();
    expect(unreadable.warnings).toEqual(['纸张方向 sideways 无法识别，按纵向处理']);
    const slides = composeDocument({ content: { slides: [{ title: '一', bullets: ['要点'] }] }, orientation: 'landscape' });
    expect(slides.spec.orientation).toBeUndefined();
    expect(slides.warnings).toEqual(['幻灯片没有纸张方向，忽略了 orientation']);
  });

  it('a page document that says so on itself is turned, whatever route it comes by', () => {
    const written = '<html data-kind="document" data-orientation="landscape"><body><section class="page" data-layout="flow" data-title="一"><div class="page-body"><p>正文。</p></div></section></body></html>';
    expect(sanitizeDocument(written)).toMatchObject({ html: expect.stringContaining('data-orientation="landscape"'), spec: { orientation: 'landscape' } });
    expect(sanitizeDocument(written).spec.pages).toHaveLength(1);
    expect(sanitizeDocument(written.replace(' data-orientation="landscape"', '')).spec.orientation).toBeUndefined();
  });

  it('Word and PowerPoint are written for the turned page, and the page Word was given reads back out of the file', async () => {
    const pages: PageBlocks[] = [{
      layout: 'flow', cover: false, title: '一、背景',
      blocks: [{ type: 'paragraph', runs: [{ text: '正文。', bold: false, italic: false, color: '000000', sizePx: 16 }], indent: false, align: 'left', shade: null, sizePx: 16 }],
    }];
    const sizeOf = async (kind: 'slides' | 'document', landscape: boolean): Promise<{ page: string; box: { width: number; height: number } | null }> => {
      const file = await buildDocxFromPages(pages, { title: '试点总结', kind, accent: '#1E3A8A', landscape });
      return { page: /<w:pgSz\b[^>]*>/.exec(xmlText(readZip(file)['word/document.xml'] ?? new Uint8Array()))?.[0] ?? '', box: docxPageBox(file) };
    };
    const turned = await sizeOf('document', true);
    expect(turned.page).toContain('w:w="16838"');
    expect(turned.page).toContain('w:h="11906"');
    expect(turned.page).toContain('w:orient="landscape"');
    // Twips are a twentieth of a point: 16838 of them are the 1122.5 CSS px of 297 mm.
    expect(turned.box?.width).toBeCloseTo(1122.53, 1);
    expect(turned.box?.height).toBeCloseTo(793.73, 1);
    const portrait = await sizeOf('document', false);
    expect(portrait.page).toContain('w:w="11906"');
    expect(portrait.page).toContain('w:h="16838"');
    expect(portrait.page).toContain('w:orient="portrait"');
    expect(portrait.box?.width).toBeCloseTo(793.73, 1);
    expect(portrait.box?.height).toBeCloseTo(1122.53, 1);
    // A deck of slides is not a document: its Word file is not turned.
    expect((await sizeOf('slides', true)).page).toContain('w:w="11906"');

    const EMU_PER_PX = 914400 / 96;
    expect(slideSize(readZip(await buildEditablePptx([[]], 'document', '', true)))).toEqual({ cx: Math.round(1123 * EMU_PER_PX), cy: Math.round(794 * EMU_PER_PX) });
    expect(slideSize(readZip(await buildEditablePptx([[]], 'document', '')))).toEqual({ cx: Math.round(794 * EMU_PER_PX), cy: Math.round(1123 * EMU_PER_PX) });
    expect(slideSize(readZip(await buildEditablePptx([[]], 'slides', '', true))).cx).toBe(12192000);
  });

  it('the box of every printed page is read off the PDF, and a page turned the other way is named', () => {
    const pdf = (...boxes: string[]): Uint8Array => {
      const objects = boxes.map((box, at) => `${at + 2} 0 obj\n<</Type /Page /Parent 1 0 R${box ? ` /MediaBox [${box}]` : ''}>>\nendobj\n`);
      return new TextEncoder().encode(`%PDF-1.4\n1 0 obj\n<</Type /Pages /Kids [${boxes.map((_, at) => `${at + 2} 0 R`).join(' ')}] /Count ${boxes.length}>>\nendobj\n${objects.join('')}%%EOF`);
    };
    const portrait = { width: 594.96, height: 841.92 };
    expect(countPdfPages(pdf('0 0 594.96 841.92', '0 0 594.96 841.92'))).toBe(2);
    expect(pdfPageBoxes(pdf('0 0 594.96 841.92', '0 0 594.96 841.92'))).toEqual([portrait, portrait]);
    expect(pdfPageBoxes(pdf('0 0 841.92 594.96'))).toEqual([{ width: 841.92, height: 594.96 }]);
    // A box that does not begin at the origin is still measured by its sides.
    expect(pdfPageBoxes(pdf('10 20 851.92 614.96'))).toMatchObject([{ width: expect.closeTo(841.92, 5), height: expect.closeTo(594.96, 5) }]);
    // One box per page or nothing: pages that inherit their box are not guessed at.
    expect(pdfPageBoxes(pdf('', ''))).toEqual([]);
    expect(pdfPageBoxes(pdf('0 0 594.96 841.92', ''))).toEqual([]);
    expect(pdfPageBoxes(new TextEncoder().encode('%PDF-1.4'))).toEqual([]);
    expect(pdfPageBoxes(new Uint8Array(0))).toEqual([]);
    // The pages turned the other way from the pages that were laid out, 1-based.
    expect(turnedPages([portrait, portrait], { width: 794, height: 1123 })).toEqual([]);
    expect(turnedPages([portrait, { width: 841.92, height: 594.96 }], { width: 794, height: 1123 })).toEqual([2]);
    expect(turnedPages([{ width: 841.92, height: 594.96 }, { width: 841.92, height: 594.96 }], { width: 1123, height: 794 })).toEqual([]);
    expect(turnedPages([{ width: 841.92, height: 594.96 }, portrait], { width: 1123, height: 794 })).toEqual([2]);
  });
});
