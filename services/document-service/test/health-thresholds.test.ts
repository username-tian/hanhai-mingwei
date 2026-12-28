/**
 * The thresholds the health check judges a page by, read from the real layout:
 * they depend on the page kind. Slides keep the POC's figures (220 characters,
 * 14px on a projected slide). A printed A4 page is judged as print: table text the
 * stylesheet itself sets is never "too small", and a page the paginator filled
 * with text is never "too dense".
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { composeDocument } from '../src/document/compose.js';
import type { DensityId } from '../src/design/constants.js';
import type { Manifest } from '../src/render/contract.js';
import { Renderer } from '../src/render/render.js';
import { stopTestBrowser, testBrowser } from './helpers.js';

/** Exactly 198 characters: five full lines of A4 body text, so six of them fill a page. */
const paragraph = (n: number, length = 198): string => {
  const head = `第${n}段：`;
  const body = '试点前部门文档分散在各自的共享盘和电脑里没有统一入口也没有统一的命名和版本规则抽样统计显示平均查找一份资料需要二十分钟以上跨部门借阅还要人工审批很多同事宁可重新做一份也不愿去找';
  return (head + body.repeat(10)).slice(0, length);
};

const report = (density: DensityId, paragraphs = 14): Record<string, unknown> => ({
  title: '试点总结报告',
  blocks: [
    { type: 'h2', text: '一、试点背景' },
    ...Array.from({ length: paragraphs }, (_, i) => ({ type: 'p', text: paragraph(i + 1) })),
    { type: 'h2', text: '二、数据' },
    { type: 'table', header: ['文档类型', '样本数', '解析成功率', '表格还原', '备注'], rows: Array.from({ length: 12 }, (_, i) => [`类型${i + 1}号`, String(1000 + i * 37), `${90 + (i % 9)}%`, i % 3 ? '良好' : '一般', '抽样复核']) },
  ],
});

const page = (kind: 'slides' | 'document', body: string): string =>
  `<html lang="zh-CN" data-kind="${kind}"><head><title>阈值</title></head><body><section class="page" data-layout="${kind === 'slides' ? 'bullets' : 'flow'}" data-title="阈值"><div class="page-body">${body}</div></section></body></html>`;

let renderer: Renderer;
beforeAll(() => {
  renderer = new Renderer(testBrowser());
});
afterAll(stopTestBrowser);

const render = async (html: string): Promise<Manifest> => {
  const { manifest } = await renderer.render({ html, formats: ['pdf'], screenshot: false });
  return manifest;
};
const codes = (manifest: Manifest): string[] => manifest.health.issues.map((issue) => issue.code);

describe('health thresholds: slides keep the projected-slide figures', () => {
  it('reports the thresholds it applied', async () => {
    const html = composeDocument({ content: { slides: [{ title: '要点', bullets: ['第一条要点说明文字', '第二条要点说明文字'] }] }, cover: false, toc: false }).html;
    expect((await render(html)).thresholds).toEqual({ char_limit: 220, min_font_px: 14, empty_page_chars: 20 });
  });

  it('a generated table of contents is never an empty page, however little it lists', async () => {
    // Five content pages with one-character titles: the table of contents compose adds for them holds "目录"
    // and five entries of one character and a page number, twelve characters in all.
    const slides = Array.from({ length: 5 }, (_, i) => ({ title: String(i + 1), bullets: [`第${i + 1}页的正文：这一页的文字足够多，按字数不会被当成空页。`] }));
    const manifest = await render(composeDocument({ content: { title: '短标题演示', slides } }).html);
    expect(manifest.pages.map((page) => page.layout).slice(0, 2)).toEqual(['cover', 'toc']);
    const toc = manifest.pages[1];
    expect(toc?.chars).toBeLessThan(manifest.thresholds.empty_page_chars);
    expect(toc?.has).toEqual({ image: false, table: false, chart: false, cards: false });
    expect(manifest.health.issues.filter((issue) => issue.code === 'EMPTY_PAGE')).toEqual([]);
    expect(toc?.empty).toBe(false);
    expect(manifest.health.ok).toBe(true);
  });

  it('text under 14px is hard to read on a slide, and is a warning, not an error', async () => {
    // A bullet is 24px; `small` three times over is about 13.8px.
    const html = page('slides', '<h2>字号检查</h2><ul class="bullets"><li>正常大小的要点文字内容说明</li><li><small><small><small>缩小了三次的注释文字</small></small></small></li></ul>');
    const manifest = await render(html);
    const tiny = manifest.health.issues.find((issue) => issue.code === 'TINY_TEXT');
    expect(tiny).toMatchObject({ page: 1, severity: 'warning' });
    expect(tiny?.detail).toMatch(/^text as small as 1[0-3](\.\d+)?px; the minimum is 14px$/);
    expect(codes(manifest)).not.toContain('OVERFLOW');
    // A warning alone does not make the document unhealthy.
    expect(manifest.health.issues.some((issue) => issue.severity === 'error')).toBe(false);
  });
});

describe('health thresholds: a document is judged as print', () => {
  it('reports the document thresholds', async () => {
    const html = composeDocument({ content: { title: '报告', blocks: [{ type: 'p', text: '正文内容。' }] }, kind: 'document' }).html;
    expect((await render(html)).thresholds).toEqual({ char_limit: 1400, min_font_px: 10, empty_page_chars: 20 });
  });

  it('table text the stylesheet sets is never too small, at compact density too', async () => {
    for (const density of ['compact', 'normal', 'comfortable'] as const) {
      const html = composeDocument({ content: report(density), kind: 'document', style: { density } }).html;
      const manifest = await render(html);
      const tablePages = manifest.pages.filter((entry) => entry.has.table);
      expect(tablePages.length).toBeGreaterThan(0);
      expect(codes(manifest)).not.toContain('TINY_TEXT');
      expect(codes(manifest)).not.toContain('TOO_DENSE');
      expect(codes(manifest)).not.toContain('OVERFLOW');
    }
  });

  it('a page the paginator filled with text is not too dense; smaller print than 10px still is too small', async () => {
    // Six paragraphs of five full lines each: the most text an A4 page can hold at body size.
    const full = composeDocument({ content: { title: '报告', blocks: [{ type: 'h2', text: '一、正文' }, ...Array.from({ length: 12 }, (_, i) => ({ type: 'p', text: paragraph(i + 1) }))] }, kind: 'document' }).html;
    const manifest = await render(full);
    const fullest = Math.max(...manifest.pages.map((entry) => entry.chars));
    expect(fullest).toBeGreaterThan(1100);
    expect(fullest).toBeLessThanOrEqual(1400);
    expect(codes(manifest)).not.toContain('TOO_DENSE');

    // Table text is 14px; `small` three times over is about 8px.
    const tiny = await render(page('document', '<h2>字号检查</h2><table><thead><tr><th>项目</th><th>说明</th></tr></thead><tbody><tr><td>正常</td><td><small><small><small>缩小了三次的表格注释文字</small></small></small></td></tr></tbody></table>'));
    const issue = tiny.health.issues.find((item) => item.code === 'TINY_TEXT');
    expect(issue).toMatchObject({ page: 1, severity: 'warning' });
    expect(issue?.detail).toMatch(/^text as small as [6-9](\.\d+)?px; the minimum is 10px$/);
  });
});
