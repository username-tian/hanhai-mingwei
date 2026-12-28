/**
 * /v1/compose: content in, a page document out. The service chooses the layout
 * of every page, splits what cannot fit, generates cover, contents, header and
 * footer, and treats every string as text.
 */
import { describe, expect, it } from 'vitest';
import { composeDocument, type ComposeInput, type ComposeResult } from '../src/document/compose.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { themes } from '../src/design/themes.js';
import { ServiceError } from '../src/errors.js';
import { fixture, isStrictJson } from './helpers.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';

const compose = (input: Partial<ComposeInput>): ComposeResult => composeDocument(input as ComposeInput);
/** Page bodies only: the running header and footer are generated separately. */
const bodies = (html: string): string => html.slice(html.indexOf('<body>')).replace(/<header class="page-head">[\s\S]*?<\/header>/g, '').replace(/<footer class="page-foot">[\s\S]*?<\/footer>/g, '');
const layouts = (result: ComposeResult): string[] => result.pages.map((page) => page.layout);
const long = (count: number): string[] => Array.from({ length: count }, (_, i) => `第 ${i + 1} 条要点，说明一件具体的事情`);

function expectError(input: Partial<ComposeInput>, status: number, code: string): ServiceError {
  try {
    compose(input);
  } catch (err) {
    expect(err).toBeInstanceOf(ServiceError);
    const failure = err as ServiceError;
    expect(failure.status).toBe(status);
    expect(failure.code).toBe(code);
    return failure;
  }
  throw new Error(`expected ${code}, but the input was accepted`);
}

const slide = (extra: Record<string, unknown>): Record<string, unknown> => ({ title: '页标题', ...extra });
const freshAccent = themes.fresh.vars['accent-2'] ?? '';

describe('compose: every layout', () => {
  const content = {
    slides: [
      slide({ layout: 'cover', kicker: '工作汇报', title: '季度总结', lead: '副标题', meta: '信息中心 · 2026 年 12 月' }),
      slide({ bullets: ['要点一', '要点二'], callout: '一句话结论' }),
      slide({ columns: [{ heading: '业务人员', points: ['按项目归档', '自然语言提问'] }, { heading: '管理人员', points: ['查看统计'] }] }),
      slide({ table: { header: ['类型', '数量'], rows: [['PDF', '1240'], ['Word', '860']] } }),
      slide({ chart: { items: [{ label: '4 月', value: 120 }, { label: '5 月', value: 260 }, { label: '6 月', value: 410 }] } }),
      slide({ stats: [{ value: '720 人', label: '月活跃用户', note: '增长 5 倍' }] }),
      slide({ image: PNG, bullets: ['左侧说明'] }),
    ],
  };

  it('chooses cover, bullets, two-column, table, chart, stats and image-text from the shape of the content', () => {
    const result = compose({ content, toc: false });
    expect(layouts(result)).toEqual(['cover', 'bullets', 'two-column', 'table', 'chart', 'stats', 'image-text']);
    const out = bodies(result.html);
    for (const text of ['要点一', '一句话结论', '业务人员', '按项目归档', 'PDF', '1240', '4 月', '720 人', '左侧说明']) expect(out).toContain(text);
    expect(result.pages.map((page) => page.index)).toEqual([1, 2, 3, 4, 5, 6, 7]);
  });

  it('explains every layout decision and reports its page', () => {
    const result = compose({ content, toc: false });
    expect(result.decisions.map((decision) => decision.page)).toEqual(result.pages.map((page) => page.index));
    for (const decision of result.decisions) expect(decision.why.length).toBeGreaterThan(4);
    expect(result.decisions[0]).toMatchObject({ page: 1, layout: 'cover' });
    expect(result.decisions[0]?.why).toMatch(/封面/);
  });

  it('generates the cover, contents, header and footer by itself, and can leave them out', () => {
    const withEverything = compose({ content: { title: '没有封面的内容', slides: [slide({ bullets: ['一'] }), slide({ bullets: ['二'] }), slide({ bullets: ['三'] }), slide({ bullets: ['四'] }), slide({ bullets: ['五'] })] } });
    expect(layouts(withEverything).slice(0, 2)).toEqual(['cover', 'toc']);
    expect(withEverything.decisions[0]?.why).toBe('系统根据标题生成封面');
    expect(bodies(withEverything.html)).toContain('class="toc-page"');
    expect(withEverything.html).toContain('class="page-head-title"');
    expect(withEverything.html).toContain('<span class="page-num">2 / 7</span>');

    const bare = compose({ content: { title: '没有封面的内容', slides: [slide({ bullets: ['一'] })] }, cover: false, toc: false, header_footer: false });
    expect(layouts(bare)).toEqual(['bullets']);
    const bareBody = bare.html.slice(bare.html.indexOf('<body>'));
    expect(bareBody).not.toContain('class="page-head"');
    expect(bareBody).not.toContain('class="page-foot"');
  });

  it('adds no contents page of its own to slides that carry no title, because it would list page numbers alone', () => {
    const pages = Array.from({ length: 5 }, (_, i) => ({ bullets: [`第${i + 1}页的要点，内容足够成页。`] }));
    const content = { title: '没有标题的内容', slides: pages };
    expect(layouts(compose({ content }))).toEqual(['cover', 'bullets', 'bullets', 'bullets', 'bullets', 'bullets']);

    // Asked for, or written by the model, it is still generated.
    expect(layouts(compose({ content, toc: true }))).toEqual(['cover', 'toc', 'bullets', 'bullets', 'bullets', 'bullets', 'bullets']);
    const written = compose({ content: { ...content, slides: [{ layout: 'toc', title: '目录', bullets: ['一'] }, ...pages] } });
    expect(layouts(written)).toEqual(['cover', 'toc', 'bullets', 'bullets', 'bullets', 'bullets', 'bullets']);
    expect(written.decisions[1]?.why).toBe('模型指定了目录页，条目由系统生成');

    // One page with something to list is enough, whether a title or a kicker.
    const mixed = (extra: Record<string, unknown>): ComposeResult => compose({ content: { ...content, slides: pages.map((page, i) => (i === 2 ? { ...page, ...extra } : page)) } });
    const titled = mixed({ title: '第三页' });
    expect(layouts(titled)[1]).toBe('toc');
    expect(titled.spec.pages[1]?.body).toContain('<span class="toc-text">第三页</span>');
    const kickered = mixed({ kicker: '第二章' });
    expect(layouts(kickered)[1]).toBe('toc');
    expect(kickered.spec.pages[1]?.body).toContain('<span class="toc-text">第二章</span>');
  });

  it('says so in its warnings when it leaves the contents page out, and only then', () => {
    const pages = Array.from({ length: 5 }, (_, i) => ({ bullets: [`第${i + 1}页的要点，内容足够成页。`] }));
    const content = { title: '没有标题的内容', slides: pages };
    expect(compose({ content }).warnings).toEqual(['各页都没有标题，未自动生成目录']);

    // Not when nothing was left out: asked for, switched off, too few pages to get one, or written by the model.
    expect(compose({ content, toc: true }).warnings).toEqual([]);
    expect(compose({ content, toc: false }).warnings).toEqual([]);
    expect(compose({ content: { ...content, slides: pages.slice(0, 4) } }).warnings).toEqual([]);
    expect(compose({ content: { ...content, slides: [{ layout: 'toc', title: '目录', bullets: ['一'] }, ...pages] } }).warnings).toEqual([]);
    const kickered = pages.map((page, i) => (i === 2 ? { ...page, kicker: '第二章' } : page));
    expect(compose({ content: { ...content, slides: kickered } }).warnings).toEqual([]);
  });

  it('applies theme, density and fonts to the document, and falls back with a warning', () => {
    const styled = compose({ content, style: { theme: 'fresh', density: 'compact', fonts: 'serif' } });
    expect(styled.html).toMatch(/<html[^>]*data-theme="fresh"[^>]*data-density="compact"[^>]*data-fonts="serif"/);
    const fallback = compose({ content, style: { theme: 'neon', density: 'huge', fonts: 'Comic Sans' } });
    expect(fallback.html).toMatch(/data-theme="navy"[^>]*data-density="normal"[^>]*data-fonts="sans"/);
    expect(fallback.warnings.join(' ')).toMatch(/neon/);
    expect(fallback.warnings.join(' ')).toMatch(/离线环境不下载字体/);
  });
});

