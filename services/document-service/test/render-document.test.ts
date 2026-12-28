/**
 * /v1/render for documents, in the real browser: a long document is cut into
 * real A4 pages by the browser that also prints it. Nothing may be lost or cut,
 * the footer sits at the bottom of every page, and the contents page numbers
 * are the pages the chapters actually landed on.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { withCsp, type BrowserManager } from '../src/browser/manager.js';
import { composeDocument } from '../src/document/compose.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { countPdfPages, pdfPageBoxes, turnedPages } from '../src/render/pdf.js';
import { Renderer } from '../src/render/render.js';
import type { Manifest } from '../src/render/contract.js';
import { paginateDocument } from '../src/inpage/paginate.js';
import { docxParagraphs, readZip, slideFiles, slideSize, slideTexts, stopTestBrowser, testBrowser, xmlText, type ZipEntries } from './helpers.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const A4 = { width: 793.69, height: 1122.52 };
const ORDINALS = ['一', '二', '三', '四', '五', '六', '七', '八', '九', '十', '十一', '十二', '十三', '十四', '十五', '十六', '十七', '十八', '十九', '二十', '二十一', '二十二'];

const paragraph = (n: number): string => `第${n}段：试点前，部门文档分散在各自的共享盘和电脑里，没有统一入口。抽样统计显示，平均查找一份资料需要二十分钟以上，跨部门借阅还要人工审批。`;

/** A report long enough to run over several A4 pages, with a long list and a long table inside. */
function report(): Record<string, unknown> {
  const blocks: Array<Record<string, unknown>> = [{ type: 'h1', text: '智能知识平台试点总结报告' }, { type: 'p', text: '本报告汇总三个月试点的背景、成果、问题与下一步计划。' }];
  blocks.push({ type: 'h2', text: '一、试点背景' });
  for (let i = 1; i <= 9; i++) blocks.push({ type: 'p', text: paragraph(i) });
  blocks.push({ type: 'h2', text: '二、主要成果' }, { type: 'h3', text: '（一）用户规模' });
  blocks.push({ type: 'ul', items: ORDINALS.map((ordinal) => `累计接入文档第${ordinal}批：覆盖六个业务部门，回答带出处的比例达到九成七。`) });
  blocks.push({ type: 'h3', text: '（二）解析效果' });
  blocks.push({ type: 'table', header: ['文档类型', '样本数', '解析成功率', '表格还原', '备注'], rows: Array.from({ length: 30 }, (_, i) => [`类型${i + 1}号`, String(1000 + i * 37), `${90 + (i % 9)}%`, i % 3 ? '良好' : '一般', '抽样复核']) });
  blocks.push({ type: 'h2', text: '三、存在的问题' });
  blocks.push({ type: 'ol', items: ['生成的报告排版单一，导出后需要手工调整。', '扫描件里的复杂表格识别不准确。', '少数回答没有标注出处。', '移动端预览加载慢。', '权限继承规则需要更清楚的帮助。'] });
  blocks.push({ type: 'h2', text: '四、下一步计划' });
  for (let i = 10; i <= 16; i++) blocks.push({ type: 'p', text: paragraph(i) });
  blocks.push({ type: 'table', header: ['季度', '重点', '负责人'], rows: [['一季度', '文档生成', '信息中心'], ['二季度', '全单位推广', '信息中心']] });
  return { title: '智能知识平台试点总结报告', subtitle: '内部资料', meta: '信息中心 · 2026 年 12 月', blocks };
}

let browser: BrowserManager;
let renderer: Renderer;
let flow: string;

interface Outcome {
  zip: ZipEntries;
  manifest: Manifest;
}

const render = async (html: string, formats: string[], fitPages?: number): Promise<Outcome> => {
  const result = await renderer.render({ html, formats, ...(fitPages === undefined ? {} : { fit_pages: fitPages }) });
  return { zip: readZip(result.zip), manifest: result.manifest };
};

