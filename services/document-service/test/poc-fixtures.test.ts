/**
 * The prototype's real model answers, kept as fixtures: the ones it had to repair or
 * refuse, and the ones it accepted. Each goes through this service the way the main
 * service would send it. The template-path answers are from the prototype's runs 1
 * and 3; the page-by-page deck and the chart page are its own regression samples.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parse, serialize } from 'parse5';
import { withCsp, type BrowserManager } from '../src/browser/manager.js';
import { composeDocument } from '../src/document/compose.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { DESIGN_CLASSES, MIN_FONT_PX } from '../src/design/constants.js';
import { type ServiceError } from '../src/errors.js';
import { measurePage } from '../src/inpage/health.js';
import { Renderer } from '../src/render/render.js';
import { fixture, isStrictJson, stopTestBrowser, testBrowser } from './helpers.js';

/** The prototype's answer inside an optional code fence. */
const deckOf = (text: string): { theme: string; slides: Array<Record<string, unknown>> } => {
  const json = text.replace(/^```[a-z]*\s*\n/, '').replace(/\n?```\s*$/, '');
  return JSON.parse(json) as { theme: string; slides: Array<Record<string, unknown>> };
};

const refusal = (content: string): ServiceError => {
  try {
    composeDocument({ content });
  } catch (err) {
    return err as ServiceError;
  }
  throw new Error('expected the content to be refused');
};

let browser: BrowserManager;
let renderer: Renderer;

beforeAll(() => {
  browser = testBrowser();
  renderer = new Renderer(browser);
});
afterAll(stopTestBrowser);

describe('the prototype: template-path answers', () => {
  it('run 1: a deck wrapped in a code fence is composed as it is', () => {
    const text = fixture('poc/fenced-deck.txt');
    expect(text.startsWith('```json')).toBe(true);
    const deck = deckOf(text);
    const contentPages = deck.slides.filter((slide) => slide.layout !== 'cover').length;
    const result = composeDocument({ content: text });
    // The cover the model wrote, its content pages, and a contents page because there are five or more of them.
    expect(result.pages.map((page) => page.layout)).toEqual(['cover', 'toc', ...Array.from({ length: contentPages }, () => expect.stringMatching(/./) as unknown as string)].map((layout, i) => (i < 2 ? layout : result.pages[i]?.layout)));
    expect(result.pages).toHaveLength(deck.slides.length + 1);
    expect(result.recovered.theme).toBe(deck.theme);
    expect(result.recovered.changes).toBeNull();
    for (const slide of deck.slides) if (typeof slide.title === 'string') expect(result.html).toContain(slide.title);
    expect(result.warnings.filter((warning) => /代码块|fence/.test(warning))).toEqual([]);
  });

  it("the prototype's regression sample: one slide object is never closed before the next starts", () => {
    const text = fixture('poc/revise-missing-brace.txt');
    expect(isStrictJson(text)).toBe(false);
    const result = composeDocument({ content: text });
    expect(result.warnings.join(' ')).toMatch(/缺少闭合括号，已自动补齐/);
    // A revision says what it changed; that text is passed through for the caller to show.
    expect(result.recovered.changes).toMatch(/数据|版面/);
    expect(result.pages.map((page) => page.title)).toEqual(['企业知识库平台三个月试点总结', '目录', '为什么要建企业知识库', '试点范围与实施节奏', '增长总览：活跃与内容双升', '关键指标显著改善', '试点前后关键指标对比', '试点中的经验与问题', '下一步推广计划', '总结']);
    // The sample kept here is the prototype's own file, answer for answer.
    const broken = JSON.parse(fixture('poc/revise-broken.json')) as { log: Array<{ label?: string; content?: string }>; feedback: string };
    expect(broken.log.find((entry) => entry.label === 'revise')?.content).toBe(text);
  });

  it('run 3, first attempt: a revision that closes the deck early and keeps writing is refused, never half-rendered', () => {
    const failure = refusal(fixture('poc/revise-closed-early.txt'));
    expect(failure.status).toBe(422);
    expect(failure.code).toBe('CONTENT_UNUSABLE');
    expect(failure.message).toMatch(/complete JSON object/);
  });

  it('run 3, the retry: accepted, and clean when rendered', async () => {
    const text = fixture('poc/revise-retry.txt');
    expect(isStrictJson(text)).toBe(true);
    const result = composeDocument({ content: text });
    expect(result.recovered.theme).toBe('fresh');
    expect(result.recovered.changes).toBeTruthy();
    expect(result.pages.length).toBeGreaterThanOrEqual(6);
    const { manifest } = await renderer.render({ html: result.html, formats: ['pptx', 'pdf'], screenshot: false });
    expect(manifest.pages).toHaveLength(result.pages.length);
    expect(manifest.health.issues.filter((issue) => issue.code === 'PAGE_FAILED')).toEqual([]);
    // Nothing to fix in it: text-only pages are a remark, not a finding.
    expect(manifest.health.issues.filter((issue) => issue.severity !== 'info')).toEqual([]);
    expect(manifest.health.ok).toBe(true);
  });
});