describe('compose: what cannot fit on one page is split', () => {
  it('nine bullets become two pages of five and four', () => {
    const result = compose({ content: { slides: [slide({ bullets: long(9) })] }, cover: false });
    expect(layouts(result)).toEqual(['bullets', 'bullets']);
    const pages = bodies(result.html).split('<section class="page"').slice(1);
    expect(pages).toHaveLength(2);
    expect(pages[0]).toContain('第 5 条要点');
    expect(pages[0]).not.toContain('第 6 条要点');
    expect(pages[1]).toContain('第 6 条要点');
    expect(pages[1]).toContain('第 9 条要点');
    expect(result.decisions.map((decision) => decision.why)).toEqual([expect.stringMatching(/拆成 5 \+ 4 条/), expect.stringMatching(/拆成 5 \+ 4 条/)]);
  });

  it('six bullets stay on one page', () => {
    expect(layouts(compose({ content: { slides: [slide({ bullets: long(6) })] }, cover: false }))).toEqual(['bullets']);
  });

  it('a long table is split across pages and keeps its header', () => {
    const rows = Array.from({ length: 40 }, (_, i) => [`项目 ${i + 1}`, String(i * 3)]);
    const result = compose({ content: { slides: [slide({ table: { header: ['名称', '数值'], rows } })] }, cover: false, toc: false });
    expect(result.pages.length).toBeGreaterThan(1);
    expect(layouts(result).every((layout) => layout === 'table')).toBe(true);
    expect(bodies(result.html).match(/<thead>/g)).toHaveLength(result.pages.length);
    expect(bodies(result.html).match(/<tbody>/g)).toHaveLength(result.pages.length);
    // Every row appears exactly once across the pages: nothing is lost or repeated by the split.
    const out = bodies(result.html);
    for (let i = 1; i <= 40; i++) expect(out.split(`<td>项目 ${i}</td>`)).toHaveLength(2);
    expect(result.pages.length).toBe(result.decisions.length);
  });

  it('a chart with too many bars is split', () => {
    const items = Array.from({ length: 14 }, (_, i) => ({ label: `第${i + 1}月`, value: (i + 1) * 10 }));
    const result = compose({ content: { slides: [slide({ chart: { items } })] }, cover: false });
    expect(result.pages.length).toBe(2);
    const bars = bodies(result.html).split('<section class="page"').slice(1).map((page) => (page.match(/class="bar"/g) ?? []).length);
    expect(bars.reduce((sum, count) => sum + count, 0)).toBe(14);
    expect(bars.every((count) => count <= 10)).toBe(true);
  });

  it('bullets that would crowd a table are split from it, and are not repeated on every table page', () => {
    const result = compose({ content: { slides: [slide({ bullets: long(6), table: { header: ['名称', '数值'], rows: Array.from({ length: 18 }, (_, i) => [`项目 ${i + 1}`, String(i)]) } })] }, cover: false, toc: false });
    expect(layouts(result)).toEqual(['bullets', 'table', 'table', 'table']);
    expect(result.warnings.join(' ')).toMatch(/已拆成两页/);
    const out = bodies(result.html);
    expect(out.split('第 1 条要点')).toHaveLength(2);
    // Three balanced table pages, each with its header, and every row exactly once.
    expect(out.match(/<thead>/g)).toHaveLength(3);
    for (let i = 1; i <= 18; i++) expect(out.split(`<td>项目 ${i}</td>`)).toHaveLength(2);
  });

  it('up to three bullets stay on the page as a lead-in above the table', () => {
    const result = compose({ content: { slides: [slide({ bullets: long(3), table: { header: ['名称', '数值'], rows: Array.from({ length: 5 }, (_, i) => [`项目 ${i + 1}`, String(i)]) } })] }, cover: false });
    expect(layouts(result)).toEqual(['table']);
    const out = bodies(result.html);
    expect(out).toContain('第 3 条要点');
    expect(out).toContain('<td>项目 5</td>');
  });
});

describe('compose: hints and numbers with different units', () => {
  const mixed = [{ label: '查找耗时', value: '40 分钟' }, { label: '培训周期', value: '3 周' }, { label: '满意度', value: '96%' }, { label: '接入系统', value: '12 个' }];

  it('a hint is followed when the data is there, as a list or keyed by slide number', () => {
    const content = { slides: [slide({ bullets: ['一', '二'] }), slide({ bullets: ['一', '二'], table: { header: ['名称', '数值'], rows: [['a', '1']] } })] };
    expect(layouts(compose({ content, cover: false, layout_hints: [null, 'table'] }))).toEqual(['bullets', 'table']);
    const keyed = compose({ content, cover: false, layout_hints: { 2: 'table' } });
    expect(layouts(keyed)).toEqual(['bullets', 'table']);
    expect(keyed.warnings).toEqual([]);
  });

  it('a hint without the data for it falls back to the content shape and says so', () => {
    const result = compose({ content: { slides: [slide({ bullets: ['一', '二'] })] }, cover: false, layout_hints: { 1: 'chart' } });
    expect(layouts(result)).toEqual(['bullets']);
    expect(result.warnings.join(' ')).toMatch(/版式提示.*没有可用数据/);
    expect(result.decisions[0]?.why).toMatch(/版式提示 柱状图 无法呈现/);
  });

  it('a hint that names no known layout is ignored with a warning', () => {
    const result = compose({ content: { slides: [slide({ bullets: ['一', '二'] })] }, cover: false, layout_hints: { 1: 'hologram' } });
    expect(layouts(result)).toEqual(['bullets']);
    expect(result.warnings.join(' ')).toMatch(/无法识别/);
  });

  it('numbers with different units never share one chart, even when a chart is asked for', () => {
    const result = compose({ content: { slides: [slide({ title: '三组数字', chart: { items: mixed } })] }, cover: false, layout_hints: { 1: 'chart' } });
    expect(layouts(result)).toEqual(['stats']);
    expect(result.decisions[0]?.why).toMatch(/单位/);
    expect(bodies(result.html)).toContain('class="stats"');
    expect(bodies(result.html)).not.toContain('class="bars"');
    for (const value of ['40 分钟', '3 周', '96%', '12 个']) expect(bodies(result.html)).toContain(value);
  });

  it('one-unit numbers still make a chart', () => {
    const result = compose({ content: { slides: [slide({ chart: { items: [{ label: '4 月', value: 120 }, { label: '5 月', value: 260 }] } })] }, cover: false });
    expect(layouts(result)).toEqual(['chart']);
  });
});

