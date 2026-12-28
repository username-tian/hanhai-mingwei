/**
 * A deck that reads as one list after another is laid out differently without a
 * model (no browser: the choice is made from the page document alone). Not a
 * word may change, no page may be added or dropped, a page that is more than a
 * list stays, and a deck that does not read so is not touched.
 */
import { describe, expect, it } from 'vitest';
import { composeDocument } from '../src/document/compose.js';
import type { DocSpec } from '../src/document/page-doc.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { varyDocument } from '../src/document/vary.js';

const must = <T>(value: T | null | undefined): T => {
  if (value === null || value === undefined) throw new Error('expected the deck to be laid out differently, and it was not');
  return value;
};

const deck = (slides: Array<Record<string, unknown>>, extra: Record<string, unknown> = {}): DocSpec =>
  composeDocument({ toc: false, content: { title: '企业知识库试点汇报', slides }, ...extra }).spec;

const lists = (count: number, points: (at: number) => string[]): Array<Record<string, unknown>> =>
  Array.from({ length: count }, (_, at) => ({ title: `第${at + 1}页`, bullets: points(at) }));

/** Layouts of the content pages: a cover and a contents page are not content. */
const contentLayouts = (spec: DocSpec): string[] => spec.pages.filter((page) => !page.cover && page.layout !== 'toc').map((page) => page.layout);

const longestRun = (layouts: string[]): number => {
  let best = 0;
  let run = 0;
  layouts.forEach((layout, at) => {
    run = layout === layouts[at - 1] ? run + 1 : 1;
    best = Math.max(best, run);
  });
  return best;
};

/** What a page says, without its tags, its spaces, its punctuation and the number a step is decorated with. */
const words = (body: string): string => body.replace(/<b class="step-no">[\s\S]*?<\/b>/g, '').replace(/<[^>]+>/g, '').replace(/&[a-z]+;/g, '|').replace(/[\s\p{P}]+/gu, '');

const short = (at: number): string[] => [`第${at + 1}页的第一条要点`, `第${at + 1}页的第二条要点`, `第${at + 1}页的第三条要点`];

