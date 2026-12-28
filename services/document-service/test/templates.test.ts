/**
 * The templates laid out by the service itself: for content within the limits the
 * prompt sets, every page comes out clean (no overflow, no overlap) at every
 * density. The health check reads the real layout; this suite is where an
 * estimate in compose that is too optimistic shows up.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { composeDocument } from '../src/document/compose.js';
import type { DensityId } from '../src/design/constants.js';
import { countPdfPages } from '../src/render/pdf.js';
import { Renderer } from '../src/render/render.js';
import { readZip, stopTestBrowser, testBrowser } from './helpers.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const DENSITIES: DensityId[] = ['compact', 'normal', 'comfortable'];
const thirty = (i: number): string => `第${i}条要点说明文字内容一共三十个字符左右的情况`;
const sixty = (i: number): string => `第${i}条要点说明文字内容一共六十个字符左右的情况，超出提示词给单条要点规定的长度，用来确认系统排版不会因此溢出页面。`;
const CALLOUT = '一句话结论，大约三十个字符左右的长度用于验证提示框的高度是否合适。';
const LABELS = ['沉淀文档总数', '员工活跃率', '平均查找耗时', '用户满意度'];
const cards = (values: string[]): Record<string, unknown>[] => values.map((value, i) => ({ value, label: LABELS[i % 4], note: '试点期末调研' }));
const COLUMNS = ['部门名称', '文档数量', '周活跃率', '耗时降幅', '负责人', '备注说明', '完成情况', '下一步'];
const CELLS = ['研发部门', '1,037', '91%', '78%', '信息中心', '抽样复核', '已经完成', '继续推广'];

const table = (rows: number, columns = 4): Record<string, unknown> => ({
  header: COLUMNS.slice(0, columns),
  rows: Array.from({ length: rows }, (_, i) => CELLS.slice(0, columns).map((cell, c) => (c ? cell : `${cell}${i + 1}`))),
});

/** One slide per case: content a model may send under the prompt's rules, and a few cases a little beyond them. */
const CASES: Record<string, Record<string, unknown>> = {
  'bullets: 6 x 30 chars + callout': { title: '页标题文字比较长一点的情况', kicker: '01 栏目名称', bullets: Array.from({ length: 6 }, (_, i) => thirty(i)), callout: CALLOUT },
  'bullets: 9 x 30 chars': { title: '要点很多的一页', bullets: Array.from({ length: 9 }, (_, i) => thirty(i)) },
  'bullets: 6 x 60 chars + callout': { title: '要点很长的一页', bullets: Array.from({ length: 6 }, (_, i) => sixty(i)), callout: CALLOUT },
  'bullets: long title and lead': {
    title: '这是一个明显超过一行长度因而在页面上会折行显示的很长很长的页面标题文字',
    kicker: '01 栏目',
    lead: '这是一段导语，用来说明本页要讲的内容，长度大约五十个字左右，用来确认导语占了高度之后正文仍然放得下。',
    bullets: Array.from({ length: 4 }, (_, i) => thirty(i)),
  },
  'table: 7 rows': { title: '分部门使用情况对比', kicker: '04 部门数据', table: table(7) },
  'table: 12 rows': { title: '分部门使用情况对比', kicker: '04 部门数据', table: table(12) },
  'table: 6 rows + callout': { title: '分部门使用情况对比', kicker: '04 部门数据', table: table(6), callout: CALLOUT },
  'table: 3 rows + 3 bullets + callout': { title: '分部门使用情况对比', kicker: '04 部门数据', bullets: [thirty(1), thirty(2), thirty(3)], table: table(3), callout: CALLOUT },
  'table: 8 columns, 4-char cells': { title: '八列的宽表格', table: { header: COLUMNS, rows: Array.from({ length: 6 }, () => CELLS) } },
  'table: 8 columns, 7-char cells': {
    title: '八列的宽表格',
    table: { header: ['研发部门第一组', '文档数量一千', '活跃率九成一', '降幅七成八', '信息中心负责', '抽样复核通过', '已经完成验收', '继续推广使用'], rows: Array.from({ length: 6 }, () => ['研发部门第一组', '文档数量一千', '活跃率九成一', '降幅七成八', '信息中心负责', '抽样复核通过', '已经完成验收', '继续推广使用']) },
  },
  'two-column: 4 columns x 6 points': { title: '实施路径与范围', kicker: '05 实施方案', columns: Array.from({ length: 4 }, (_, c) => ({ heading: `第${c + 1}阶段说明`, points: Array.from({ length: 6 }, (_, i) => thirty(i)) })) },
  'two-column: 6 columns x 4 points': { title: '实施路径与范围', kicker: '05 实施方案', columns: Array.from({ length: 6 }, (_, c) => ({ heading: `第${c + 1}阶段`, points: Array.from({ length: 4 }, (_, i) => thirty(i).slice(0, 16)) })) },
  'two-column: 2 columns x 8 points': { title: '实施路径与范围', kicker: '05 实施方案', columns: Array.from({ length: 2 }, (_, c) => ({ heading: `第${c + 1}阶段说明`, points: Array.from({ length: 8 }, (_, i) => thirty(i)) })) },
  'two-column: 3 columns x 3 points + callout': { title: '实施路径与范围', kicker: '05 实施方案', columns: Array.from({ length: 3 }, (_, c) => ({ heading: `第${c + 1}阶段说明`, points: Array.from({ length: 3 }, (_, i) => thirty(i)) })), callout: CALLOUT },
  'chart: 10 bars, 3-char labels': { title: '月度文档增长趋势', kicker: '03 运营数据', chart: { items: Array.from({ length: 10 }, (_, i) => ({ label: `${i + 1}月`, value: 310 + i * 57 })) } },
  'chart: 10 bars, 4-char labels': { title: '月度文档增长趋势', kicker: '03 运营数据', chart: { items: Array.from({ length: 10 }, (_, i) => ({ label: `第${i + 1}月份`, value: 310 + i * 57 })) } },
  'chart: 8 bars, 6-char labels': { title: '月度文档增长趋势', kicker: '03 运营数据', chart: { items: Array.from({ length: 8 }, (_, i) => ({ label: `第${i + 1}个月份统计`, value: 310 + i * 57 })) } },
  'chart: 14 bars': { title: '月度文档增长趋势', kicker: '03 运营数据', chart: { items: Array.from({ length: 14 }, (_, i) => ({ label: `${i + 1}月`, value: 310 + i * 57 })) } },
  'chart: 3 lead-in bullets + callout': { title: '月度文档增长趋势', kicker: '03 运营数据', bullets: [thirty(1), thirty(2), thirty(3)], chart: { items: Array.from({ length: 6 }, (_, i) => ({ label: `${i + 1}月`, value: 310 + i * 57 })) }, callout: CALLOUT },
  'image-text: 4 bullets': { title: '图文页标题', kicker: '06 图文', image: PNG, bullets: Array.from({ length: 4 }, (_, i) => thirty(i)) },
  'image-text: 8 bullets': { title: '图文页标题', kicker: '06 图文', image: PNG, bullets: Array.from({ length: 8 }, (_, i) => thirty(i)) },
  'image-text: 3 bullets + callout': { title: '图文页标题', kicker: '06 图文', image: PNG, bullets: [thirty(1), thirty(2), thirty(3)], callout: CALLOUT },
  'stats: 8 short values': { title: '试点核心成果一览', kicker: '02 核心成果', stats: cards(['1,286', '85%', '92%', '7个', '3项', '12人', '2大', '40分']) },
  'stats: 8 five-char values': { title: '试点核心成果一览', kicker: '02 核心成果', stats: cards(['1,286个', '85%以上', '40分→8分', '92%以上', '3个部门', '2大分区', '3项目标', '12人团队']) },
  'stats: 8 eight-char values': { title: '试点核心成果一览', kicker: '02 核心成果', stats: cards(['累计1,286篇', '活跃率85%', '四十分钟降八分钟', '满意度92%', '试点3个部门', '知识2大分区', '试点3项目标', '种子用户12人']) },
  'stats: 8 ten-char values': { title: '试点核心成果一览', kicker: '02 核心成果', stats: cards(['累计沉淀文档数', '员工周活跃率', '平均查找耗时', '用户满意程度', '试点覆盖部门', '知识分区数量', '试点目标数量', '种子用户规模']) },
  'stats: 12 short values': { title: '试点核心成果一览', kicker: '02 核心成果', stats: Array.from({ length: 12 }, (_, i) => ({ value: String(100 + i * 7), label: '指标名称', note: '说明' })) },
  'stats: 8 short values + callout': { title: '试点核心成果一览', kicker: '02 核心成果', stats: cards(['1,286', '85%', '92%', '7个', '3项', '12人', '2大', '40分']), callout: CALLOUT },
  'stats: 3 long values': {
    title: '试点核心成果一览',
    kicker: '02 核心成果',
    stats: [{ value: '平均查找耗时四十分钟', label: '试点前', note: '' }, { value: '平均查找耗时八分钟', label: '试点后', note: '' }, { value: '降幅八成', label: '变化', note: '三个月试点' }],
  },
  'stats: 4 cards with icons': {
    title: '平台核心能力一览',
    kicker: '02 核心能力',
    stats: [
      { value: '3 类', label: '智能问答', note: '基于知识库', icon: 'message' },
      { value: '92%', label: '检索准确率', note: '试点期末调研', icon: 'search' },
      { value: '5 分钟', label: '文档入库', note: '平均处理耗时', icon: 'file' },
      { value: '24 小时', label: '权限审计', note: '全程留痕可查', icon: 'shield' },
    ],
  },
  'two-column: 3 columns with icons': {
    title: '三类用户得到什么',
    kicker: '03 方案价值',
    columns: Array.from({ length: 3 }, (_, c) => ({ heading: `第${c + 1}类用户的价值`, points: Array.from({ length: 4 }, (_, i) => thirty(i)), icon: (['users', 'briefcase', 'chart'] as const)[c] })),
  },
  'process: 6 short steps': {
    title: '实施路径',
    kicker: '05 实施方案',
    layout: 'process',
    steps: Array.from({ length: 6 }, (_, i) => ({ title: `第${i + 1}阶段`, desc: '完成这一阶段的工作' })),
  },
  'process: 4 long steps + callout': {
    title: '实施路径',
    kicker: '05 实施方案',
    layout: 'process',
    callout: CALLOUT,
    steps: Array.from({ length: 4 }, (_, i) => ({ title: `第${i + 1}阶段说明`, desc: sixty(i) })),
  },
  'timeline: 5 steps': {
    title: '推广计划',
    kicker: '06 推广计划',
    layout: 'timeline',
    steps: Array.from({ length: 5 }, (_, i) => ({ label: `第 ${i + 1} 个月`, title: `第${i + 1}阶段`, desc: thirty(i) })),
  },
  'timeline: 6 long steps + callout': {
    title: '推广计划',
    kicker: '06 推广计划',
    layout: 'timeline',
    callout: CALLOUT,
    steps: Array.from({ length: 6 }, (_, i) => ({ label: `第 ${i + 1} 个月`, title: `第${i + 1}阶段`, desc: sixty(i) })),
  },
  'architecture: 5 layers': {
    title: '系统总体架构',
    kicker: '03 解决方案',
    layout: 'architecture',
    layers: [
      { name: '用户层', items: ['网页端', '移动端', '办公插件'] },
      { name: '应用层', items: ['智能问答', '智能搜索', '写作助手', '知识图谱'] },
      { name: '能力层', items: ['文档解析', '向量检索', '权限控制'] },
      { name: '数据层', items: ['知识库', '向量库', '元数据'] },
      { name: '基础设施层', items: ['容器平台', '对象存储', '数据库'] },
    ],
  },
  'architecture: 4 layers of 6 items + callout': {
    title: '系统总体架构',
    kicker: '03 解决方案',
    layout: 'architecture',
    callout: CALLOUT,
    layers: Array.from({ length: 4 }, (_, l) => ({ name: `第${l + 1}层名称`, items: Array.from({ length: 6 }, (_, i) => `模块名称${i + 1}号`) })),
  },
  'compare: 6 rows': {
    title: '方案对比',
    kicker: '04 方案对比',
    layout: 'compare',
    table: { header: ['对比项', '传统方式', '本方案'], rows: Array.from({ length: 6 }, (_, i) => [`比较的方面${i + 1}`, '传统做法的一句话说明文字内容', '本方案的一句话说明文字内容情况']) },
  },
  'compare: 4 columns, 5 rows + callout': {
    title: '三种做法与本方案的对比',
    kicker: '04 方案对比',
    layout: 'compare',
    callout: CALLOUT,
    table: {
      header: ['对比项', '做法一', '做法二', '本方案'],
      rows: Array.from({ length: 5 }, (_, i) => [`比较的方面${i + 1}`, '第一种做法的说明文字', '第二种做法的说明文字', '本方案的说明文字内容']),
    },
  },
  'cover: long title and lead': {
    layout: 'cover',
    kicker: '栏目标签',
    title: '企业知识库平台三个月试点工作总结汇报会',
    lead: '以知识沉淀驱动组织效率提升，三个月试点的情况总结与下一步安排，面向管理层汇报。',
    meta: '信息化管理部 · 2025年6月',
  },
};

