/**
 * How compose divides content between pages. It cannot measure text, so it
 * estimates from a character table; these tests pin the decisions that estimate
 * drives. That the pages then really are clean is checked in the browser by
 * templates.test.ts.
 */
import { describe, expect, it } from 'vitest';
import { composeDocument, type ComposeResult } from '../src/document/compose.js';
import type { DensityId } from '../src/design/constants.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const thirty = (i: number): string => `第${i}条要点说明文字内容一共三十个字符左右的情况`;
const sixty = (i: number): string => `第${i}条要点说明文字内容一共六十个字符左右的情况，超出提示词给单条要点规定的长度，用来确认系统排版不会因此溢出页面。`;
const LABELS = ['沉淀文档总数', '员工活跃率', '平均查找耗时', '用户满意度'];
const cards = (values: string[]): Record<string, unknown>[] => values.map((value, i) => ({ value, label: LABELS[i % 4], note: '试点期末调研' }));

const compose = (slide: Record<string, unknown>, density: DensityId = 'normal'): ComposeResult =>
  composeDocument({ content: { slides: [slide] }, cover: false, toc: false, style: { density } });
const layouts = (result: ComposeResult): string[] => result.pages.map((page) => page.layout);
const whys = (result: ComposeResult): string[] => result.decisions.map((decision) => decision.why);
const bodies = (result: ComposeResult): string[] => result.html.split('<section class="page"').slice(1);
const figures = (body: string | undefined): string[] => [...(body ?? '').matchAll(/<b class="(v-[a-z]+)">([^<]*)<\/b>/g)].map((match) => `${match[2]}:${match[1]}`);
const count = (body: string, marker: string): number => body.split(marker).length - 1;
/** On how many pages a text occurs. */
const pagesWith = (result: ComposeResult, text: string): number => bodies(result).filter((body) => body.includes(text)).length;

describe('compose fit: cards', () => {
  it('a figure gets the largest size whose estimated width fits its card', () => {
    expect(figures(bodies(compose({ title: '成果', stats: cards(['1,286', '85%', '92%', '7个']) }))[0])).toEqual(['1,286:v-lg', '85%:v-lg', '92%:v-lg', '7个:v-lg']);
    // Five characters do not fit a four-across card at the 60px size; given it, they ran into the next card.
    const medium = figures(bodies(compose({ title: '成果', stats: cards(['1,286个', '85%以上', '40分→8分', '92%以上']) }))[0]);
    expect(medium).toEqual(['1,286个:v-md', '85%以上:v-md', '40分→8分:v-md', '92%以上:v-md']);
    // A seven-character phrase keeps the largest size in a two-across card; four across it takes the smallest and wraps.
    const phrases = ['累计沉淀文档数', '员工周活跃率', '平均查找耗时', '用户满意程度'];
    expect(figures(bodies(compose({ title: '成果', stats: cards(phrases.slice(0, 2)) }))[0])).toEqual(['累计沉淀文档数:v-lg', '员工周活跃率:v-lg']);
    expect(figures(bodies(compose({ title: '成果', stats: cards(phrases) }))[0])).toEqual(phrases.map((phrase) => `${phrase}:v-sm`));
    // Everything is larger in a card of the same width at a more spacious setting, so the arrow figure drops a size.
    expect(figures(bodies(compose({ title: '成果', stats: cards(['1,286个', '85%以上', '40分→8分', '92%以上']) }, 'comfortable'))[0])).toEqual(['1,286个:v-md', '85%以上:v-md', '40分→8分:v-sm', '92%以上:v-md']);
  });

  it('two rows of cards when they fit; one row when a callout or the density takes the room', () => {
    const stats = cards(['1,286', '85%', '92%', '7个', '3项', '12人', '2大', '40分']);
    const plain = compose({ title: '成果', kicker: '02 核心成果', stats });
    expect(layouts(plain)).toEqual(['stats']);
    expect(count(bodies(plain)[0] ?? '', 'class="stat"')).toBe(8);

    const withCallout = compose({ title: '成果', kicker: '02 核心成果', stats, callout: '一句话结论' });
    expect(layouts(withCallout)).toEqual(['stats', 'stats']);
    // The callout closes the last page only.
    expect(pagesWith(withCallout, 'class="callout"')).toBe(1);
    expect(bodies(withCallout).at(-1)).toContain('class="callout"');

    const comfortable = compose({ title: '成果', kicker: '02 核心成果', stats }, 'comfortable');
    expect(layouts(comfortable)).toEqual(['stats', 'stats']);
    expect(whys(comfortable)).toEqual([expect.stringMatching(/拆成 4 \+ 4 张/), expect.stringMatching(/拆成 4 \+ 4 张/)]);
    expect(bodies(comfortable).map((body) => count(body, 'class="stat"'))).toEqual([4, 4]);

    // Twelve cards are split evenly; three rows are out of the question.
    const twelve = compose({ title: '成果', stats: Array.from({ length: 12 }, (_, i) => ({ value: String(100 + i), label: '指标', note: '' })) });
    expect(layouts(twelve)).toEqual(['stats', 'stats']);
    expect(bodies(twelve).map((body) => count(body, 'class="stat"'))).toEqual([6, 6]);
  });
});

