/**
 * /v1/render for slides, in the real browser: a fixed three-page fixture with a
 * deliberate overflow and a deliberate overlapping pair. The manifest must
 * report exactly those, and the four files must open with the fixture's text.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import type { BrowserManager } from '../src/browser/manager.js';
import { composeDocument } from '../src/document/compose.js';
import { ServiceError } from '../src/errors.js';
import { countPdfPages } from '../src/render/pdf.js';
import { Renderer } from '../src/render/render.js';
import type { Manifest } from '../src/render/contract.js';
import { docxParagraphs, fixture, pngSize, readZip, slideFiles, slideSize, slideTexts, stopTestBrowser, testBrowser, textBoxes, xmlText, type ZipEntries } from './helpers.js';

const PNG_SIGNATURE = [137, 80, 78, 71, 13, 10, 26, 10];
const SLIDE_EMU = { cx: 12192000, cy: 6858000 };

let browser: BrowserManager;
let renderer: Renderer;
const html = fixture('three-pages.html');

interface Outcome {
  zip: ZipEntries;
  manifest: Manifest;
  names: string[];
}

const render = async (request: Record<string, unknown>): Promise<Outcome> => {
  const result = await renderer.render({ html: request.html ?? html, formats: request.formats, dpi: request.dpi, screenshot: request.screenshot, vary: request.vary });
  const zip = readZip(result.zip);
  return { zip, manifest: result.manifest, names: Object.keys(zip) };
};

async function expectError(request: Record<string, unknown>, status: number, code: string): Promise<ServiceError> {
  try {
    await render(request);
  } catch (err) {
    expect(err).toBeInstanceOf(ServiceError);
    const failure = err as ServiceError;
    expect(failure.status).toBe(status);
    expect(failure.code).toBe(code);
    return failure;
  }
  throw new Error(`expected ${code}, but the render succeeded`);
}

const codesOf = (manifest: Manifest, page: number): string[] => manifest.health.issues.filter((issue) => issue.page === page).map((issue) => issue.code);

beforeAll(() => {
  browser = testBrowser();
  renderer = new Renderer(browser);
});

afterAll(stopTestBrowser);

describe('render slides: the ZIP and its manifest', () => {
  it('returns the manifest first, then the pages and the four files, each listed with its size', async () => {
    const { zip, manifest, names } = await render({ formats: ['pptx', 'pptx-images', 'docx', 'pdf'] });
    expect(names[0]).toBe('manifest.json');
    for (const file of ['document.pptx', 'document-images.pptx', 'document.docx', 'document.pdf', 'pages/001.png', 'pages/002.png', 'pages/003.png']) expect(names).toContain(file);
    expect(names).toHaveLength(8);
    expect(manifest.files.map((file) => file.path)).toEqual(names.slice(1));
    for (const file of manifest.files) {
      expect(file.bytes).toBe(zip[file.path]?.byteLength);
      expect(file.pages).toBe(['pptx', 'pptx-images', 'pdf'].includes(file.format) ? 3 : undefined);
    }
    expect(manifest.kind).toBe('slides');
    expect(manifest.page_size).toEqual({ width: 1280, height: 720 });
    expect(manifest.thresholds).toEqual({ char_limit: 220, min_font_px: 14, empty_page_chars: 20 });
    expect(manifest.service_version).toMatch(/^\d+\.\d+\.\d+$/);
    expect(manifest.removed).toEqual([]);
    expect(manifest.repaired).toEqual([]);
    expect(manifest.blocked).toEqual([]);
    expect(manifest.timings_ms.measure).toBeGreaterThan(0);
  });

  it('writes one record per page, numbered from 1', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    expect(manifest.pages.map((page) => page.index)).toEqual([1, 2, 3]);
    expect(manifest.pages.map((page) => page.layout)).toEqual(['bullets', 'bullets', 'stats']);
    expect(manifest.pages.map((page) => page.title)).toEqual(['季度工作回顾', '内容过多的一页', '大数字放错内容']);
    expect(manifest.pages.map((page) => page.file)).toEqual(['pages/001.png', 'pages/002.png', 'pages/003.png']);
    for (const page of manifest.pages) {
      expect(page.width).toBe(1280);
      expect(page.height).toBe(720);
      expect(page.density).toBe(Math.round((page.chars / 220) * 100) / 100);
      expect(page.empty).toBe(false);
      expect(page.raw_json).toBe(false);
      expect(page.error).toBeNull();
      expect(page.has).toEqual({ image: false, table: false, chart: false, cards: page.index === 3 });
    }
  });

  it('reads the character count from the page, not from the markup', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    // Title (6) and three bullets (9 + 9 + 10); the running header and page number are not counted.
    expect(manifest.pages[0]?.chars).toBe(34);
    expect(manifest.pages[1]?.chars).toBeGreaterThan(500);
  });
});

describe('render slides: health comes from the real layout', () => {
  it('reports the deliberate overflow on page 2 and nothing on the clean page', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    const [clean, crowded] = manifest.pages;
    expect(clean?.overflows).toEqual([]);
    expect(clean?.overlaps).toEqual([]);
    expect(crowded?.overflows.length).toBeGreaterThan(0);
    for (const item of crowded?.overflows ?? []) {
      expect(item.kind).toBe('page-edge');
      expect(item.by).toBeGreaterThan(0);
      expect(item.selector).toMatch(/ul\.bullets > li:nth-child\(\d+\)/);
      expect(item.text).toMatch(/^第(十一|十二|十三)条要点/);
    }
    // The overflow is listed worst first and names the element that is actually cut.
    const worst = crowded?.overflows[0];
    expect(worst?.text).toMatch(/^第十三条要点/);
    expect(codesOf(manifest, 1)).toEqual(['TEXT_ONLY']);
    expect(codesOf(manifest, 2)).toContain('OVERFLOW');
    expect(codesOf(manifest, 2)).toContain('TOO_DENSE');
    expect(manifest.health.issues.find((issue) => issue.code === 'TOO_DENSE')?.severity).toBe('warning');
  });

  it('reports the deliberate overlapping pair on page 3', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    const page = manifest.pages[2];
    expect(page?.overlaps.length).toBeGreaterThanOrEqual(2);
    const first = page?.overlaps[0];
    expect(first?.kind).toBe('text-shape');
    expect(first?.a).toBe('div.page-body > div.stats > div.stat:nth-child(1) > b');
    expect(first?.b).toBe('div.page-body > div.stats > div.stat:nth-child(2)');
    expect(first?.aText).toMatch(/^本季度累计完成知识库一期建设/);
    expect(first?.w).toBeGreaterThan(100);
    expect(first?.h).toBeGreaterThan(20);
    const issues = manifest.health.issues.filter((issue) => issue.page === 3 && issue.code === 'OVERLAP');
    expect(issues.length).toBeGreaterThanOrEqual(2);
    for (const issue of issues) expect(issue.severity).toBe('error');
  });

  it('marks the whole job unhealthy because of the errors, and counts what it reports', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    expect(manifest.health.ok).toBe(false);
    expect(manifest.health.issues.filter((issue) => issue.severity === 'error').every((issue) => issue.page > 0)).toBe(true);
    expect(manifest.health.issues.filter((issue) => issue.severity === 'info').map((issue) => issue.code)).toEqual(['TEXT_ONLY', 'TEXT_ONLY']);
    // Nothing is invented for the clean page.
    expect(manifest.health.issues.filter((issue) => issue.page === 1 && issue.severity !== 'info')).toEqual([]);
  });

  it('an empty page is reported and still exported, never dropped', async () => {
    const source = `<html data-kind="slides"><body><section class="page" data-layout="bullets" data-title="有内容"><div class="page-body"><h2>有内容</h2><ul class="bullets"><li>这一页有正文，而且字数足够多，不算空页。</li><li>第二条要点同样是一句完整的话。</li></ul></div></section><section class="page" data-layout="bullets" data-title="空的"><div class="page-body"><h2>空的</h2></div></section></body></html>`;
    const { manifest, zip } = await render({ html: source, formats: ['pptx', 'pdf'] });
    expect(manifest.pages.map((page) => page.index)).toEqual([1, 2]);
    expect(manifest.pages[1]?.empty).toBe(true);
    expect(manifest.pages[1]?.error).toBeNull();
    const empty = manifest.health.issues.find((issue) => issue.code === 'EMPTY_PAGE');
    expect(empty).toMatchObject({ page: 2, severity: 'error' });
    expect(slideFiles(readZip(zip['document.pptx'] ?? new Uint8Array()))).toHaveLength(2);
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(2);
    expect(zip['pages/002.png']).toBeDefined();
  });

  it('a text slot that shows a raw object is reported with its excerpt', async () => {
    const raw = '{"value":"40分钟","label":"查找耗时","note":"试点前"}';
    const source = `<html data-kind="slides"><body><section class="page" data-layout="bullets" data-title="原始 JSON"><div class="page-body"><h2>关键指标</h2><ul class="bullets"><li>${raw}</li><li>另一条正常的要点，用来把页面撑出足够的字数。</li><li>再加一条正常的要点，让页面不被判成空页。</li></ul></div></section></body></html>`;
    const { manifest } = await render({ html: source, formats: ['pdf'] });
    expect(manifest.pages[0]?.raw_json).toBe(true);
    const issue = manifest.health.issues.find((item) => item.code === 'RAW_JSON');
    expect(issue).toMatchObject({ page: 1, severity: 'error' });
    expect(issue?.detail).toContain('"value":"40分钟"');
  });

  it('the design system never lays out text smaller than the minimum', async () => {
    const { manifest } = await render({ formats: ['pdf'] });
    expect(manifest.health.issues.some((issue) => issue.code === 'TINY_TEXT')).toBe(false);
  });
});

describe('render slides: the four files', () => {
  // The office files are ZIP archives inside the render ZIP: open them before looking inside.
  const office = (zip: ZipEntries, name: string): ZipEntries => readZip(zip[name] ?? new Uint8Array());

  it('editable PowerPoint: one slide per page, the fixture text as runs, no text box wider than the slide', async () => {
    const { zip } = await render({ formats: ['pptx'] });
    const pptx = office(zip, 'document.pptx');
    const files = slideFiles(pptx);
    expect(files).toHaveLength(3);
    const size = slideSize(pptx);
    expect(size).toEqual(SLIDE_EMU);
    const first = xmlText(pptx[files[0] ?? ''] ?? new Uint8Array());
    const texts = slideTexts(first);
    for (const text of ['固定样例：三页', '季度工作回顾', '完成知识库一期建设', '接入 12 个业务系统', '用户满意度达到 96%', '1 / 3']) expect(texts).toContain(text);
    // The bullets come out in reading order, untouched.
    expect(texts.slice(texts.indexOf('完成知识库一期建设'), texts.indexOf('用户满意度达到 96%') + 1)).toEqual(['完成知识库一期建设', '接入 12 个业务系统', '用户满意度达到 96%']);
    let boxes = 0;
    for (const file of files) {
      for (const box of textBoxes(xmlText(pptx[file ?? ''] ?? new Uint8Array()))) {
        boxes++;
        expect(box.cx).toBeGreaterThan(0);
        expect(box.x + box.cx).toBeLessThanOrEqual(size.cx);
        expect(box.x).toBeGreaterThanOrEqual(0);
      }
    }
    expect(boxes).toBeGreaterThan(10);
    // Page 3's first card is a real shape with its label, not a flattened picture.
    expect(slideTexts(xmlText(pptx[files[2] ?? ''] ?? new Uint8Array()))).toContain('建设进度');
    expect(first).not.toContain('<p:pic>');
  });

  it('image PowerPoint: one full-page picture per page', async () => {
    const { zip } = await render({ formats: ['pptx-images'] });
    const deck = office(zip, 'document-images.pptx');
    const files = slideFiles(deck);
    expect(files).toHaveLength(3);
    for (const file of files) expect(xmlText(deck[file ?? ''] ?? new Uint8Array()).match(/<p:pic>/g)).toHaveLength(1);
    expect(Object.keys(deck).filter((name) => /^ppt\/media\/[^/]+$/.test(name))).toHaveLength(3);
  });

  it('Word: native paragraphs carrying the fixture text, one Word page per slide', async () => {
    const { zip } = await render({ formats: ['docx'] });
    const docx = office(zip, 'document.docx');
    const paragraphs = docxParagraphs(docx);
    for (const text of ['季度工作回顾', '完成知识库一期建设', '接入 12 个业务系统', '用户满意度达到 96%', '内容过多的一页', '大数字放错内容']) expect(paragraphs).toContain(text);
    // Nothing lost in translation: every bullet of the crowded page is in the Word file, including the ones the slide clipped.
    const ordinals = ['一', '二', '三', '四', '五', '六', '七', '八', '九', '十', '十一', '十二', '十三'];
    for (const ordinal of ordinals) expect(paragraphs.some((line) => line.startsWith(`第${ordinal}条要点`))).toBe(true);
    const document = xmlText(docx['word/document.xml'] ?? new Uint8Array());
    // The second and the third slide each open a new Word page.
    expect(document.match(/pageBreakBefore/g)).toHaveLength(2);
    // Big-number cards become a Word table.
    expect(document.match(/<w:tbl>/g)).toHaveLength(1);
    expect(paragraphs).toContain('建设进度');
  });

  it('PDF: starts with %PDF, one page per slide, each the size of the slide', async () => {
    const { zip } = await render({ formats: ['pdf'] });
    const pdf = zip['document.pdf'] ?? new Uint8Array();
    expect([...pdf.subarray(0, 8)]).toEqual([37, 80, 68, 70, 45, 49, 46, 52]);
    expect(Buffer.from(pdf.subarray(0, 8)).toString('latin1')).toBe('%PDF-1.4');
    expect(countPdfPages(pdf)).toBe(3);
    expect(Buffer.from(pdf).toString('latin1')).toMatch(/\/MediaBox \[0 0 960 540\]/);
  });

  it('page images are PNGs of 1280×720 at 96 dpi and of 2560×1440 at 192 dpi', async () => {
    const normal = await render({ formats: ['pdf'] });
    expect([...normal.zip['pages/001.png']?.subarray(0, 8) ?? []]).toEqual(PNG_SIGNATURE);
    expect(pngSize(normal.zip['pages/001.png'] ?? new Uint8Array())).toEqual({ width: 1280, height: 720 });
    expect(pngSize(normal.zip['pages/003.png'] ?? new Uint8Array())).toEqual({ width: 1280, height: 720 });
    const large = await render({ formats: ['pdf'], dpi: 192 });
    expect(pngSize(large.zip['pages/001.png'] ?? new Uint8Array())).toEqual({ width: 2560, height: 1440 });
    // The scale changes the image only: layout is still measured in CSS pixels.
    expect(large.manifest.pages[0]?.width).toBe(1280);
    expect(large.manifest.pages[0]?.chars).toBe(normal.manifest.pages[0]?.chars);
  });

  it('without screenshots the images are left out and the page record says so', async () => {
    const { names, manifest } = await render({ formats: ['pdf'], screenshot: false });
    expect(names).toEqual(['manifest.json', 'document.pdf']);
    expect(manifest.pages.every((page) => page.file === null)).toBe(true);
    // The image deck still gets its pictures: they are what it is made of.
    const deck = await render({ formats: ['pptx-images'], screenshot: false });
    expect(deck.names).toEqual(['manifest.json', 'document-images.pptx']);
    const images = office(deck.zip, 'document-images.pptx');
    expect(slideFiles(images)).toHaveLength(3);
    expect(xmlText(images[slideFiles(images)[0] ?? ''] ?? new Uint8Array()).match(/<p:pic>/g)).toHaveLength(1);
  });

  it('asking for one format yields that file and nothing else', async () => {
    const { names, manifest } = await render({ formats: ['docx'], screenshot: false });
    expect(names).toEqual(['manifest.json', 'document.docx']);
    expect(manifest.files).toEqual([{ format: 'docx', path: 'document.docx', bytes: manifest.files[0]?.bytes }]);
  });
});

describe('render slides: input is never trusted', () => {
  it('cleans the input before it reaches the browser and says what it removed', async () => {
    const source = `<html data-kind="slides"><body><section class="page" data-layout="bullets" data-title="带攻击的页"><div class="page-body"><h2>带攻击的页</h2><script>alert(1)</script><ul class="bullets"><li onclick="alert(1)">第一条正常的要点</li><li><a href="javascript:alert(1)">第二条正常的要点</a></li><li><img src="http://127.0.0.1:9/x.png" alt="外链图片">第三条正常的要点</li></ul></div></section></body></html>`;
    const { manifest } = await render({ html: source, formats: ['pdf'] });
    const removed = manifest.removed.map((item) => item.what);
    expect(removed).toEqual(expect.arrayContaining(['tag:script', 'attr:onclick', 'url:href', 'url:src']));
    expect(manifest.blocked).toEqual([]);
    expect(codesOf(manifest, 0)).toContain('SANITIZER_REMOVED');
    expect(codesOf(manifest, 0)).not.toContain('NETWORK_BLOCKED');
    expect(manifest.pages).toHaveLength(1);
  });

  it('repairs unbalanced tags in the input and reports the repair', async () => {
    const source = `<html data-kind="slides"><body><section class="page" data-layout="bullets" data-title="没闭合"><div class="page-body"><h2>没闭合</h2><ul class="bullets"><li>要点一<li>要点二</div></section></body></html>`;
    const { manifest } = await render({ html: source, formats: ['pdf'] });
    expect(manifest.repaired.map((item) => item.what)).toEqual(expect.arrayContaining(['closed:li']));
    expect(codesOf(manifest, 0)).toContain('SANITIZER_REPAIRED');
    expect(manifest.pages[0]?.error).toBeNull();
  });

  it('refuses a truncated document instead of rendering the pages that happened to survive', async () => {
    const failure = await expectError({ html: html.slice(0, html.length - 400), formats: ['pdf'] }, 422, 'TRUNCATED');
    expect(failure.detail).toEqual(expect.objectContaining({ page: expect.any(Number) }));
  });

  it.each([
    ['an unknown format', { formats: ['xlsx'] }, 'INVALID_FORMATS'],
    ['no format', { formats: [] }, 'INVALID_FORMATS'],
    ['dpi out of range', { formats: ['pdf'], dpi: 12 }, 'INVALID_DPI'],
    ['html that is not a string', { html: { page: 1 }, formats: ['pdf'] }, 'INVALID_HTML'],
  ])('%s is refused with 400 %s', async (_name, request, code) => {
    await expectError(request, 400, code);
  });

  it('refuses a document with more pages than one job may render', async () => {
    const page = '<section class="page"><div class="page-body"><p>占位</p></div></section>';
    await expectError({ html: `<html data-kind="slides"><body>${page.repeat(201)}</body></html>`, formats: ['pdf'] }, 422, 'TOO_MANY_PAGES');
  }, 120_000);
});

describe('render slides: the look, beyond overflow and overlap', () => {
  // The office files are ZIP archives inside the render ZIP: open them before looking inside.
  const office = (zip: ZipEntries, name: string): ZipEntries => readZip(zip[name] ?? new Uint8Array());

  it('a deck that is one list after another is told apart from a varied one: a remark, never a defect', async () => {
    const list = (layout: string, i: number): string => `<section class="page" data-layout="${layout}" data-title="第 ${i + 1} 页"><div class="page-body"><h2>第 ${i + 1} 页</h2><ul class="bullets"><li>${'这一页的正文说明文字，内容足够成页，也足够不算空页。'.repeat(2)}</li><li>第二条要点同样是一句完整的话，用来让页面有足够的文字。</li></ul></div></section>`;
    const deck = (layouts: string[]): string => `<html data-kind="slides"><body>${layouts.map(list).join('')}</body></html>`;
    const flat = await render({ html: deck(['bullets', 'bullets', 'bullets', 'bullets']), formats: ['pdf'] });
    expect(flat.manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([
      expect.objectContaining({ page: 0, severity: 'info', detail: expect.stringMatching(/^4 content pages in a row are laid out the same way \(bullets\)/) }),
    ]);
    // Clean as each page is, the remark does not make the deck unhealthy.
    expect(flat.manifest.health.issues.filter((issue) => issue.severity === 'error')).toEqual([]);
    expect(flat.manifest.health.ok).toBe(true);
    const varied = await render({ html: deck(['bullets', 'table', 'bullets', 'stats']), formats: ['pdf'] });
    expect(varied.manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([]);
    // A short deck cannot be monotonous.
    const short = await render({ html: deck(['bullets', 'bullets']), formats: ['pdf'] });
    expect(short.manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([]);
  });

  it('a process, an architecture and a comparison are drawn as such, are clean, and reach the editable file with their arrows and icons', async () => {
    const composed = composeDocument({
      toc: false,
      style: { theme: 'fresh' }, // This theme keeps the three editable discs checked below.
      content: {
        title: '方案说明',
        slides: [
          { title: '实施路径', layout: 'process', steps: [{ title: '需求调研', desc: '梳理业务场景' }, { title: '知识接入', desc: '迁移文档' }, { title: '试点运行', desc: '验证效果' }] },
          { title: '系统架构', layout: 'architecture', layers: [{ name: '应用层', items: ['智能问答', '智能搜索'] }, { name: '数据层', items: ['知识库', '向量库'] }] },
          { title: '方案对比', layout: 'compare', table: { header: ['对比项', '传统方式', '本方案'], rows: [['查找方式', '逐个翻找', '一句话提问']] } },
          { title: '核心指标', layout: 'stats', stats: [{ value: '40分钟', label: '查找耗时', icon: 'clock' }] },
        ],
      },
    });
    const { zip, manifest } = await render({ html: composed.html, formats: ['pptx', 'pdf'] });
    expect(manifest.pages.map((page) => page.layout)).toEqual(['cover', 'process', 'architecture', 'compare', 'stats']);
    expect(manifest.health.issues.filter((issue) => issue.severity !== 'info')).toEqual([]);
    // A diagram is something visual: none of these pages is "text only".
    expect(manifest.health.issues.filter((issue) => issue.code === 'TEXT_ONLY')).toEqual([]);
    expect(manifest.pages.slice(1).every((page) => page.has.cards)).toBe(true);

    const deck = office(zip, 'document.pptx');
    const files = slideFiles(deck);
    expect(files).toHaveLength(5);
    const process = xmlText(deck[files[1] ?? ''] ?? new Uint8Array());
    // Two arrows between three steps, each a block arrow a reader of the file can move and recolour.
    expect(process.match(/prstGeom prst="rightArrow"/g)).toHaveLength(2);
    for (const text of ['需求调研', '知识接入', '试点运行']) expect(slideTexts(process)).toContain(text);
    expect(process).not.toContain('→');
    // The cover's three discs are circles, not a picture. (The rule under the title is a pill, which is written
    // as an ellipse too, a flat one: only shapes at least a million EMU wide are counted.)
    const circles = (slide: string): number => slide.split('<p:sp>').filter((shape) => /prst="ellipse"/.test(shape) && /<a:ext cx="\d{7,}"/.test(shape)).length;
    expect(circles(xmlText(deck[files[0] ?? ''] ?? new Uint8Array()))).toBe(3);
    // Every icon is a picture in the file: one in the process, one in the architecture, one on the card.
    const pictures = files.slice(1).reduce((sum, file) => sum + (xmlText(deck[file ?? ''] ?? new Uint8Array()).match(/<p:pic>/g) ?? []).length, 0);
    expect(pictures).toBeGreaterThanOrEqual(3);
    expect(Object.keys(deck).filter((name) => /^ppt\/media\/[^/]+\.png$/.test(name)).length).toBeGreaterThanOrEqual(3);
  });

  it('a deck asked for as ten pages comes out as ten: a cover and nine pages, with no contents page', async () => {
    const composed = composeDocument({
      pages: 10,
      content: {
        title: '企业AI知识库与智能办公解决方案',
        slides: Array.from({ length: 9 }, (_, i) => ({ title: `第${i + 1}页`, bullets: [`第${i + 1}页的第一条要点`, `第${i + 1}页的第二条要点`] })),
      },
    });
    const { zip, manifest } = await render({ html: composed.html, formats: ['pptx', 'pdf'] });
    expect(manifest.pages).toHaveLength(10);
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(10);
    expect(slideFiles(office(zip, 'document.pptx'))).toHaveLength(10);
    expect(manifest.health.issues.filter((issue) => issue.severity === 'error')).toEqual([]);
  });
});

describe('render slides: laid out differently without a model, and titled alike', () => {
  // The office files are ZIP archives inside the render ZIP: open them before looking inside.
  const office = (zip: ZipEntries, name: string): ZipEntries => readZip(zip[name] ?? new Uint8Array());
  const points = (i: number): string[] => [`第${i + 1}页的第一条要点`, `第${i + 1}页的第二条要点`, `第${i + 1}页的第三条要点`];
  const words = (deck: ZipEntries, file: string | undefined): string[] => slideTexts(xmlText(deck[file ?? ''] ?? new Uint8Array()));

  it('a deck of one list after another, asked to vary, becomes lists and cards by the system alone; unasked, it is what it was', async () => {
    const composed = composeDocument({ toc: false, content: { title: '企业知识库试点汇报', slides: Array.from({ length: 8 }, (_, i) => ({ title: `第${i + 1}页`, bullets: points(i) })) } });
    // As it comes it reads as one list after another, and nothing is laid out differently.
    const asItComes = await render({ html: composed.html, formats: ['pdf'] });
    expect(asItComes.manifest.pages.map((page) => page.layout)).toEqual(['cover', ...Array.from({ length: 8 }, () => 'bullets')]);
    expect(asItComes.manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toHaveLength(1);
    expect(asItComes.manifest).not.toHaveProperty('relaid');
    const { zip, manifest } = await render({ html: composed.html, formats: ['pptx', 'pdf'], vary: true });
    expect(manifest.pages.map((page) => page.layout)).toEqual(['cover', 'bullets', 'bullets', 'two-column', 'two-column', 'bullets', 'two-column', 'bullets', 'bullets']);
    expect(manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([]);
    // The real layout finds nothing wrong with the pages the system laid out, and they hold cards.
    expect(manifest.health.issues.filter((issue) => issue.severity !== 'info')).toEqual([]);
    for (const page of manifest.pages.filter((_, at) => [3, 4, 6].includes(at))) {
      expect(page.overflows).toEqual([]);
      expect(page.overlaps).toEqual([]);
      expect(page.has.cards).toBe(true);
    }
    expect(manifest.relaid?.map((item) => [item.page, item.from, item.to])).toEqual([[4, 'bullets', 'two-column'], [5, 'bullets', 'two-column'], [7, 'bullets', 'two-column']]);
    // Every word of every page reached the editable file, one slide per page.
    const deck = office(zip, 'document.pptx');
    const files = slideFiles(deck);
    expect(files).toHaveLength(9);
    for (let i = 0; i < 8; i++) {
      const texts = words(deck, files[i + 1]);
      for (const text of [`第${i + 1}页`, ...points(i)]) expect(texts, `page ${i + 2}`).toContain(text);
    }
  }, 120_000);

  it('what the points are is drawn: steps a process, dates a timeline, layers an architecture, each clean in the real layout', async () => {
    const composed = composeDocument({
      toc: false,
      content: {
        title: '实施方案',
        slides: [
          { title: '推进步骤', bullets: ['第一步：梳理业务场景', '第二步：接入知识文档', '第三步：试点验证效果', '第四步：全面推广'] },
          { title: '工作目标', bullets: ['提升查找效率', '回答有据可查', '降低沟通成本'] },
          { title: '季度安排', bullets: ['2026年Q1：完成需求调研', '2026年Q2：接入首批文档', '2026年Q3：试点运行', '2026年Q4：全面推广'] },
          { title: '保障措施', bullets: ['成立专项小组', '明确责任分工', '每周通报进展'] },
          { title: '系统组成', bullets: ['应用层：智能问答、智能搜索、知识门户', '数据层：知识库、向量库、元数据', '基础设施层：计算、存储、网络'] },
          { title: '工作要求', bullets: ['目标：三个月内上线知识库', '范围：覆盖六个业务部门', '方式：先试点再推广', '成果：查找时间缩短一半'] },
        ],
      },
    });
    expect(composed.pages.map((page) => page.layout)).toEqual(['cover', ...Array.from({ length: 6 }, () => 'bullets')]);
    const { zip, manifest } = await render({ html: composed.html, formats: ['pptx', 'pdf'], vary: true });
    expect(manifest.pages.map((page) => page.layout)).toEqual(['cover', 'process', 'bullets', 'timeline', 'bullets', 'architecture', 'bullets']);
    expect(manifest.health.issues.filter((issue) => issue.severity !== 'info')).toEqual([]);
    expect(manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([]);
    expect(manifest.relaid?.map((item) => [item.page, item.to])).toEqual([[2, 'process'], [4, 'timeline'], [6, 'architecture']]);
    // The drawings are real in the file: arrows between the steps, and every word on its page.
    const deck = office(zip, 'document.pptx');
    const files = slideFiles(deck);
    expect(xmlText(deck[files[1] ?? ''] ?? new Uint8Array()).match(/prstGeom prst="rightArrow"/g)).toHaveLength(3);
    for (const text of ['第一步', '梳理业务场景', '第四步', '全面推广']) expect(words(deck, files[1])).toContain(text);
    for (const text of ['2026年Q1', '完成需求调研', '2026年Q4', '全面推广']) expect(words(deck, files[3])).toContain(text);
    for (const text of ['应用层', '智能问答', '知识门户', '基础设施层', '计算', '网络']) expect(words(deck, files[5])).toContain(text);
  }, 120_000);

  it('a deck a model wrote as one list after another is re-laid the same way', async () => {
    const list = (i: number): string => `<section class="page" data-layout="bullets" data-title="第 ${i + 1} 页">\n<div class="page-body"><h2>第 ${i + 1} 页</h2><ul class="bullets">\n<li>第 ${i + 1} 页的第一条要点</li>\n<li>第 ${i + 1} 页的第二条要点</li>\n</ul></div>\n</section>`;
    const html = `<html data-kind="slides" data-title="模型写的汇报"><body>\n<section class="page cover" data-layout="cover" data-title="模型写的汇报"><div class="page-body"><h1>模型写的汇报</h1></div></section>\n${Array.from({ length: 5 }, (_, i) => list(i)).join('\n')}\n</body></html>`;
    const { manifest } = await render({ html, formats: ['pdf'], vary: true });
    // The third page of the run of five is laid out as cards, then one nearer the front: three lists in five are not seven in ten.
    expect(manifest.pages.map((page) => page.layout)).toEqual(['cover', 'bullets', 'two-column', 'two-column', 'bullets', 'bullets']);
    expect(manifest.health.issues.filter((issue) => issue.code === 'MONOTONOUS')).toEqual([]);
    expect(manifest.health.issues.filter((issue) => issue.severity !== 'info')).toEqual([]);
  }, 120_000);

  it('the same title on page after page is reported with its pages; pages titled after themselves are not', async () => {
    const deck = (titles: string[]): string => `<html data-kind="slides"><body>${titles.map((title) => `<section class="page" data-layout="bullets" data-title="${title}"><div class="page-body"><h2>${title}</h2><ul class="bullets"><li>${'这一页的正文说明文字，内容足够成页，也足够不算空页。'.repeat(2)}</li><li>第二条要点同样是一句完整的话，用来让页面有足够的文字。</li></ul></div></section>`).join('')}</body></html>`;
    const titled = async (titles: string[]): Promise<Manifest> => (await render({ html: deck(titles), formats: ['pdf'] })).manifest;
    const alike = await titled(['项目背景', '项目背景', '项目背景', '项目背景', '下一步计划']);
    expect(alike.health.issues.filter((issue) => issue.code === 'SAME_TITLE')).toEqual([
      expect.objectContaining({ page: 0, severity: 'info', pages: [1, 2, 3, 4], detail: '4 of 5 titled content pages carry the same title "项目背景": pages 1, 2, 3, 4; a page is titled after what it alone says' }),
    ]);
    // A remark for the caller: the pages themselves are sound.
    expect(alike.health.ok).toBe(true);
    // Two pages to a title is a section of two; spaces and letter case do not tell two titles apart.
    expect((await titled(['项目背景', '项目背景', '下一步计划', '下一步计划', '保障措施'])).health.issues.filter((issue) => issue.code === 'SAME_TITLE')).toEqual([]);
    expect((await titled(['项目背景', '现状', '问题', '方案', '计划'])).health.issues.filter((issue) => issue.code === 'SAME_TITLE')).toEqual([]);
    const cased = await titled(['Risk', 'risk ', 'RISK', '计划']);
    expect(cased.health.issues.filter((issue) => issue.code === 'SAME_TITLE')).toHaveLength(1);
    // A cover and a contents page are not content, however they are titled.
    const withFront = await render({ html: composeDocument({ toc: true, content: { title: '目录', slides: [{ title: '一', bullets: ['要点一'] }, { title: '二', bullets: ['要点二'] }] } }).html, formats: ['pdf'] });
    expect(withFront.manifest.health.issues.filter((issue) => issue.code === 'SAME_TITLE')).toEqual([]);
  }, 120_000);
});

it('changes the cover geometry without rewriting content or adding an eleventh slide', async () => {
  const content = { slides: [
    { layout: 'cover', title: '知识库试点复盘', kicker: '合成测试' },
    ...Array.from({ length: 9 }, (_, i) => ({ title: `试点任务 ${i + 1}`, bullets: ['逐项核对试点成员的资料范围', '保留制度原文与批准日期以备复查'] })),
  ] };
  const covers: string[] = [];
  const versions: string[][] = [];
  for (const theme of ['navy', 'fresh', 'dark']) {
    const composed = composeDocument({ content, toc: false, style: { theme } });
    const { zip, manifest } = await render({ html: composed.html, formats: ['pptx', 'pdf'], screenshot: false });
    const deck = readZip(zip['document.pptx'] ?? new Uint8Array());
    const slides = slideFiles(deck).map((name) => xmlText(deck[name] ?? new Uint8Array()));
    expect(slides).toHaveLength(10);
    expect(countPdfPages(zip['document.pdf'] ?? new Uint8Array())).toBe(10);
    expect(manifest.files.map((entry) => entry.pages)).toEqual([10, 10]);
    expect(manifest.health.issues.filter((issue) => issue.severity === 'error')).toEqual([]);
    const text = slides.map((slide) => slideTexts(slide).join(''));
    content.slides.forEach((slide, i) => expect(text[i]).toContain(slide.title));
    if (theme === 'navy') {
      const blocks = (slides[0] ?? '').split('<p:sp>').filter((shape) => /prst="rect"/.test(shape) && /<a:ext cx="\d{7,}" cy="\d{7,}"/.test(shape));
      expect(blocks.length).toBeGreaterThanOrEqual(3);
    }
    versions.push(text);
    covers.push((slides[0]?.match(/<a:(?:off|ext) [^>]*>/g) ?? []).join(''));
  }
  expect(versions[1]).toEqual(versions[0]);
  expect(versions[2]).toEqual(versions[0]);
  expect(new Set(covers).size).toBe(3);
});