describe('compose: what a deck is named', () => {
  const twoPages = (extra: Record<string, unknown> = {}): Record<string, unknown> => ({
    ...extra,
    slides: [slide({ title: '项目背景', bullets: ['知识分散在各个系统里', '找一份资料要问好几个人'] }), slide({ title: '现有痛点', bullets: ['新人上手慢', '经验难以复用'] })],
  });

  it('is never named after a page of its content: a deck with no title of its own has no cover and no running header', () => {
    const result = compose({ content: twoPages() });
    expect(layouts(result)).toEqual(['bullets', 'bullets']);
    expect(result.spec.title).toBe('');
    expect(result.html).toContain('<title></title>');
    expect(bodies(result.html)).not.toContain('class="page-head-title"');
  });

  it('is named by the title it was given: on the cover and above every page after it, never by a page heading', () => {
    const result = compose({ content: twoPages({ title: '企业AI知识库与智能办公解决方案' }) });
    expect(layouts(result)).toEqual(['cover', 'bullets', 'bullets']);
    expect(result.html).toContain('<title>企业AI知识库与智能办公解决方案</title>');
    expect(result.spec.pages[0]?.body).toContain('<h1>企业AI知识库与智能办公解决方案</h1>');
    for (const page of result.spec.pages.slice(1)) {
      expect(page.header).toContain('企业AI知识库与智能办公解决方案');
      expect(page.body).not.toContain('企业AI知识库与智能办公解决方案');
    }
    // The cover carries the three discs beside the title, and nothing that runs past the page.
    expect(result.spec.pages[0]?.body.startsWith('<div class="cover-art"><i></i><i></i><i></i></div><div class="cover-main">')).toBe(true);
  });

  it('names a first page that merely reads like a cover after the deck: its heading was the heading of a page', () => {
    const result = compose({ content: { title: '企业AI知识库与智能办公解决方案', slides: [{ title: '项目背景', lead: '知识和经验散落在各处，找起来费时。' }, { title: '现有痛点', bullets: ['新人上手慢'] }] } });
    expect(layouts(result)).toEqual(['cover', 'bullets']);
    const cover = result.spec.pages[0]?.body ?? '';
    expect(cover).toContain('<h1>企业AI知识库与智能办公解决方案</h1>');
    expect(cover).toContain('<p class="lead">知识和经验散落在各处，找起来费时。</p>');
    expect(cover).not.toContain('项目背景');
    expect(result.spec.pages[1]?.header).toContain('企业AI知识库与智能办公解决方案');
  });

  it('leaves a cover the model wrote as a cover its own wording', () => {
    const result = compose({ content: { title: '甲', slides: [{ layout: 'cover', kicker: '栏目', title: '乙', lead: '副标题' }, { title: '页', bullets: ['一'] }] } });
    expect(result.spec.pages[0]?.body).toContain('<h1>乙</h1>');
    expect(result.spec.pages[1]?.header).toContain('甲');
  });

  it('sets a title too long for three lines smaller, and keeps the cover text clear of the discs', () => {
    const short = compose({ content: { slides: [{ layout: 'cover', title: '企业知识库建设总结' }, { title: '页', bullets: ['一'] }] } });
    expect(short.spec.pages[0]?.body).toContain('<div class="cover-main"><h1>企业知识库建设总结</h1>');
    const long = compose({ content: { slides: [{ layout: 'cover', title: '二'.repeat(29) }, { title: '页', bullets: ['一'] }] } });
    expect(long.spec.pages[0]?.body).toContain('<div class="cover-main long-title">');
  });
});