let renderer: Renderer;

beforeAll(() => {
  renderer = new Renderer(testBrowser());
});
afterAll(stopTestBrowser);

describe('templates: every layout is clean at every density', () => {
  for (const density of DENSITIES) {
    for (const [label, slide] of Object.entries(CASES)) {
      it(`${label} [${density}]`, async () => {
        // Every deck carries one ordinary page after the page under test: a bare cover is refused.
        const content = { slides: [slide, { title: '正文页', bullets: ['第一条要点说明文字', '第二条要点说明文字', '第三条要点说明文字'] }] };
        const composed = composeDocument({ content, kind: 'slides', style: { density }, cover: false, toc: false });
        const { manifest, zip } = await renderer.render({ html: composed.html, formats: ['pdf'], screenshot: false });
        expect(manifest.health.issues.filter((issue) => issue.severity === 'error').map((issue) => `${issue.page}/${issue.code}: ${issue.detail}`)).toEqual([]);
        // The slide under test produced at least one page, and the PDF prints each page exactly once.
        expect(composed.pages.length).toBeGreaterThanOrEqual(2);
        expect(countPdfPages(readZip(zip)['document.pdf'] ?? new Uint8Array())).toBe(manifest.pages.length);
      }, 60_000);
    }
  }
});

describe('templates: a long table of contents', () => {
  for (const density of DENSITIES) {
    it(`30 slides get a contents that fits and names the right pages [${density}]`, async () => {
      const slides = Array.from({ length: 30 }, (_, i) => ({ title: `第${i + 1}项工作的总结与说明`, kicker: `0${(i % 9) + 1} 栏目`, bullets: [thirty(i), thirty(i + 1), thirty(i + 2)] }));
      const composed = composeDocument({ content: { slides }, kind: 'slides', style: { density } });
      // As many pages as the entries need at this density: at least two, each after the first marked as a continuation.
      const contents = composed.pages.filter((page) => page.layout === 'toc').map((page) => page.title);
      expect(contents.length).toBeGreaterThanOrEqual(2);
      expect(contents.slice(1).every((title) => title === '目录（续）')).toBe(true);
      // Every entry carries the number of the page it names.
      const entries = composed.spec.pages
        .filter((page) => page.layout === 'toc')
        .flatMap((page) => [...(page.body ?? '').matchAll(/<span class="toc-text">([^<]*)<\/span><span class="toc-dots"><\/span><span class="toc-page">(\d+)<\/span>/g)]);
      expect(entries).toHaveLength(30);
      for (const match of entries) {
        expect(composed.pages[Number(match[2]) - 1]?.title).toBe((match[1] ?? '').split('　').at(-1));
      }
      const { manifest, zip } = await renderer.render({ html: composed.html, formats: ['pdf'], screenshot: false });
      expect(manifest.health.issues.filter((issue) => issue.severity === 'error')).toEqual([]);
      expect(countPdfPages(readZip(zip)['document.pdf'] ?? new Uint8Array())).toBe(manifest.pages.length);
    }, 60_000);
  }
});