const office = (zip: ZipEntries, name: string): ZipEntries => readZip(zip[name] ?? new Uint8Array());
const codes = (manifest: Manifest, page: number | null): string[] => manifest.health.issues.filter((issue) => page === null || issue.page === page).map((issue) => issue.code);
const allSlideText = (pptx: ZipEntries): string[] => slideFiles(pptx).flatMap((file) => slideTexts(xmlText(pptx[file ?? ''] ?? new Uint8Array())));

beforeAll(() => {
  browser = testBrowser();
  renderer = new Renderer(browser);
  flow = composeDocument({ content: report(), kind: 'document' }).html;
});

afterAll(stopTestBrowser);

describe('render documents: real pagination', () => {
  it('cuts a long document into A4 pages, and nothing is cut off', async () => {
    const { manifest, zip } = await render(flow, ['pptx', 'docx', 'pdf']);
    expect(manifest.kind).toBe('document');
    expect(manifest.page_size).toEqual({ width: 794, height: 1123 });
    expect(manifest.pages.length).toBeGreaterThanOrEqual(6);
    for (const page of manifest.pages) {
      expect(Math.abs(page.width - A4.width)).toBeLessThan(1);
      expect(Math.abs(page.height - A4.height)).toBeLessThan(1);
      expect(page.overflows).toEqual([]);
      expect(page.overlaps).toEqual([]);
      expect(page.error).toBeNull();
    }
    expect(manifest.health.ok).toBe(true);
    expect(codes(manifest, 0)).toContain('PAGINATED');
    // The PDF has exactly one printed page per laid-out page, each A4.
    const pdf = zip['document.pdf'] ?? new Uint8Array();
    expect(countPdfPages(pdf)).toBe(manifest.pages.length);
    expect(Buffer.from(pdf).toString('latin1')).toMatch(/\/MediaBox \[0 0 594\.9\d* 841\.9\d*\]/);
    // The deck is portrait A4, so no page is stretched or letterboxed.
    const pptx = office(zip, 'document.pptx');
    expect(slideSize(pptx)).toEqual({ cx: Math.round(794 * 914400 / 96), cy: Math.round(1123 * 914400 / 96) });
    expect(slideFiles(pptx)).toHaveLength(manifest.pages.length);
  }, 120_000);

  it('splits the long list and the long table between items and rows, and loses none of them', async () => {
    const { manifest, zip } = await render(flow, ['pptx', 'docx']);
    // Table rows continue on more than one page.
    expect(manifest.pages.filter((page) => page.has.table).length).toBeGreaterThanOrEqual(2);
    // What the pages hold after pagination: every list item and every table row exactly once.
    const texts = allSlideText(office(zip, 'document.pptx'));
    for (const ordinal of ORDINALS) expect(texts.filter((text) => text.includes(`累计接入文档第${ordinal}批`))).toHaveLength(1);
    for (let i = 1; i <= 30; i++) expect(texts.filter((text) => text === `类型${i}号`)).toHaveLength(1);
    // Word takes the structure before pagination: whole lists, whole tables.
    const document = xmlText(office(zip, 'document.docx')['word/document.xml'] ?? new Uint8Array());
    expect(document.match(/<w:tbl>/g)).toHaveLength(2);
    const paragraphs = docxParagraphs(office(zip, 'document.docx'));
    for (const ordinal of ORDINALS) expect(paragraphs.some((line) => line.includes(`累计接入文档第${ordinal}批`))).toBe(true);
    expect(paragraphs).toContain('一季度');
    expect(paragraphs).toContain('四、下一步计划');
  }, 120_000);

  it('the contents page carries the numbers of the pages the chapters landed on', async () => {
    const { manifest, zip } = await render(flow, ['pptx']);
    // Only the contents page is looked at: its slots are bare numbers, and each is a real page.
    const files = slideFiles(office(zip, 'document.pptx'));
    const contents = slideTexts(xmlText(office(zip, 'document.pptx')[files[1] ?? ''] ?? new Uint8Array())).filter((text) => /^\d+$/.test(text));
    expect(contents.length).toBeGreaterThanOrEqual(4);
    expect(contents.every((number) => Number(number) >= 3 && Number(number) <= manifest.pages.length)).toBe(true);
    expect(new Set(contents).size).toBeGreaterThanOrEqual(2);
  }, 120_000);

  it('every page carries the chapter it belongs to as its title', async () => {
    const { manifest } = await render(flow, ['pdf']);
    expect(manifest.pages.map((page) => page.layout)).toEqual(['cover', 'toc', ...manifest.pages.slice(2).map(() => 'flow')]);
    for (const page of manifest.pages.slice(1)) expect(page.title.length).toBeGreaterThan(0);
    // A page is named after the chapter that was running when the page began.
    const chapters = new Set(['智能知识平台试点总结报告', '一、试点背景', '二、主要成果', '三、存在的问题', '四、下一步计划']);
    const titles = new Set(manifest.pages.slice(2).map((page) => page.title));
    for (const title of titles) expect(chapters.has(title)).toBe(true);
    expect(titles.size).toBeGreaterThanOrEqual(2);
    expect(manifest.pages[1]?.title).toBe('目录');
    // The cover is never mistaken for an empty page although it holds few characters.
    expect(manifest.pages[0]?.empty).toBe(false);
    expect(manifest.pages[0]?.title).toBe('智能知识平台试点总结报告');
  }, 120_000);

  it('keeps the footer at the bottom of every page, however short its text', async () => {
    const { page, close } = await browser.openPage({ viewport: { width: 794, height: 1123 }, deviceScaleFactor: 1 });
    try {
      await page.setContent(withCsp(sanitizeDocument(flow).html), { waitUntil: 'load' });
      const result = await page.evaluate(paginateDocument);
      expect(result.gaveUp).toBe(false);
      expect(result.forced).toEqual([]);
      const boxes = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>('section.page')].map((section) => {
        const foot = section.querySelector('footer.page-foot');
        return { height: Math.round(section.getBoundingClientRect().height), footTop: Math.round((foot?.getBoundingClientRect().top ?? 0) - section.getBoundingClientRect().top), numbered: foot?.textContent ?? '' };
      }));
      expect(boxes.length).toBe(result.pages.length);
      // The cover has no footer; every other page has it at the very bottom.
      expect(boxes[0]?.numbered).toBe('');
      for (const box of boxes.slice(1)) {
        expect(box.height).toBe(1123);
        expect(box.footTop).toBe(1070);
        expect(box.numbered).toMatch(/^第 \d+ 页 · 共 \d+ 页$/);
      }
      // A heading never ends a page.
      const orphans = await page.evaluate(() => [...document.querySelectorAll<HTMLElement>('section.page')].filter((section) => /^(H[1-6])$/.test(section.querySelector('.page-body')?.lastElementChild?.tagName ?? '' )).length);
      expect(orphans).toBe(0);
    } finally {
      await close();
    }
  }, 120_000);

  it('a block taller than a whole page is placed anyway and reported on its page', async () => {
    const source = `<html lang="zh-CN" data-kind="document"><head><title>超高图片</title></head><body><section class="page" data-layout="flow" data-title="带超高图片的一章"><div class="page-body"><h2>带超高图片的一章</h2><p>下面这张图比一页还高。</p><figure><img src="${PNG}" width="40" height="2600" alt="超高图"><figcaption class="caption">超高图</figcaption></figure><p>图后的说明文字。</p></div></section></body></html>`;
    const { manifest } = await render(source, ['pdf']);
    const issue = manifest.health.issues.find((item) => item.code === 'PAGE_TOO_TALL');
    expect(issue).toMatchObject({ severity: 'error' });
    expect(issue?.page).toBeGreaterThan(1);
    expect(manifest.health.ok).toBe(false);
    // The page is in the output, not dropped.
    expect(manifest.pages.find((page) => page.index === issue?.page?.valueOf())).toBeDefined();
    expect(manifest.pages.every((page) => page.error === null)).toBe(true);
  }, 120_000);

  it('an already paginated document is taken as it is', async () => {
    const paginated = await (async (): Promise<string> => {
      const { page, close } = await browser.openPage({ viewport: { width: 794, height: 1123 }, deviceScaleFactor: 1 });
      try {
        await page.setContent(withCsp(sanitizeDocument(flow).html), { waitUntil: 'load' });
        return (await page.evaluate(paginateDocument)).html;
      } finally {
        await close();
      }
    })();
    const again = await render(paginated, ['pdf']);
    expect(again.manifest.pages.length).toBeGreaterThanOrEqual(6);
    expect(codes(again.manifest, 0)).not.toContain('PAGINATED');
    expect(again.manifest.health.ok).toBe(true);
    expect(again.manifest.repaired).toEqual([]);
  }, 120_000);

  it('the caption of a table never lands on a page without a row of its table, wherever the table happens to end', async () => {
    const { page, close } = await browser.openPage({ viewport: { width: 794, height: 1123 }, deviceScaleFactor: 1 });
    try {
      const separatedAt: string[] = [];
      // Every length of text before the table, so that the table ends once at every height of a page.
      for (let filler = 0; filler <= 40; filler++) {
        const blocks: Array<Record<string, unknown>> = [{ type: 'h2', text: '一、季度安排' }];
        for (let i = 0; i < filler; i++) blocks.push({ type: 'p', text: paragraph(i + 1) });
        blocks.push(
          {
            type: 'table', caption: '表 1  各季度重点', header: ['季度', '重点', '负责人'],
            rows: [['一季度', '文档生成', '信息中心'], ['二季度', '全单位推广', '办公室'], ['三季度', '移动端检索', '技术研发部'], ['四季度', '考核通报', '人力资源部']],
          },
          { type: 'p', text: '表后的说明：以上安排按季度滚动复核。' },
        );
        const source = composeDocument({ content: { title: '表题分页检查', blocks }, kind: 'document' });
        await page.setContent(withCsp(sanitizeDocument(source.html).html), { waitUntil: 'load' });
        await page.evaluate(paginateDocument);
        const separated = await page.evaluate((): number => [...document.querySelectorAll('section.page')].filter((section) => section.querySelector('p.caption') && !section.querySelector('table')).length);
        if (separated) separatedAt.push(`${filler} paragraph(s) before the table`);
      }
      expect(separatedAt).toEqual([]);
    } finally {
      await close();
    }
  }, 120_000);
});