describe('the prototype: a free-path answer', () => {
  const text = (): string => fixture('poc/free-path-slides.txt');

  it('run 2: ten pages written as HTML inside a JSON wrapper are taken as what they are', () => {
    const deck = JSON.parse(text()) as { theme: string; slides: Array<{ cls: string; html: string }> };
    expect(deck.slides).toHaveLength(10);
    expect(deck.slides[0]?.cls).toBe('cover');

    const clean = sanitizeDocument(text());
    expect(clean.pages).toBe(10);
    expect(clean.spec.theme).toBe(deck.theme);
    expect(clean.removed).toEqual([]);
    expect(clean.repaired).toEqual([]);
    expect(clean.html).toContain('class="page cover"');

    // compose hands such content to the same path, and says what it did.
    const result = composeDocument({ content: text() });
    expect(result.html).toBe(clean.html);
    expect(result.pages).toHaveLength(10);
    expect(result.decisions.map((decision) => decision.why)).toEqual(Array.from({ length: 10 }, () => '模型直接写了这一页的 HTML，去掉不允许的内容后按原样使用'));
    expect(result.warnings).toEqual([]);
    expect(result.recovered.theme).toBe(deck.theme);
    // What the sanitizer removed would be reported, not passed over in silence (the page sits inside a JSON string, so the quotes are escaped).
    const dirty = text().replace("<div class='rule'>", '<script>alert(1)</script><div class=\'rule\' onclick=\\"x()\\">');
    expect(composeDocument({ content: dirty }).warnings.join(' ')).toMatch(/第 1 页去掉了 tag:script/);
  });

  it('the deck renders in every format and its health is reported as it is found', async () => {
    const { html } = composeDocument({ content: text() });
    const { manifest } = await renderer.render({ html, formats: ['pptx', 'pptx-images', 'docx', 'pdf'], screenshot: true });
    expect(manifest.pages).toHaveLength(10);
    expect(manifest.health.issues.filter((issue) => issue.code === 'PAGE_FAILED' || issue.code === 'CAPTURE_FAILED')).toEqual([]);
    for (const page of manifest.pages) expect(page.file).not.toBeNull();
    // What the prototype saw in this deck: report it here, do not hide it.
    expect(manifest.health.issues.filter((issue) => ['OVERFLOW', 'OVERLAP'].includes(issue.code)).map((issue) => `${issue.page}/${issue.code}`)).toEqual([]);
  });
});

describe('the prototype: the chart-overlap sample', () => {
  it('three overlaps on one page and none on the other nine', async () => {
    // The prototype marks its pages as `div.slide`; the health check addresses `section.page`.
    const toPages = (html: string): string => {
      const visit = (node: { tagName?: string; attrs?: Array<{ name: string; value: string }>; childNodes?: unknown[]; content?: { childNodes?: unknown[] } }): void => {
        if (node.tagName === 'div' && node.attrs?.some((attr) => attr.name === 'class' && attr.value.split(/\s+/).includes('slide'))) {
          node.tagName = 'section';
          for (const attr of node.attrs) if (attr.name === 'class') attr.value = attr.value.split(/\s+/).map((name) => (name === 'slide' ? 'page' : name)).join(' ');
        }
        for (const child of (node.childNodes ?? []) as Parameters<typeof visit>[0][]) visit(child);
        if (node.content) for (const child of (node.content.childNodes ?? []) as Parameters<typeof visit>[0][]) visit(child);
      };
      const document = parse(html) as unknown as Parameters<typeof visit>[0];
      visit(document);
      return serialize(document as never);
    };
    const { page, close } = await browser.openPage({ viewport: { width: 1280, height: 720 }, deviceScaleFactor: 1 });
    try {
      // Loaded with its own stylesheet, as the prototype rendered it.
      await page.setContent(withCsp(toPages(fixture('poc/chart-overlap.html'))), { waitUntil: 'load' });
      const count = await page.evaluate(() => document.querySelectorAll('section.page').length);
      expect(count).toBe(10);
      const overlaps: number[] = [];
      for (let index = 0; index < count; index++) {
        await page.evaluate((at) => {
          const section = document.querySelectorAll<HTMLElement>('section.page')[at];
          if (section) window.scrollTo(0, section.getBoundingClientRect().top + window.scrollY);
        }, index);
        const measured = await page.evaluate(measurePage, { index, minFontPx: MIN_FONT_PX.slides, classes: [...DESIGN_CLASSES] });
        overlaps.push(measured.overlaps.length);
        for (const overlap of measured.overlaps) expect(overlap.aText.length).toBeGreaterThan(0);
      }
      expect(overlaps).toEqual([0, 0, 0, 0, 3, 0, 0, 0, 0, 0]);
    } finally {
      await close();
    }
  });
});