describe('vary: a deck of one list after another', () => {
  it('a deck of nothing but short lists becomes lists and cards, and the manifest is told which pages and why', () => {
    const spec = deck(lists(8, short));
    const varied = must(varyDocument(spec));
    expect(varied.spec.pages).toHaveLength(spec.pages.length);
    const layouts = contentLayouts(varied.spec);
    // Neither measure by which the render calls a deck monotonous holds any more, and as few pages moved as that takes.
    expect(longestRun(layouts)).toBeLessThanOrEqual(3);
    expect(layouts.filter((layout) => layout === 'bullets')).toHaveLength(5);
    expect(varied.relaid).toEqual([
      { page: 4, from: 'bullets', to: 'two-column', why: '第 4 页由要点列表改为双栏卡片：几条并列的要点' },
      { page: 5, from: 'bullets', to: 'two-column', why: '第 5 页由要点列表改为双栏卡片：几条并列的要点' },
      { page: 7, from: 'bullets', to: 'two-column', why: '第 7 页由要点列表改为双栏卡片：几条并列的要点' },
    ]);
    // The cover and the pages that stayed are the very pages they were.
    expect(varied.spec.pages[0]).toBe(spec.pages[0]);
    expect(varied.spec.pages[1]).toBe(spec.pages[1]);
    expect(varied.spec.pages[2]).toBe(spec.pages[2]);
    // A page laid out another way says what it said.
    for (const { page } of varied.relaid) expect(words(varied.spec.pages[page - 1]?.body ?? '')).toBe(words(spec.pages[page - 1]?.body ?? ''));
    expect(varied.spec.pages[3]?.body).toContain('<div class="cols">');
    // What comes out is a page document the service needs not clean.
    expect(varied.html).toContain('data-layout="two-column"');
    expect(sanitizeDocument(varied.html).html).toBe(varied.html);
  });

  it('what the points are decides what a list becomes: a process, a timeline or an architecture is drawn, a name with its explanation becomes a card', () => {
    const spec = deck([
      { title: '推进步骤', bullets: ['第一步：梳理业务场景', '第二步：接入知识文档', '第三步：试点验证效果', '第四步：全面推广'] },
      { title: '工作目标', bullets: ['提升查找效率', '回答有据可查', '降低沟通成本'] },
      { title: '季度安排', bullets: ['2026年Q1：完成需求调研', '2026年Q2：接入首批文档', '2026年Q3：试点运行', '2026年Q4：全面推广'] },
      { title: '保障措施', bullets: ['成立专项小组', '明确责任分工', '每周通报进展'] },
      { title: '系统组成', bullets: ['应用层：智能问答、智能搜索、知识门户', '数据层：知识库、向量库、元数据', '基础设施层：计算、存储、网络'] },
      { title: '工作要求', bullets: ['目标：三个月内上线知识库', '范围：覆盖六个业务部门', '方式：先试点再推广', '成果：查找时间缩短一半'] },
      { title: '预期成效', bullets: ['查找时间缩短一半', '回答带出处', '权限继承清晰'] },
      { title: '后续计划', bullets: ['接入更多部门', '扩展到移动端', '完善权限体系'] },
    ]);
    const varied = must(varyDocument(spec));
    // The three drawings are drawn wherever they sit; after that five lists in eight do not read as one list after another, so nothing else moves.
    expect(contentLayouts(varied.spec)).toEqual(['process', 'bullets', 'timeline', 'bullets', 'architecture', 'bullets', 'bullets', 'bullets']);
    expect(varied.relaid.map((item) => [item.page, item.to])).toEqual([[2, 'process'], [4, 'timeline'], [6, 'architecture']]);
    expect(varied.relaid.map((item) => item.why)).toEqual(['第 2 页由要点列表改为流程图：要点是依次编号的步骤', '第 4 页由要点列表改为时间线：要点都带着时间或阶段', '第 6 页由要点列表改为架构图：每条要点都是一个层和它由什么组成']);
    for (const { page } of varied.relaid) expect(words(varied.spec.pages[page - 1]?.body ?? '')).toBe(words(spec.pages[page - 1]?.body ?? ''));
    // The head of a point becomes the label of its step; what followed it stays its text.
    expect(varied.spec.pages[1]?.body).toContain('<span class="step-label">第一步</span>');
    expect(varied.spec.pages[3]?.body).toContain('<span class="step-label">2026年Q1</span>');
    expect(varied.spec.pages[5]?.body).toContain('<div class="arch">');
  });

  it('a few lists among other layouts are re-laid only until the deck stops reading so, and the cover and the contents page are not counted', () => {
    const slides = lists(6, short).map((slide, at) => (at === 1 || at === 4 ? { title: `第${at + 1}页`, table: { header: ['项目', '数值'], rows: [['甲', '12'], ['乙', '30']] } } : slide));
    const spec = deck(slides, { toc: true });
    // cover, contents, list, table, list, list, table, list
    expect(spec.pages.map((page) => page.layout)).toEqual(['cover', 'toc', 'bullets', 'table', 'bullets', 'bullets', 'table', 'bullets']);
    // Four lists in six are under seven in ten, and no three run on.
    expect(varyDocument(spec)).toBeNull();
    // A run of four lists before a table: two pages move, and five lists in seven are under seven in ten.
    const run = deck([...lists(4, short), { title: '第5页', table: { header: ['项目', '数值'], rows: [['甲', '12']] } }, ...lists(3, short).slice(0, 2).map((slide, at) => ({ ...slide, title: `第${at + 6}页` }))]);
    expect(contentLayouts(run)).toEqual(['bullets', 'bullets', 'bullets', 'bullets', 'table', 'bullets', 'bullets']);
    const varied = must(varyDocument(run));
    expect(contentLayouts(varied.spec)).toEqual(['bullets', 'bullets', 'two-column', 'two-column', 'table', 'bullets', 'bullets']);
    expect(varied.relaid.map((item) => item.page)).toEqual([4, 5]);
    // The page numbers are those of the whole document, a contents page included.
    const withContents = deck(lists(6, short), { toc: true });
    const counted = must(varyDocument(withContents));
    expect(counted.spec.pages.map((page) => page.layout)).toEqual(['cover', 'toc', 'bullets', 'bullets', 'two-column', 'two-column', 'bullets', 'bullets']);
    expect(counted.relaid.map((item) => item.page)).toEqual([5, 6]);
    expect(counted.spec.pages[1]).toBe(withContents.pages[1]);
  });

  it('the marks a point carries are kept', () => {
    const spec = deck(lists(4, (at) => [`**重点${at + 1}**：这一条要点用一句话说明一件具体的事情`, '第二条：同样是一个名称和它的说明文字', '第三条：名称后面是这一条要点的说明']));
    const varied = must(varyDocument(spec));
    expect(varied.relaid.map((item) => item.page)).toEqual([3, 4]);
    expect(varied.relaid.map((item) => item.to)).toEqual(['two-column', 'two-column']);
    expect(varied.spec.pages[2]?.body).toMatch(/<h3>(<span class="ico ico-\w+"><\/span>)?<b>重点2<\/b><\/h3>/);
    for (const { page } of varied.relaid) expect(words(varied.spec.pages[page - 1]?.body ?? '')).toBe(words(spec.pages[page - 1]?.body ?? ''));
  });
});