describe('render documents: printed as exactly a number of pages', () => {
  // The report as it comes: how many pages it prints with its type as it was laid out.
  let natural: number;

  beforeAll(async () => {
    natural = (await render(flow, ['pdf'])).manifest.pages.length;
  });

  it('a count the document already prints as is met with its type as it is', async () => {
    const { manifest } = await render(flow, ['pdf'], natural);
    expect(manifest.pages).toHaveLength(natural);
    expect(manifest.fit).toEqual({ pages: natural, scale: 1, fitted: true });
    expect(codes(manifest, 0)).not.toContain('PAGE_FIT');
    expect(codes(manifest, 0)).not.toContain('PAGE_COUNT');
    // Asked for no count, the manifest says nothing of one.
    expect((await render(flow, ['pdf'])).manifest.fit).toBeUndefined();
  }, 120_000);

  it('one page more than it prints is had with larger type, and the PDF has exactly that many pages', async () => {
    const { manifest, zip } = await render(flow, ['pdf', 'docx'], natural + 1);
    expect(manifest.fit).toMatchObject({ pages: natural + 1, fitted: true });
    expect(manifest.fit?.scale ?? 0).toBeGreaterThan(1);
    expect(manifest.fit?.scale ?? 99).toBeLessThanOrEqual(1.25);
    expect(manifest.pages).toHaveLength(natural + 1);
    // The file is what a user opens: it has the count, page for page.
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(natural + 1);
    expect(codes(manifest, 0)).toContain('PAGE_FIT');
    expect(codes(manifest, 0)).not.toContain('PAGE_COUNT');
    // Nothing went wrong with the pages on the way: the first is still the cover, the second the contents, and no text runs past its page.
    expect(manifest.pages[0]?.layout).toBe('cover');
    expect(manifest.pages[1]?.layout).toBe('toc');
    // What is wrong is named: the issue, and the page it is on.
    expect(manifest.health.issues.filter((issue) => issue.severity === 'error')).toEqual([]);
    expect(manifest.pages.map((page) => page.error)).toEqual(manifest.pages.map(() => null));
    for (const page of manifest.pages) {
      expect(page.width).toBeCloseTo(A4.width, 0);
      expect(page.height).toBeCloseTo(A4.height, 0);
      expect(page.overflows).toEqual([]);
      expect(page.overlaps).toEqual([]);
    }
    // A page is dense by what it holds at the size its type is.
    expect(manifest.thresholds.char_limit).toBe(Math.round(1400 / ((manifest.fit?.scale ?? 1) ** 2)));
  }, 120_000);

  it('one page fewer than it prints is had with smaller type, or said not to be had: it is never passed off as the count', async () => {
    const { manifest } = await render(flow, ['pdf'], natural - 1);
    expect(manifest.fit?.pages).toBe(natural - 1);
    if (manifest.fit?.fitted) {
      expect(manifest.fit.scale).toBeLessThan(1);
      expect(manifest.fit.scale).toBeGreaterThanOrEqual(0.8);
      expect(manifest.pages).toHaveLength(natural - 1);
      expect(codes(manifest, 0)).toContain('PAGE_FIT');
    } else {
      // What is delivered is what there is, and the count it has.
      expect(manifest.fit).toEqual({ pages: natural - 1, scale: 1, fitted: false });
      expect(manifest.pages).toHaveLength(natural);
      expect(codes(manifest, 0)).toContain('PAGE_COUNT');
    }
  }, 120_000);

  it('a count no size of type can make is said so, and the document prints as it came', async () => {
    const { manifest, zip } = await render(flow, ['pdf'], 1);
    expect(manifest.fit).toEqual({ pages: 1, scale: 1, fitted: false });
    // A report of a cover, a contents page and chapters is no one-pager, whatever the type.
    expect(manifest.pages.length).toBeGreaterThan(2);
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(manifest.pages.length);
    const issue = manifest.health.issues.find((item) => item.code === 'PAGE_COUNT');
    expect(issue).toMatchObject({ page: 0, severity: 'warning' });
    expect(issue?.detail).toMatch(/cannot be printed as exactly 1 pages/);
    // It is a warning: the pages themselves are sound.
    expect(manifest.health.ok).toBe(true);
    expect(manifest.thresholds.char_limit).toBe(1400);
  }, 120_000);
});