describe('compose: a page count that was asked for', () => {
  const nine = (): Record<string, unknown> => ({
    title: '企业AI知识库与智能办公解决方案',
    slides: Array.from({ length: 9 }, (_, i) => ({ title: `第${i + 1}页`, bullets: [`第${i + 1}页的第一条要点`, `第${i + 1}页的第二条要点`] })),
  });

  it('is met exactly: ten pages asked for are a cover and nine pages of content, and no contents page is added', () => {
    const result = compose({ content: nine(), pages: 10 });
    expect(result.pages).toHaveLength(10);
    expect(layouts(result)).toEqual(['cover', ...Array.from({ length: 9 }, () => 'bullets')]);
    expect(result.warnings).toEqual([]);
  });

  it('would be exceeded by the contents page the service adds on its own: without a count the same deck has eleven pages', () => {
    const result = compose({ content: nine() });
    expect(result.pages).toHaveLength(11);
    expect(layouts(result).slice(0, 2)).toEqual(['cover', 'toc']);
  });

  it('still gets a contents page that was asked for, or that the model wrote itself', () => {
    expect(layouts(compose({ content: nine(), pages: 10, toc: true }))[1]).toBe('toc');
    const written = compose({ content: { ...nine(), slides: [{ layout: 'toc', title: '目录', bullets: ['一'] }, ...(nine().slides as unknown[])] }, pages: 11 });
    expect(written.pages).toHaveLength(11);
    expect(layouts(written)[1]).toBe('toc');
    expect(written.warnings).toEqual([]);
  });

  it('says so, and what to do about it, when the deck comes out with another number of pages', () => {
    expect(compose({ content: nine(), pages: 12 }).warnings).toEqual([
      '要求共 12 页，排版后是 10 页（封面 1 页、内容 9 页）。封面和目录都算在总页数里，内容页写 11 页。内容不够的按提纲补充，不要把一页拆成两页来凑，也不要加空白页。',
    ]);
    expect(compose({ content: nine(), pages: 8 }).warnings.join(' ')).toMatch(/^要求共 8 页，排版后是 10 页（封面 1 页、内容 9 页）。封面和目录都算在总页数里，内容页写 7 页。内容相近的页合并成一页，每页的内容要能在那一页放下，不要把一页的内容写到两页。$/);
    // A count that is not a whole number is no count.
    const odd = compose({ content: nine(), pages: '十页左右' });
    expect(odd.pages).toHaveLength(11);
    expect(odd.warnings).toEqual(['页数 十页左右 不是 1 到 200 的整数，按内容多少排版']);
    expect(compose({ content: nine(), pages: '10' }).pages).toHaveLength(10);
  });

  it('reads how strictly the count is meant: about, at least, and at most', () => {
    // "10 页左右" is nine to eleven pages: nine is met and nothing is said of it; thirteen is not.
    expect(compose({ content: nine(), pages: 10, pages_rule: 'about', cover: false }).warnings).toEqual([]);
    const roomy = { ...nine(), slides: [...(nine().slides as unknown[]), { title: '第十页', bullets: ['一', '二'] }, { title: '第十一页', bullets: ['一', '二'] }, { title: '第十二页', bullets: ['一', '二'] }] };
    expect(compose({ content: roomy, pages: 10, pages_rule: '左右', cover: false }).warnings).toEqual(['要求 10 页左右，排版后是 12 页（内容 12 页），多 2 页。内容相近的页合并成一页，每页的内容要能在那一页放下，不要把一页的内容写到两页。']);
    // A floor is met by more pages, and then a contents page may be added of the service's own.
    expect(compose({ content: nine(), pages: 8, pages_rule: 'least' }).warnings).toEqual([]);
    expect(layouts(compose({ content: nine(), pages: 8, pages_rule: '至少' })).slice(0, 2)).toEqual(['cover', 'toc']);
    expect(compose({ content: nine(), pages: 12, pages_rule: 'least' }).warnings).toEqual(['要求至少 12 页，排版后只有 11 页（封面 1 页、目录 1 页、内容 9 页）。内容不够的按提纲补充，不要把一页拆成两页来凑，也不要加空白页。']);
    // A ceiling is met by fewer pages; one page more is too many.
    expect(compose({ content: nine(), pages: 12, pages_rule: 'most' }).warnings).toEqual([]);
    expect(compose({ content: nine(), pages: 8, pages_rule: '不超过' }).warnings).toEqual(['要求不超过 8 页，排版后是 10 页（封面 1 页、内容 9 页），多 2 页。内容相近的页合并成一页，每页的内容要能在那一页放下，不要把一页的内容写到两页。']);
    // A rule that is no rule is a count to meet exactly.
    expect(compose({ content: nine(), pages: 10, pages_rule: '大概' }).warnings).toEqual(['页数规则 大概 无法识别，按“正好这么多页”处理']);
  });

  // Eight cards with a kicker above them: two rows are 401 design px tall by the estimate.
  const cards = (): Record<string, unknown> => ({ title: '成果', kicker: '02 核心成果', stats: Array.from({ length: 8 }, (_, i) => ({ value: String(100 + i), label: '指标', note: '试点期末调研' })) });

  it('lays the deck out tighter, or roomier, to meet a count when the caller named no density, and says so', () => {
    // With a callout under them the cards take two pages at the standard density (370 px to spare, 401 needed)
    // and one at the compact one (453 px to spare).
    const crowded = (): Record<string, unknown> => ({ ...nine(), slides: [...(nine().slides as unknown[]).slice(0, 8), { ...cards(), callout: '一句话结论' }] });
    const tight = compose({ content: crowded(), pages: 10 });
    expect(tight.pages).toHaveLength(10);
    expect(tight.style.density).toBe('compact');
    expect(tight.warnings).toEqual(['为贴近要求的 10 页，疏密由“标准”改为“紧凑”']);
    // A density the caller named is kept: the count is then reported, not forced.
    const named = compose({ content: crowded(), pages: 10, style: { density: 'normal' } });
    expect(named.pages).toHaveLength(11);
    expect(named.style.density).toBe('normal');
    expect(named.warnings.join(' ')).toMatch(/^要求共 10 页，排版后是 11 页/);
    // Without the callout they take one page at the standard density (458 px) and two at the roomy one (394 px).
    const spare = (): Record<string, unknown> => ({ ...nine(), slides: [...(nine().slides as unknown[]).slice(0, 7), cards()] });
    expect(compose({ content: spare(), pages: 10, style: { density: 'normal' } }).pages).toHaveLength(9);
    const roomy = compose({ content: spare(), pages: 10 });
    expect(roomy.pages).toHaveLength(10);
    expect(roomy.style.density).toBe('comfortable');
    expect(roomy.warnings).toEqual(['为贴近要求的 10 页，疏密由“标准”改为“宽松”']);
    // What was asked for is what is applied, when nothing had to change.
    expect(compose({ content: nine(), pages: 10 }).style).toEqual({ theme: 'navy', density: 'normal', fonts: 'sans' });
  });

  it('gives the deck a brand’s colours in place of its theme’s accents, and keeps them when it is sanitised again', () => {
    const brand = { primary: '#0F766E', accent: '#F59E0B' };
    const result = compose({ content: nine(), style: { brand } });
    expect(result.html).toContain('data-brand="#0F766E,#F59E0B"');
    // The brand comes last in the stylesheet, so it wins wherever the theme is named.
    const css = result.html.slice(0, result.html.indexOf('</style>'));
    expect(css).toContain('html:root,section.page{--accent:#0F766E;--accent-2:#F59E0B;--on-accent:#FFFFFF;--on-accent-2:#111827}');
    expect(css.lastIndexOf('html:root,section.page{--accent:#0F766E')).toBeGreaterThan(css.lastIndexOf('html[data-theme="fresh"]'));
    expect(result.style).toEqual({ theme: 'navy', density: 'normal', fonts: 'sans', brand: { ...brand, onPrimary: '#FFFFFF', onAccent: '#111827' } });
    const again = sanitizeDocument(result.html);
    expect(again.spec.brand?.primary).toBe('#0F766E');
    expect(again.html).toContain('--accent:#0F766E');
    // A brand that is not two colours is left out and said so; the accent alone may be left to the theme.
    expect(compose({ content: nine(), style: { brand: { primary: 'teal', accent: '#F59E0B' } } }).warnings).toEqual(['品牌色的主色 primary 要写成 #RRGGBB，已忽略']);
    const primaryOnly = compose({ content: nine(), style: { theme: 'fresh', brand: { primary: '0F766E' } } });
    expect(primaryOnly.style.brand?.primary).toBe('#0F766E');
    expect(primaryOnly.style.brand?.accent?.toUpperCase()).toBe(freshAccent.toUpperCase());
  });
});