describe('compose fit: groups, points, rows and bullets', () => {
  it('four groups side by side at most; a fifth starts another page', () => {
    const columns = Array.from({ length: 6 }, (_, c) => ({ heading: `第${c + 1}阶段`, points: ['一', '二', '三'] }));
    const result = compose({ title: '方案', columns });
    expect(layouts(result)).toEqual(['two-column', 'two-column']);
    expect(result.warnings.join(' ')).toMatch(/一页最多并排放 4 组，已拆成 3 \+ 3 组/);
    for (const column of columns) expect(pagesWith(result, `>${column.heading}<`)).toBe(1);
  });

  it('points are counted with the lines they wrap to, not as a fixed height each', () => {
    const result = compose({ title: '方案', columns: Array.from({ length: 4 }, (_, c) => ({ heading: `第${c + 1}阶段`, points: Array.from({ length: 6 }, (_, i) => thirty(i)) })) });
    expect(layouts(result)).toEqual(['two-column', 'two-column']);
    expect(whys(result)[0]).toMatch(/分组要点 6 条超过单页容量，拆成 3 \+ 3 条/);
    // Short points need no second page.
    expect(layouts(compose({ title: '方案', columns: Array.from({ length: 4 }, (_, c) => ({ heading: `第${c + 1}阶段`, points: ['短要点一', '短要点二', '短要点三'] })) }))).toEqual(['two-column']);
  });

  it('a wide table holds fewer rows per page than a narrow one', () => {
    // Seven characters in an eight-column table wrap to two lines; four characters in a four-column table do not.
    const cells = ['研发部门第一组', '文档数量一千', '活跃率九成一', '降幅七成八', '信息中心负责', '抽样复核通过', '已经完成验收', '继续推广使用'];
    const rows = Array.from({ length: 12 }, (_, i) => cells.map((cell, c) => (c ? cell : `${cell}${i + 1}号`)));
    const wide = compose({ title: '宽表', table: { header: cells, rows } });
    const short = cells.map((cell) => cell.slice(0, 4));
    const narrow = compose({ title: '窄表', table: { header: short, rows: rows.map((row) => row.map((cell) => cell.slice(0, 4))) } });
    expect(layouts(narrow)).toEqual(['table', 'table']);
    expect(layouts(wide)).toEqual(['table', 'table', 'table']);
    // Every row exactly once.
    for (let i = 1; i <= 12; i++) expect(pagesWith(wide, `研发部门第一组${i}号`)).toBe(1);
  });

  it('bullets that wrap to two lines are split by the height they take', () => {
    const result = compose({ title: '要点', bullets: Array.from({ length: 6 }, (_, i) => sixty(i)), callout: '一句话结论' });
    expect(layouts(result)).toEqual(['bullets', 'bullets']);
    expect(whys(result)[0]).toMatch(/要点 6 条文字较长，一页放不下，拆成 \d \+ \d 条/);
    for (let i = 0; i < 6; i++) expect(pagesWith(result, sixty(i))).toBe(1);
    expect(pagesWith(result, 'class="callout"')).toBe(1);
    expect(bodies(result).at(-1)).toContain('class="callout"');
  });

  it('long chart labels get fewer bars per page', () => {
    const items = Array.from({ length: 8 }, (_, i) => ({ label: `第${i + 1}个月份统计`, value: 310 + i * 57 }));
    const result = compose({ title: '趋势', chart: { items } });
    expect(layouts(result)).toEqual(['chart', 'chart']);
    expect(whys(result)[0]).toMatch(/柱子 8 根超过单页容量，拆成 4 \+ 4 根/);
    expect(bodies(result).map((body) => count(body, 'class="bar"'))).toEqual([4, 4]);
    expect(layouts(compose({ title: '趋势', chart: { items: items.map((item, i) => ({ ...item, label: `${i + 1}月` })) } }))).toEqual(['chart']);
  });
});

describe('compose fit: an image and its bullets', () => {
  it('keeps beside the picture what fits there and gives the rest a page; the callout is rendered, never dropped', () => {
    const result = compose({ title: '图文', image: PNG, bullets: Array.from({ length: 8 }, (_, i) => thirty(i)), callout: '一句话结论' });
    expect(layouts(result)).toEqual(['image-text', 'bullets']);
    for (let i = 0; i < 8; i++) expect(pagesWith(result, thirty(i))).toBe(1);
    expect(result.decisions[0]?.why).toMatch(/图旁保留 4 条/);
    // The callout closes the last page that carries this slide's content.
    expect(pagesWith(result, 'class="callout"')).toBe(1);
    expect(bodies(result).at(-1)).toContain('class="callout"');
    const small = compose({ title: '图文', image: PNG, bullets: ['说明一', '说明二'], callout: '一句话结论' });
    expect(layouts(small)).toEqual(['image-text']);
    expect(bodies(small)[0]).toContain('class="callout"');
  });
});