describe('render documents: turned to A4 landscape when asked', () => {
  const landscape = composeDocument({ content: report(), kind: 'document', orientation: 'landscape' }).html;

  it('is portrait unless asked, and the box of the printed page is read back out of the PDF', async () => {
    const { manifest, zip } = await render(flow, ['pdf']);
    expect(manifest.page_size).toEqual({ width: 794, height: 1123 });
    const pdf = zip['document.pdf'] ?? new Uint8Array();
    expect(pdfPageBoxes(pdf).length).toBe(manifest.pages.length);
    // What the PDF says of its own pages, in the CSS px the service measures in.
    expect(manifest.printed).toEqual([{ format: 'pdf', pages: manifest.pages.length, width: expect.closeTo(793.3, 0), height: expect.closeTo(1122.6, 0) }]);
    expect(turnedPages(pdfPageBoxes(pdf), manifest.page_size)).toEqual([]);
    expect(codes(manifest, 0)).not.toContain('PDF_PAGE_SIZE');
    // The chapters run over several pages, so page titles repeat in a document by nature: it is not judged as a deck is.
    expect(codes(manifest, 0)).not.toContain('SAME_TITLE');
    expect(manifest).not.toHaveProperty('relaid');
  }, 120_000);

  it('asked for landscape, every page is cut, measured and printed as A4 landscape, and nothing is cut off', async () => {
    const { manifest, zip } = await render(landscape, ['pptx', 'docx', 'pdf']);
    expect(manifest.page_size).toEqual({ width: 1123, height: 794 });
    expect(manifest.pages.length).toBeGreaterThanOrEqual(6);
    for (const page of manifest.pages) {
      // The page box as the browser measured it: A4 turned, a hair under in round numbers.
      expect(Math.abs(page.width - A4.height)).toBeLessThan(1);
      expect(Math.abs(page.height - A4.width)).toBeLessThan(1);
      expect(page.overflows).toEqual([]);
      expect(page.overlaps).toEqual([]);
      expect(page.error).toBeNull();
    }
    expect(manifest.health.ok).toBe(true);
    expect(codes(manifest, 0)).not.toContain('PDF_PAGE_SIZE');
    expect(manifest.pages[0]?.layout).toBe('cover');
    expect(manifest.pages[1]?.layout).toBe('toc');
    // The paper that comes out: every page of the PDF is A4 turned.
    const pdf = zip['document.pdf'] ?? new Uint8Array();
    expect(countPdfPages(pdf)).toBe(manifest.pages.length);
    expect(Buffer.from(pdf).toString('latin1')).toMatch(/\/MediaBox \[0 0 841\.9\d* 594\.9\d*\]/);
    expect(turnedPages(pdfPageBoxes(pdf), { width: 794, height: 1123 })).toEqual(manifest.pages.map((_, at) => at + 1));
    // What the files say of their own pages, read back once they were built.
    expect(manifest.printed).toEqual([
      { format: 'docx', width: expect.closeTo(1122.5, 0), height: expect.closeTo(793.7, 0) },
      { format: 'pdf', pages: manifest.pages.length, width: expect.closeTo(1122.6, 0), height: expect.closeTo(793.3, 0) },
    ]);
    const size = /<w:pgSz\b[^>]*>/.exec(xmlText(office(zip, 'document.docx')['word/document.xml'] ?? new Uint8Array()))?.[0] ?? '';
    expect(size).toContain('w:w="16838"');
    expect(size).toContain('w:orient="landscape"');
    // Slides the size of the turned page, so no page is stretched or letterboxed.
    const pptx = office(zip, 'document.pptx');
    expect(slideSize(pptx)).toEqual({ cx: Math.round(1123 * 914400 / 96), cy: Math.round(794 * 914400 / 96) });
    expect(slideFiles(pptx)).toHaveLength(manifest.pages.length);
  }, 120_000);

  it('is turned wherever the document says so on itself, not only through compose', async () => {
    const written = flow.replace('data-kind="document"', 'data-kind="document" data-orientation="landscape"');
    expect(sanitizeDocument(written).spec.orientation).toBe('landscape');
    const { manifest, zip } = await render(written, ['pdf']);
    expect(manifest.page_size).toEqual({ width: 1123, height: 794 });
    expect(manifest.health.ok).toBe(true);
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(manifest.pages.length);
  }, 120_000);
});

describe('render documents: what compose produces for a document', () => {
  it('is a flow that names its chapters, with a cover and a contents page in front', () => {
    const composed = composeDocument({ content: report(), kind: 'document' });
    expect(composed.pages.map((item) => item.layout)).toEqual(['cover', 'toc', 'flow', 'flow', 'flow', 'flow', 'flow']);
    expect(composed.decisions.at(-1)?.why).toMatch(/分页为 A4/);
    expect(composed.html).toMatch(/<html[^>]*data-kind="document"/);
    expect(sanitizeDocument(composed.html).html).toBe(composed.html);
  });
});