describe('compose: a process, a timeline, an architecture and a comparison', () => {
  const steps = [
    { title: '需求调研', desc: '梳理业务场景与知识范围' },
    { title: '知识接入', desc: '迁移文档并建立索引' },
    { title: '试点运行', desc: '选取种子用户验证效果' },
    { title: '全面推广', desc: '分批上线并持续运营' },
  ];
  const one = (page: Record<string, unknown>): string => compose({ content: { slides: [page] }, cover: false }).spec.pages[0]?.body ?? '';

  it('draws the steps of a process as cards joined by drawn arrows, not as a line of text with arrow characters', () => {
    const body = one(slide({ layout: 'process', steps }));
    expect(body).toContain('<div class="steps"><div class="step"><b class="step-no">1</b><h4>需求调研</h4><p>梳理业务场景与知识范围</p></div><i class="arrow"></i>');
    // A step whose icon can be read off its words shows it in its node instead of its number.
    expect(body).toMatch(/<div class="step"><b class="step-no"><span class="ico ico-\w+"><\/span><\/b><h4>知识接入<\/h4>/);
    expect(body).toContain('<b class="step-no">3</b><h4>试点运行</h4>');
    expect(body).toContain('<b class="step-no">4</b><h4>全面推广</h4>');
    expect(body.match(/<i class="arrow"><\/i>/g)).toHaveLength(3);
    expect(body).not.toContain('→');
  });

  it('sets a timeline down the page, each step on a node of a rail with its time or phase above it', () => {
    const body = one(slide({ layout: 'timeline', steps: steps.map((step, i) => ({ ...step, label: `第 ${i + 1} 个月` })) }));
    expect(body).toContain('<div class="steps vertical"><div class="step"><i class="track"></i><b class="step-no">1</b><div class="step-body"><span class="step-label">第 1 个月</span><h4>需求调研</h4><p>梳理业务场景与知识范围</p></div></div>');
    expect(body.match(/<i class="track"><\/i>/g)).toHaveLength(4);
    expect(body).not.toContain('<i class="arrow">');
  });

  it('reads steps with a time each as a timeline and steps without one as a process, and accepts the aliases a model may write', () => {
    const timed = steps.map((step, i) => ({ ...step, label: `第 ${i + 1} 周` }));
    expect(layouts(compose({ content: { slides: [slide({ steps: timed })] }, cover: false }))).toEqual(['timeline']);
    expect(layouts(compose({ content: { slides: [slide({ steps })] }, cover: false }))).toEqual(['process']);
    for (const name of ['flow-chart', '流程图', 'steps']) expect(layouts(compose({ content: { slides: [slide({ layout: name, steps })] }, cover: false }))).toEqual(['process']);
    expect(layouts(compose({ content: { slides: [slide({ layout: 'roadmap', steps: timed })] }, cover: false }))).toEqual(['timeline']);
  });

  it('sets an architecture as its layers one above the other, each named beside what it holds', () => {
    const body = one(slide({ layout: 'architecture', layers: [{ name: '应用层', items: ['智能问答', '智能搜索', '写作助手'] }, { name: '数据层', items: ['文档解析', '数据接入'] }] }));
    expect(body).toContain('<div class="arch"><div class="layer"><h4>应用层</h4><div class="layer-items"><span>智能问答</span><span>智能搜索</span><span>写作助手</span></div></div>');
    expect(body).toMatch(/<div class="layer"><h4>(?:<span class="ico ico-\w+"><\/span>)?数据层<\/h4><div class="layer-items"><span>文档解析<\/span><span>数据接入<\/span>/);
  });

  it('sets a comparison with each side in its own column, and lays a comparison of two columns out as the table it is', () => {
    const table = { header: ['对比项', '传统方式', '本方案'], rows: [['查找方式', '逐个翻找', '一句话提问'], ['知识更新', '人工汇总', '自动入库']] };
    const body = one(slide({ layout: 'compare', table }));
    expect(body).toContain('<div class="compare"><div class="cmp-head"><h5 class="cmp-label"></h5><div class="cmp-cells"><h5 class="cmp-cell">传统方式</h5><h5 class="cmp-cell">本方案</h5></div></div><div class="cmp-row"><h5 class="cmp-label">查找方式</h5><div class="cmp-cells"><div class="cmp-cell">逐个翻找</div><div class="cmp-cell">一句话提问</div></div></div>');
    expect(body).not.toContain('<table');
    const two = compose({ content: { slides: [slide({ layout: 'compare', table: { header: ['名称', '数值'], rows: [['甲', '1']] } })] }, cover: false });
    expect(layouts(two)).toEqual(['compare']);
    expect(two.spec.pages[0]?.body).toContain('<table><thead><tr><th>名称</th><th>数值</th></tr></thead><tbody><tr><td>甲</td><td>1</td></tr></tbody></table>');
  });

  it('reads content written in another shape into the layout that was named', () => {
    // Steps as points of "what: how".
    const fromPoints = one(slide({ layout: 'process', bullets: ['需求调研：梳理业务场景', '方案设计：确定架构', '数据接入：迁移文档'] }));
    expect(fromPoints).toContain('<b class="step-no">1</b><h4>需求调研</h4><p>梳理业务场景</p>');
    expect(fromPoints).toContain('<h4>数据接入</h4><p>迁移文档</p>');
    expect(fromPoints).not.toContain('<ul');
    // An architecture as the two-column table models write it.
    const fromTable = one(slide({ layout: 'architecture', table: { header: ['层级', '组成'], rows: [['应用层', '智能问答、智能搜索'], ['数据层', '知识库、向量库']] } }));
    expect(fromTable).toContain('<div class="layer"><h4>应用层</h4><div class="layer-items"><span>智能问答</span><span>智能搜索</span></div></div>');
    expect(fromTable).not.toContain('<table');
    // Groups whose headings are the layers, and whose headings are the steps.
    const groups = [{ heading: '应用层', points: ['智能问答', '智能搜索'] }, { heading: '数据层', points: ['知识库'] }];
    expect(one(slide({ layout: 'architecture', columns: groups }))).toContain('<h4>应用层</h4><div class="layer-items"><span>智能问答</span><span>智能搜索</span></div>');
    expect(one(slide({ layout: 'process', columns: [{ heading: '需求调研', points: ['梳理业务场景'] }] }))).toContain('<h4>需求调研</h4><p>梳理业务场景</p>');
  });

  it('draws a flow written with arrows when nobody named a layout, and leaves every other use of arrows alone', () => {
    const flow = compose({ content: { slides: [slide({ title: '实施路径', bullets: ['需求调研 → 方案设计 → 数据接入 → 试点运行 → 全面推广'] })] }, cover: false });
    expect(layouts(flow)).toEqual(['process']);
    expect(flow.decisions[0]?.why).toMatch(/按内容自动选为流程/);
    expect(flow.spec.pages[0]?.body).toContain('<div class="steps"><div class="step"><b class="step-no">1</b><h4>需求调研</h4></div><i class="arrow"></i>');
    expect(flow.spec.pages[0]?.body).toContain('<h4>数据接入</h4>');
    expect(flow.spec.pages[0]?.body).not.toContain('→');
    const lists = (bullets: string[]): string[] => layouts(compose({ content: { slides: [slide({ bullets })] }, cover: false }));
    // Two names joined by one arrow say what became what; they are not a process.
    expect(lists(['查找耗时：40 分钟 → 8 分钟', '活跃率：62% → 85%'])).toEqual(['bullets']);
    // A chain of sentences is prose with arrows in it.
    expect(lists(['先由各部门梳理业务场景并提交知识清单 → 再由信息化部门统一评估并确定接入范围与优先级 → 最后按批次完成平台配置、数据迁移与用户培训'])).toEqual(['bullets']);
    // A chain that is one point among others, next to a paragraph.
    expect(lists(['调研 → 设计 → 上线', '这是一条普通的要点，说明另一件事，和流程没有关系，只是一句话而已，长度超过了三十个字的样子。'])).toEqual(['bullets']);
  });

  it('draws a table as an architecture when it is one, and as a comparison when it compares sides', () => {
    const layered = { header: ['层级', '组成'], rows: [['应用层', '智能问答、智能搜索'], ['知识层', '知识库、向量库'], ['数据层', '文档解析、数据接入'], ['基础设施层', '容器平台、对象存储']] };
    const layoutOf = (page: Record<string, unknown>): string[] => layouts(compose({ content: { slides: [page] }, cover: false }));
    expect(layoutOf(slide({ title: '系统架构', table: layered }))).toEqual(['architecture']);
    // So when every row is called a layer, whatever the title says.
    expect(layoutOf(slide({ title: '平台组成', table: layered }))).toEqual(['architecture']);
    // A table that compares sides: its title says so, or its first column does.
    const sides = { header: ['对比项', '传统方式', '本方案'], rows: [['查找方式', '逐个翻找', '一句话提问'], ['知识更新', '人工汇总', '自动入库']] };
    expect(layoutOf(slide({ title: '方案对比', table: sides }))).toEqual(['compare']);
    expect(layoutOf(slide({ title: '两种做法的差别', table: { ...sides, header: ['比较项', '甲', '乙'] } }))).toEqual(['compare']);
    // A table of figures that merely has "对比" in its title is a table.
    expect(layoutOf(slide({ title: '分部门使用情况对比', table: { header: ['部门', '文档数', '周活跃率'], rows: [['研发部', '542', '91%'], ['产品部', '386', '86%']] } }))).toEqual(['table']);
    // A two-column table of figures is a table.
    expect(layoutOf(slide({ title: '各部门使用情况', table: { header: ['部门', '文档数'], rows: [['研发部', '542'], ['产品部', '386'], ['客服部', '358']] } }))).toEqual(['table']);
  });

  it('does not let a "table" or "bullets" written by the model keep a flow, an architecture or a comparison from being drawn, and keeps the hint a caller gave', () => {
    const flow = { slides: [slide({ title: '实施路径', layout: 'table', table: { header: ['层级', '组成'], rows: [['应用层', '智能问答'], ['数据层', '知识库'], ['基础设施层', '容器平台']] } })] };
    const drawn = compose({ content: flow, cover: false });
    expect(layouts(drawn)).toEqual(['architecture']);
    expect(drawn.decisions[0]?.why).toMatch(/^模型写了表格；按内容自动选为架构/);
    expect(layouts(compose({ content: flow, cover: false, layout_hints: { 1: 'table' } }))).toEqual(['table']);
  });

  it('splits steps that do not fit on one page, and the next page counts on from where the first stopped', () => {
    const long = Array.from({ length: 8 }, (_, i) => ({ title: `阶段${'一二三四五六七八'.charAt(i)}`, desc: Array.from({ length: 6 }, (_, n) => `第${n + 1}句说明这一阶段要完成的工作，写成一整句话。`).join('') }));
    const result = compose({ content: { slides: [slide({ layout: 'process', steps: long })] }, cover: false });
    expect(layouts(result).length).toBeGreaterThan(1);
    expect(layouts(result).every((layout) => layout === 'process')).toBe(true);
    const numbers = result.spec.pages.map((page) => [...(page.body ?? '').matchAll(/<b class="step-no">(\d+)<\/b>/g)].map((match) => Number(match[1])));
    // Every step once, in order, numbered straight through the pages.
    expect(numbers.flat()).toEqual([1, 2, 3, 4, 5, 6, 7, 8]);
    expect(numbers.slice(1).every((page, i) => page[0] === (numbers[i]?.at(-1) ?? 0) + 1)).toBe(true);
    expect(result.warnings.join(' ')).toMatch(/一页放不下/);
  });

  it('gives the groups of a two-column page and the cards of a stats page the icons they were given', () => {
    const columns = one(slide({ columns: [{ heading: '研发部', points: ['方案复用'], icon: 'users' }, { heading: '客服部', points: ['问答支撑'] }] }));
    expect(columns).toContain('<div class="col"><i class="col-bar"></i><h3><span class="ico ico-users"></span>研发部</h3>');
    expect(columns).toContain('<div class="col"><i class="col-bar"></i><h3>客服部</h3>');
    const stats = one(slide({ stats: [{ value: '40分钟', label: '查找耗时', icon: 'clock' }, { value: '92%', label: '满意度', icon: 'rocket' }] }));
    expect(stats).toMatch(/<div class="stat"><span class="ico ico-clock"><\/span><b class="v-(?:lg|md|sm)">40分钟<\/b>/);
    // An icon that does not exist is not written.
    expect(stats).not.toContain('ico-rocket');
  });
});