describe('vary: what is left as it is', () => {
  it('a deck that does not read as one list after another, a short deck, a document, and a deck whose lists are paragraphs', () => {
    const varied = deck([
      { title: '一', bullets: short(0) },
      { title: '二', table: { header: ['项目', '数值'], rows: [['甲', '12']] } },
      { title: '三', bullets: short(1) },
      { title: '四', stats: [{ value: '96%', label: '满意度' }] },
      { title: '五', bullets: short(2) },
    ]);
    expect(contentLayouts(varied)).toEqual(['bullets', 'table', 'bullets', 'stats', 'bullets']);
    expect(varyDocument(varied)).toBeNull();
    expect(varyDocument(deck(lists(3, short)))).toBeNull();
    expect(varyDocument(composeDocument({ content: { title: '总结', blocks: [{ type: 'h2', text: '一' }, { type: 'p', text: '正文。' }] }, kind: 'document' }).spec)).toBeNull();
    // A list of paragraphs is a list of paragraphs: cards would only cut its lines shorter.
    const prose = (at: number): string[] => [`试点前，部门文档分散在各自的共享盘和电脑里，没有统一入口，平均查找一份资料需要二十分钟以上，跨部门借阅还要人工审批，效率很低。`, `试点后，统一的入口把文档汇集到一处，按项目和部门自动归档，用自然语言就能提问，回答带出处，平均查找时间缩短到五分钟以内。这是第 ${at + 1} 页。`];
    expect(varyDocument(deck(lists(4, prose)))).toBeNull();
    // Four tables in a row are four tables: nothing claims to draw them another way.
    const tables = deck(lists(4, short).map((slide) => ({ title: slide.title, table: { header: ['项目', '数值'], rows: [['甲', '12']] } })));
    expect(varyDocument(tables)).toBeNull();
  });

  it('a page that is more than a list stays, while the lists around it move', () => {
    const more = '<section class="page" data-layout="bullets" data-title="第 3 页"><div class="page-body"><h2>第 3 页</h2><div class="rule"></div><ul class="bullets"><li>第一条要点</li><li>第二条要点</li></ul><p>页面末尾的一段补充说明，不是要点。</p></div></section>';
    const page = (n: number): string => `<section class="page" data-layout="bullets" data-title="第 ${n} 页">\n  <div class="page-body">\n    <h2>第 ${n} 页</h2>\n    <ul class="bullets">\n      <li>第 ${n} 页的第一条要点</li>\n      <li>第 ${n} 页的第二条要点</li>\n    </ul>\n  </div>\n</section>`;
    const spec = sanitizeDocument(`<html data-kind="slides" data-title="模型写的汇报"><body>\n${page(1)}\n${page(2)}\n${more}\n${page(4)}\n${page(5)}\n</body></html>`).spec;
    const varied = must(varyDocument(spec));
    expect(varied.relaid.map((item) => item.page)).toEqual([2, 4]);
    // The page with the paragraph is the markup it was, and so are the first and the last list: three lists in five are not seven in ten.
    expect(varied.spec.pages[2]).toBe(spec.pages[2]);
    expect(varied.spec.pages[0]).toBe(spec.pages[0]);
    expect(varied.spec.pages[4]).toBe(spec.pages[4]);
    expect(varied.relaid.every((item) => item.to === 'two-column')).toBe(true);
  });
});

describe('vary: a page a model wrote', () => {
  it('is read as the page the templates would have written, and re-laid the same way', () => {
    const list = (n: number): string => `<section class="page" data-layout="bullets" data-title="第 ${n} 页">\n  <div class="page-body">\n    <h2>第 ${n} 页</h2>\n    <ul class="bullets">\n      <li>第 ${n} 页的第一条要点</li>\n      <li>第 ${n} 页的第二条要点</li>\n    </ul>\n  </div>\n</section>`;
    const cover = '<section class="page cover" data-layout="cover" data-title="模型写的汇报"><div class="page-body"><h1>模型写的汇报</h1></div></section>';
    const spec = sanitizeDocument(`<html data-kind="slides" data-title="模型写的汇报"><body>\n${cover}\n${[1, 2, 3, 4].map(list).join('\n')}\n</body></html>`).spec;
    expect(spec.pages.map((page) => page.layout)).toEqual(['cover', 'bullets', 'bullets', 'bullets', 'bullets']);
    const varied = must(varyDocument(spec));
    expect(varied.relaid.map((item) => item.page)).toEqual([3, 4]);
    // The pages that stayed are the very markup the model wrote, its whitespace and all.
    expect(varied.spec.pages.slice(0, 2)).toEqual(spec.pages.slice(0, 2));
    expect(varied.spec.pages[2]?.title).toBe(spec.pages[2]?.title);
    for (const { page } of varied.relaid) expect(words(varied.spec.pages[page - 1]?.body ?? '')).toBe(words(spec.pages[page - 1]?.body ?? ''));
    expect(varied.spec.pages[2]?.body).not.toContain('\n');
    expect(sanitizeDocument(varied.html).html).toBe(varied.html);
  });
});