describe('compose: text is text', () => {
  it('escapes markup in every text field and never emits a raw tag from content', () => {
    const result = compose({
      content: { title: '季<b>度</b>总结', slides: [slide({ title: '标题 <script>alert(1)</script>', kicker: '<img src=x onerror=alert(1)>', bullets: ['带 **粗体** 的要点', '带 `代码` 的要点', '<a href="javascript:alert(1)">链接</a> 文字', '5 < 6'], callout: '<style>p{color:red}</style>结论' })] },
      toc: false,
    });
    const out = result.html;
    expect(out).not.toMatch(/<script/i);
    expect(out).not.toContain('<img src=x');
    expect(out).not.toContain('<style>p');
    // Nothing from the content reaches an attribute where a URL could act.
    expect(out).not.toMatch(/<[a-z][^>]*\shref="([^#]|#[^h])/i);
    expect(out).not.toMatch(/<[a-z][^>]*\ssrc="(?!data:image\/)/i);
    // Markup in a text field is shown as text, never interpreted.
    expect(out).toContain('&lt;script&gt;alert(1)&lt;/script&gt;');
    expect(out).toContain('&lt;a href="javascript:alert(1)"&gt;链接&lt;/a&gt; 文字');
    expect(out).toContain('带 <b>粗体</b> 的要点');
    expect(out).toContain('带 <code>代码</code> 的要点');
    expect(out).toContain('5 &lt; 6');
    expect(out).toContain('季&lt;b&gt;度&lt;/b&gt;总结');
  });

  it('an object put where text belongs becomes a sentence, never raw JSON', () => {
    const stats = { value: '40分钟', label: '查找耗时', note: '试点前' };
    const result = compose({ content: { slides: [slide({ columns: [{ heading: '成果', points: [stats, '普通要点'] }] })] }, cover: false });
    const out = bodies(result.html);
    expect(out).not.toContain('{"');
    expect(out).not.toContain('[object Object]');
    expect(out).toContain('40分钟 查找耗时 试点前');
    expect(out).toContain('普通要点');
  });

  it('a slide with only a title is dropped and reported', () => {
    const result = compose({ content: { slides: [slide({ title: '只有标题' }), slide({ bullets: ['有正文'] })] }, cover: false });
    expect(result.pages).toHaveLength(1);
    expect(result.warnings.join(' ')).toMatch(/只有标题没有正文/);
  });

  it('an image that is not embedded is ignored, offline as the service is', () => {
    const result = compose({ content: { slides: [slide({ image: 'https://example.invalid/a.png', bullets: ['说明'] })] }, cover: false });
    expect(bodies(result.html)).not.toContain('example.invalid');
    expect(layouts(result)).toEqual(['bullets']);
    expect(result.warnings.join(' ')).toMatch(/离线环境无法加载/);
  });
});

describe('compose: model output handed over as text', () => {
  it('accepts a code-fenced answer, the way small models write it', () => {
    const text = fixture('poc/fenced-deck.txt');
    expect(text.startsWith('```json')).toBe(true);
    const result = compose({ content: text });
    expect(result.pages.length).toBeGreaterThanOrEqual(10);
    expect(layouts(result)[0]).toBe('cover');
    expect(result.html).toContain('企业知识库平台三个月试点总结');
    expect(result.warnings).not.toContainEqual(expect.stringContaining('闭合括号'));
  });

  it('repairs the real revision in which a slide object is never closed', () => {
    const text = fixture('poc/revise-missing-brace.txt');
    // The sample really is broken JSON; a strict parser rejects it.
    expect(isStrictJson(text)).toBe(false);
    const result = compose({ content: text });
    expect(result.warnings).toContainEqual('content 里的 JSON 缺少闭合括号，已自动补齐');
    // Nine slides as the prototype recovered them, plus the contents the service adds.
    expect(result.pages.filter((page) => page.layout !== 'toc')).toHaveLength(9);
    expect(layouts(result)[0]).toBe('cover');
    // The style the model chose and its note on what it changed come through.
    expect(result.html).toMatch(/data-theme="fresh"/);
    expect(result.recovered.theme).toBe('fresh');
    expect(result.recovered.changes).toMatch(/深蓝|风格/);
  });

  it('refuses the real revision that closed the deck early, instead of taking a smaller object inside it', () => {
    const text = fixture('poc/revise-closed-early.txt');
    expect(isStrictJson(text)).toBe(false);
    const failure = expectError({ content: text }, 422, 'CONTENT_UNUSABLE');
    expect(failure.detail).toMatchObject({ reason: expect.stringMatching(/no JSON value with the required structure/) });
  });

  it('accepts the answer the same model gave on retry, unchanged', () => {
    const text = fixture('poc/revise-retry.txt');
    expect(isStrictJson(text)).toBe(true);
    const result = compose({ content: text });
    expect(result.pages.filter((page) => page.layout !== 'toc')).toHaveLength(10);
    expect(result.warnings).toEqual([]);
    expect(result.recovered.theme).toBe('fresh');
  });

  it('a theme asked for in the request wins over the one the model named', () => {
    const text = fixture('poc/revise-retry.txt');
    expect(compose({ content: text, style: { theme: 'dark' } }).html).toMatch(/data-theme="dark"/);
    const unknown = compose({ content: { theme: 'neon', slides: [slide({ bullets: ['一'] })] } });
    expect(unknown.html).toMatch(/data-theme="navy"/);
    expect(unknown.warnings.join(' ')).toMatch(/neon/);
  });

  it('finds the JSON inside courtesy text and a code fence', () => {
    const inner = JSON.stringify({ slides: [slide({ bullets: ['一'] }), slide({ bullets: ['二'] })] });
    const result = compose({ content: `好的，以下是您要的内容：\n\`\`\`json\n${inner}\n\`\`\`\n\n希望对您有帮助！`, cover: false });
    expect(result.pages).toHaveLength(2);
    expect(result.warnings).toEqual([]);
  });

  it('closes brackets in an answer that stops mid-string instead of dropping the pages before it', () => {
    const text = '{"title":"截断","slides":[{"title":"甲","bullets":["甲一","甲二"]},{"title":"乙","bullets":["乙一","乙';
    const result = compose({ content: text, cover: false });
    expect(result.warnings).toContainEqual('content 里的 JSON 缺少闭合括号，已自动补齐');
    expect(result.pages.map((page) => page.title)).toEqual(['甲', '乙']);
    expect(bodies(result.html)).toContain('甲一');
    expect(bodies(result.html)).toContain('乙一');
  });

  it('refuses text that holds no complete JSON object', () => {
    expectError({ content: '抱歉，我无法完成这个请求。' }, 422, 'CONTENT_UNUSABLE');
  });

  it('refuses an object without slides, pages or blocks instead of taking a smaller object inside it', () => {
    const failure = expectError({ content: { answer: { note: 'ok' }, meta: { pages: 3 } } }, 422, 'CONTENT_SHAPE');
    expect(failure.message).toMatch(/slides|pages|blocks/);
  });
});

describe('compose: documents', () => {
  const report = {
    title: '试点总结报告',
    blocks: [
      { type: 'h1', text: '试点总结报告' },
      { type: 'p', text: '引言一句话。' },
      { type: 'h2', text: '一、背景' },
      { type: 'p', text: '背景段落。' },
      { type: 'h3', text: '（一）范围' },
      { type: 'ul', items: ['要点一', '要点二'] },
      { type: 'h2', text: '二、成果' },
      { type: 'table', header: ['类型', '数量'], rows: [['PDF', '1240']], caption: '解析样本' },
      { type: 'image', src: PNG, caption: '架构示意' },
      { type: 'quote', text: '一句提示' },
      { type: 'h2', text: '三、计划' },
      { type: 'ol', items: ['第一步', '第二步'] },
    ],
  };

  const doc = (extra: Partial<ComposeInput> = {}): ComposeResult => compose({ content: report, kind: 'document', ...extra });

  it('makes one section per chapter and does not repeat the title in the body', () => {
    const result = doc();
    // Contents, then the introduction that precedes the first chapter, then three chapters.
    expect(layouts(result)).toEqual(['cover', 'toc', 'flow', 'flow', 'flow', 'flow']);
    expect(result.decisions.at(-1)?.why).toMatch(/分页为 A4/);
    const out = bodies(result.html);
    const flowPages = out.split('<section class="page"').slice(1).filter((section) => section.includes('data-layout="flow"'));
    expect(flowPages).toHaveLength(4);
    expect(flowPages.join('')).toContain('<h2 id="h-1">一、背景</h2>');
    expect(flowPages.join('')).toContain('<h3 id="h-2">（一）范围</h3>');
    // The title lives on the cover only; no chapter page repeats it as a heading.
    expect(flowPages.join('')).not.toContain('<h1');
    // The contents lists chapters and their sub-headings.
    expect(out).toMatch(/class="toc-item[^"]*toc-l2"/);
  });

  it('turns blocks into headings, paragraphs, lists, a table and a picture', () => {
    const out = bodies(doc({ cover: false, toc: false }).html);
    expect(out).toContain('<p>背景段落。</p>');
    expect(out).toContain('<ul><li>要点一</li><li>要点二</li></ul>');
    expect(out).toContain('<ol><li>第一步</li><li>第二步</li></ol>');
    expect(out).toContain('<table><thead><tr><th>类型</th><th>数量</th></tr></thead><tbody><tr><td>PDF</td><td>1240</td></tr></tbody></table><p class="caption">解析样本</p>');
    expect(out).toContain(`<figure><img src="${PNG}" alt="架构示意"><figcaption class="caption">架构示意</figcaption></figure>`);
    expect(out).toContain('<blockquote>一句提示</blockquote>');
  });

  it('names the document after its lone outer heading when no title is given, and does not repeat it in the body', () => {
    const blocks = [{ type: 'h1', text: '无标题文档的标题' }, { type: 'h2', text: '第一章' }, { type: 'p', text: '正文。' }];
    const result = compose({ content: { blocks }, kind: 'document' });
    expect(result.html).toContain('<title>无标题文档的标题</title>');
    // In the title element, as the cover's own title attribute and on the cover: never again in the body.
    expect(result.html.split('无标题文档的标题')).toHaveLength(4);
    expect(result.html).toContain('<div class="doccover"><h1>无标题文档的标题</h1>');
    expect(bodies(result.html).split('data-layout="flow"')[1]).not.toContain('无标题文档的标题');
    expect(layouts(result)).toEqual(['cover', 'flow']);
  });

  it('treats chapters as the top level when there is no heading above them', () => {
    const blocks = [{ type: 'h2', text: '第一章' }, { type: 'p', text: '正文。' }, { type: 'h2', text: '第二章' }, { type: 'p', text: '正文。' }, { type: 'h2', text: '第三章' }, { type: 'p', text: '正文。' }];
    const result = compose({ content: { title: '命名文档', blocks }, kind: 'document' });
    expect(result.html).toContain('<h2 id="h-1">第一章</h2>');
    expect(layouts(result).slice(2)).toEqual(['flow', 'flow', 'flow']);
  });

  it('accepts the document kinds a model or user may write', () => {
    for (const kind of ['document', 'docx', 'word', 'word文档', 'W3', 'Word 文档']) {
      expect(composeDocument({ content: report, kind }).pages[0]?.layout).toBe('cover');
    }
  });

  it('converts content shaped for the other kind instead of refusing it', () => {
    const fromBlocks = compose({ content: report, kind: 'slides' });
    expect(fromBlocks.warnings.join(' ')).toMatch(/已按标题拆成幻灯片/);
    expect(layouts(fromBlocks)[0]).toBe('cover');
    const fromSlides = compose({ content: { slides: [slide({ bullets: ['一', '二'] }), slide({ bullets: ['三'] })] }, kind: 'document' });
    expect(fromSlides.warnings.join(' ')).toMatch(/已转换成文档段落/);
    expect(layouts(fromSlides)).toContain('flow');
  });
});

describe('compose: invalid input', () => {
  it.each([
    ['an unknown kind', { content: { slides: [slide({ bullets: ['一'] })] }, kind: 'poster' }, 400, 'INVALID_KIND'],
    ['content that is a number', { content: 42 }, 400, 'INVALID_CONTENT'],
    ['empty content', { content: '' }, 422, 'EMPTY_CONTENT'],
    ['a style that is not an object', { content: { slides: [slide({ bullets: ['一'] })] }, style: 'navy' }, 400, 'INVALID_STYLE'],
    ['slides without any content', { content: { slides: [{}, { title: '' }] } }, 422, 'EMPTY_DOCUMENT'],
    ['a document without any text', { content: { blocks: [] }, kind: 'document' }, 422, 'EMPTY_DOCUMENT'],
  ])('%s is refused with %s', (_name, input, status, code) => {
    expectError(input, status, code);
  });

  it('a slide that is not an object is dropped, and a deck of only such slides is refused', () => {
    const mixed = compose({ content: { slides: ['只有一句话的幻灯片', slide({ bullets: ['有正文'] })] }, cover: false });
    expect(mixed.pages).toHaveLength(1);
    expect(mixed.warnings.join(' ')).toMatch(/只有标题没有正文/);
    const failure = expectError({ content: { slides: ['只有一句话的幻灯片', '另一句'] }, cover: false }, 422, 'EMPTY_DOCUMENT');
    expect(failure.detail).toEqual({ slides: 2 });
  });
});

describe('compose output needs no cleaning', () => {
  it('sanitising a composed document returns it byte for byte', () => {
    const inputs: Partial<ComposeInput>[] = [
      { content: { title: '甲', slides: [slide({ bullets: long(9) }), slide({ chart: { items: [{ label: 'a', value: 1 }] } }), slide({ image: PNG, bullets: ['说明'] })] } },
      {
        content: {
          title: '丙',
          slides: [
            slide({ layout: 'cover', kicker: '栏目', title: '丙', lead: '副标题', meta: '甲 · 2026 年' }),
            slide({ layout: 'cover', title: '长'.repeat(29) }),
            slide({ layout: 'process', steps: [{ title: '需求调研', desc: '梳理场景' }, { title: '知识接入', desc: '迁移文档' }] }),
            slide({ layout: 'timeline', steps: [{ label: '第 1 个月', title: '需求调研', desc: '梳理场景' }] }),
            slide({ layout: 'architecture', layers: [{ name: '应用层', items: ['智能问答'] }, { name: '数据层', items: ['知识库'] }] }),
            slide({ layout: 'compare', table: { header: ['对比项', '甲', '乙'], rows: [['一', '二', '三']] } }),
            slide({ columns: [{ heading: '甲', points: ['一'], icon: 'users' }] }),
            slide({ stats: [{ value: '3 类', label: '甲', icon: 'clock' }] }),
          ],
        },
      },
      { content: { title: '乙', blocks: [{ type: 'h2', text: '章' }, { type: 'p', text: '段。' }, { type: 'table', header: ['a'], rows: [['1']] }] }, kind: 'document' },
      { content: fixture('poc/fenced-deck.txt') },
      { content: fixture('poc/revise-missing-brace.txt') },
    ];
    for (const input of inputs) {
      const result = compose(input);
      const clean = sanitizeDocument(result.html);
      expect(clean.html).toBe(result.html);
      expect(clean.removed).toEqual([]);
      expect(clean.repaired).toEqual([]);
    }
  });
});
