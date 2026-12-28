/**
 * The template path: the model only supplies content, the system owns the layout.
 *
 * Every text field is escaped (text is text: markup found in content is shown
 * as text). The service picks a layout for each page the model did not pin
 * down, splits pages that hold more than one page worth of content, and
 * generates the cover, table of contents, running header and footer.
 */
import { badRequest, unprocessable } from '../errors.js';
import {
  AUTO_TOC_MIN_PAGES,
  BULLETS_PER_PAGE,
  DENSITY_SCALE,
  normalizeDensity,
  normalizeFontStack,
  normalizeLayout,
  normalizeTheme,
  type DensityId,
  type FontStackId,
  type LayoutId,
  type Orientation,
  type PageKind,
  type ThemeId,
} from '../design/constants.js';
import {
  blockDataOf,
  checkUnits,
  slideDataOf,
  textOf,
  type BlockData,
  type ChartItem,
  type LayerData,
  type SlideData,
  type StatCard,
  type StatSize,
  type StepData,
  type TableData,
} from './coerce.js';
import { hexColor, inkOn, type Brand } from '../design/brand.js';
import { suggestIcon, type IconName } from '../design/icons.js';
import { themes } from '../design/themes.js';
import { BODY_WIDTH, emWidth, lineCount } from './estimate.js';
import { extractJson } from './json.js';
import { buildDocument, escapeText, makeFooter, makeHeader, type DocSpec, type PageSpec } from './page-doc.js';
import { htmlJsonToMarkup, sanitizeDocument } from './sanitize.js';

export interface PageInfo {
  /** 1-based page number: the same number as `data-page`, the screenshot file and `health.issues[].page`. */
  index: number;
  layout: LayoutId;
  title: string;
}

export interface LayoutDecision {
  page: number;
  layout: LayoutId;
  /** Human-readable reason, in Chinese: shown to users and fed back to the model. */
  why: string;
}

/** What a model said about its own answer, passed through for the caller to show or log. */
export interface Recovered {
  /** The theme the model named in its answer, when it named a valid one. */
  theme: string | null;
  /** What a revision says it changed, when the answer carries it. */
  changes: string | null;
}

/** The style a document was laid out in: what the service applied, after anything it changed to meet the request. */
export interface AppliedStyle {
  theme: ThemeId;
  density: DensityId;
  fonts: FontStackId;
  /** The brand colours in place of the theme's accents, when the document has any. */
  brand?: Brand;
}

export interface ComposeResult {
  /** Canonical page document: ready for /v1/render and for previewing as it is. */
  html: string;
  pages: PageInfo[];
  decisions: LayoutDecision[];
  warnings: string[];
  recovered: Recovered;
  spec: DocSpec;
  style: AppliedStyle;
}

/**
 * Request fields, unvalidated.
 * `layout_hints` is either an array whose item i applies to the i-th slide or block,
 * or an object keyed by 1-based slide number such as `{ "2": "chart" }`.
 */
export interface ComposeInput {
  content: unknown;
  kind?: unknown;
  style?: unknown;
  layout_hints?: unknown;
  cover?: unknown;
  toc?: unknown;
  /** Additive, optional: false omits the running header and footer. */
  header_footer?: unknown;
  /**
   * How many pages the whole document was asked to have, cover included. Given,
   * no contents page is added of the service's own, because it would make one
   * page more than was asked for; and a deck that comes out with another number
   * of pages says so in its warnings.
   */
  pages?: unknown;
  /**
   * How strictly `pages` is meant. `exact` (the default) is a count to meet; `about`
   * allows a tenth either way; `least` is a floor; `most` is a ceiling.
   */
  pages_rule?: unknown;
  /**
   * Which way a document's pages are turned: `landscape` for A4 landscape;
   * `portrait`, or nothing, is the portrait page. Slides name none.
   */
  orientation?: unknown;
}

interface Style {
  theme: ThemeId;
  density: DensityId;
  fonts: FontStackId;
  brand?: Brand;
}

export type PagesRule = 'exact' | 'about' | 'least' | 'most';

interface Flags {
  /** null = decide automatically */
  cover: boolean | null;
  toc: boolean | null;
  headerFooter: boolean;
  /** Pages the whole document was asked to have, cover included; 0 when no number was asked for. */
  pages: number;
  pagesRule: PagesRule;
}

type ContentRecord = Record<string, unknown>;

/** A composed document before the entry adds what the model said about it. */
type Composed = Omit<ComposeResult, 'recovered'>;

const isRecord = (value: unknown): value is ContentRecord => value !== null && typeof value === 'object' && !Array.isArray(value);
/** A value as a message can show it: text as itself, anything else as JSON. */
const shown = (value: unknown): string => (typeof value === 'string' ? value : (JSON.stringify(value) ?? ''));

// ---- request fields ----------------------------------------------------------------

function parseKind(value: unknown): PageKind {
  if (value === undefined || value === null || value === '') return 'slides';
  const text = shown(value).trim().toLowerCase().replace(/[\s_-]+/g, '');
  if (['slides', 'slide', 'ppt', 'pptx', 'deck', '演示', '幻灯片'].includes(text)) return 'slides';
  if (['document', 'doc', 'docx', 'word', '文档', 'word文档', 'w3'].includes(text)) return 'document';
  throw badRequest('INVALID_KIND', 'kind must be "slides" or "document"', { kind: value });
}

function parseStyle(raw: unknown, warnings: string[]): Style {
  const style: Style = { theme: 'navy', density: 'normal', fonts: 'sans' };
  if (raw === undefined || raw === null) return style;
  if (!isRecord(raw)) throw badRequest('INVALID_STYLE', 'style must be an object');
  for (const key of Object.keys(raw)) {
    if (!['theme', 'density', 'fonts', 'brand'].includes(key)) warnings.push(`忽略了不支持的风格项 ${key.slice(0, 40)}`);
  }
  if (!isBlank(raw.theme)) {
    const theme = normalizeTheme(raw.theme);
    if (theme) style.theme = theme;
    else warnings.push(`风格 ${shown(raw.theme).slice(0, 40)} 不在内置范围内，改用默认风格 ${style.theme}`);
  }
  if (!isBlank(raw.density)) {
    const density = normalizeDensity(raw.density);
    if (density) style.density = density;
    else warnings.push(`疏密 ${shown(raw.density).slice(0, 40)} 无法识别，改用 ${style.density}`);
  }
  if (!isBlank(raw.fonts)) {
    const asked = typeof raw.fonts === 'string' ? raw.fonts : isRecord(raw.fonts) ? (raw.fonts.body ?? raw.fonts.heading) : raw.fonts;
    const fonts = normalizeFontStack(asked);
    if (fonts) style.fonts = fonts;
    else warnings.push('字体只能是 sans 或 serif（离线环境不下载字体），改用默认字体');
  }
  // A brand gives its primary colour and, with it, an accent. The accent alone may be left out: the theme's own stays.
  if (!isBlank(raw.brand)) {
    if (!isRecord(raw.brand)) warnings.push('品牌色 brand 要写成 { primary, accent } 两个 #RRGGBB 颜色，已忽略');
    else {
      const primary = hexColor(raw.brand.primary);
      const accent = hexColor(raw.brand.accent) ?? hexColor(themes[style.theme].vars['accent-2']);
      if (primary && accent) style.brand = { primary, accent, onPrimary: inkOn(primary), onAccent: inkOn(accent) };
      else warnings.push('品牌色的主色 primary 要写成 #RRGGBB，已忽略');
    }
  }
  return style;
}

const PAGES_RULES: Record<PagesRule, string[]> = {
  exact: ['exact', '正好', '精确', '严格'],
  about: ['about', 'around', 'approx', '左右', '大约', '上下'],
  least: ['least', 'atleast', 'minimum', 'min', '至少', '不少于', '不低于'],
  most: ['most', 'atmost', 'maximum', 'max', '不超过', '不多于', '最多', '以内'],
};

/** How strictly the page count is meant; a count with no rule given is one to meet exactly. */
function parsePagesRule(value: unknown, warnings: string[]): PagesRule {
  if (isBlank(value)) return 'exact';
  const text = shown(value).trim().toLowerCase().replace(/[\s_-]+/g, '');
  for (const rule of ['exact', 'about', 'least', 'most'] as const) {
    if (PAGES_RULES[rule].includes(text)) return rule;
  }
  warnings.push(`页数规则 ${shown(value).slice(0, 20)} 无法识别，按“正好这么多页”处理`);
  return 'exact';
}

/** How far apart "N 页左右" may be, as a share of N; never less than one page. */
const ABOUT_SLACK = 0.1;

/**
 * How far a document is from the page count that was asked for: 0 when it is what was
 * asked for, negative when pages are missing, positive when there are too many.
 */
export function pagesOff(flags: Pick<Flags, 'pages' | 'pagesRule'>, total: number): number {
  const asked = flags.pages;
  if (!asked) return 0;
  if (flags.pagesRule === 'least') return total >= asked ? 0 : total - asked;
  if (flags.pagesRule === 'most') return total <= asked ? 0 : total - asked;
  // Only "about" has slack. A count asked for on its own is one to meet exactly, page for page.
  if (flags.pagesRule === 'about' && Math.abs(total - asked) <= Math.max(1, Math.round(asked * ABOUT_SLACK))) return 0;
  return total - asked;
}

const OVER = '内容相近的页合并成一页，每页的内容要能在那一页放下，不要把一页的内容写到两页。';
const UNDER = '内容不够的按提纲补充，不要把一页拆成两页来凑，也不要加空白页。';

/**
 * What to say of a document that came out with `off` pages too many (positive) or too
 * few: the count it has against the count asked for, and what would bring it there.
 */
function countWarning(flags: Flags, total: number, kept: number, off: number, parts: string): string {
  const pages = flags.pages;
  const more = off > 0;
  if (flags.pagesRule === 'about') {
    return `要求 ${pages} 页左右，排版后是 ${total} 页（${parts}），${more ? '多' : '少'} ${Math.abs(off)} 页。${more ? OVER : UNDER}`;
  }
  if (flags.pagesRule === 'least') return `要求至少 ${pages} 页，排版后只有 ${total} 页（${parts}）。${UNDER}`;
  if (flags.pagesRule === 'most') return `要求不超过 ${pages} 页，排版后是 ${total} 页（${parts}），多 ${off} 页。${OVER}`;
  return `要求共 ${pages} 页，排版后是 ${total} 页（${parts}）。封面和目录都算在总页数里，内容页写 ${Math.max(0, pages - kept)} 页。${more ? OVER : UNDER}`;
}

const applied = (style: Style): AppliedStyle => ({ theme: style.theme, density: style.density, fonts: style.fonts, ...(style.brand ? { brand: style.brand } : {}) });

const hintOf = (item: unknown, warnings: string[]): LayoutId | null => {
  if (item === null || item === undefined || item === '' || (typeof item === 'string' && item.trim().toLowerCase() === 'auto')) return null;
  const layout = normalizeLayout(item);
  if (!layout) warnings.push(`版式提示 ${shown(item).slice(0, 40)} 无法识别，该页按内容自动选择`);
  return layout;
};

/** `{ "2": "chart" }` (1-based slide numbers) → a sparse list aligned with the slides. */
function hintsByKey(raw: ContentRecord, warnings: string[]): Array<LayoutId | null> {
  const list: Array<LayoutId | null> = [];
  for (const [key, value] of Object.entries(raw)) {
    const number = Number(key);
    if (!Number.isInteger(number) || number < 1) {
      warnings.push(`版式提示的键 ${key.slice(0, 20)} 不是页码，已忽略`);
      continue;
    }
    list[number - 1] = hintOf(value, warnings);
  }
  return list;
}

function parseHints(raw: unknown, warnings: string[]): Array<LayoutId | null> {
  if (raw === undefined || raw === null) return [];
  if (isRecord(raw)) return hintsByKey(raw, warnings);
  if (!Array.isArray(raw)) return [hintOf(raw, warnings)];
  return raw.map((item) => hintOf(item, warnings));
}

function parseFlag(value: unknown, name: string, warnings: string[]): boolean | null {
  if (value === undefined || value === null) return null;
  if (typeof value === 'boolean') return value;
  const text = shown(value).trim().toLowerCase();
  if (['true', '1', 'yes', 'on'].includes(text)) return true;
  if (['false', '0', 'no', 'off'].includes(text)) return false;
  warnings.push(`${name} 取值 ${shown(value).slice(0, 20)} 无法识别，按自动处理`);
  return null;
}

const ORIENTATION_WORDS: Record<Orientation, string[]> = {
  portrait: ['portrait', 'vertical', '纵向', '竖向', '竖版', '竖排'],
  landscape: ['landscape', 'horizontal', '横向', '横版', '横排', '横放'],
};

/** How the pages of a document are turned; undefined is the portrait page. What cannot be read is the portrait page too, and is said. */
function parseOrientation(value: unknown, kind: PageKind, warnings: string[]): Orientation | undefined {
  if (isBlank(value)) return undefined;
  const text = shown(value).trim().toLowerCase();
  const named = (Object.keys(ORIENTATION_WORDS) as Orientation[]).find((name) => ORIENTATION_WORDS[name].includes(text));
  if (!named) {
    warnings.push(`纸张方向 ${shown(value).slice(0, 20)} 无法识别，按纵向处理`);
    return undefined;
  }
  if (kind !== 'document') {
    warnings.push('幻灯片没有纸张方向，忽略了 orientation');
    return undefined;
  }
  // The portrait page is what a document has by itself: it is not written on the document.
  return named === 'landscape' ? 'landscape' : undefined;
}

/** The most pages a deck is laid out to when a count was asked for. */
const MAX_PAGES = 200;

/** The page count that was asked for, or 0 when none was: it has to be a whole number from 1 to MAX_PAGES. */
function parsePages(value: unknown, warnings: string[]): number {
  if (isBlank(value) || value === 0) return 0;
  const number = typeof value === 'number' ? value : Number(String(value).trim());
  if (Number.isInteger(number) && number >= 1 && number <= MAX_PAGES) return number;
  warnings.push(`页数 ${shown(value).slice(0, 20)} 不是 1 到 ${MAX_PAGES} 的整数，按内容多少排版`);
  return 0;
}

function parseFlags(input: ComposeInput, warnings: string[]): Flags {
  return {
    cover: parseFlag(input.cover, 'cover', warnings),
    toc: parseFlag(input.toc, 'toc', warnings),
    headerFooter: parseFlag(input.header_footer, 'header_footer', warnings) !== false,
    pages: parsePages(input.pages, warnings),
    pagesRule: parsePagesRule(input.pages_rule, warnings),
  };
}

// ---- content ----------------------------------------------------------------------

const hasContentShape = (value: unknown): boolean =>
  isRecord(value) &&
  (Array.isArray(value.slides) || Array.isArray(value.pages) || Array.isArray(value.blocks) ||
    (isRecord(value.deck) && Array.isArray(value.deck.slides)));

const isBlank = (value: unknown): boolean => value === undefined || value === null || (typeof value === 'string' && !value.trim());

/**
 * Reads `content`: an object as the contract defines, or a string holding a
 * model answer (prose, code fence, missing brace) from which the JSON is taken.
 */
function readContent(raw: unknown, warnings: string[]): ContentRecord {
  if (isBlank(raw)) throw unprocessable('EMPTY_CONTENT', 'content is empty', null);
  let value: unknown = raw;
  if (typeof raw === 'string') {
    try {
      const extracted = extractJson<unknown>(raw, hasContentShape);
      value = extracted.value;
      if (extracted.repaired) warnings.push('content 里的 JSON 缺少闭合括号，已自动补齐');
    } catch (err) {
      throw unprocessable('CONTENT_UNUSABLE', 'content is text but holds no complete JSON object with slides, pages or blocks', {
        reason: err instanceof Error ? err.message : String(err),
      });
    }
  }
  if (Array.isArray(value)) return { [value.every((item) => typeof item === 'string') ? 'blocks' : 'slides']: value };
  if (!isRecord(value)) throw badRequest('INVALID_CONTENT', 'content must be an object or a JSON string');
  // A revision wraps the deck: { theme, changes, deck: { slides } }.
  const flat = isRecord(value.deck) ? { ...value, ...value.deck } : value;
  if (!hasContentShape(flat)) {
    throw unprocessable('CONTENT_SHAPE', 'content has no slides, pages or blocks array', { keys: Object.keys(flat).slice(0, 20) });
  }
  return flat;
}

/** Document-shaped content asked for as slides: each top-level heading starts a slide. */
function slidesFromBlocks(blocks: unknown[]): ContentRecord[] {
  const slides: ContentRecord[] = [];
  const headingType = blocks.some((block) => isRecord(block) && (block.type === 'h1' || block.type === 'title')) ? ['h1', 'title'] : ['h1', 'h2', 'title'];
  for (const block of blocks) {
    const data = blockDataOf(block);
    if (!data.text && !data.items.length && !data.table && !data.image) continue;
    const isHeading = isRecord(block) && headingType.includes(String(block.type));
    if (isHeading && data.text) {
      slides.push({ title: data.text });
      continue;
    }
    let slide = slides.at(-1);
    if (!slide || slide.table || (slide.image && (data.table || data.image))) {
      slide = {};
      slides.push(slide);
    }
    if (data.type === 'table' && data.table) Object.assign(slide, { table: data.table, title: slide.title ?? data.text });
    else if (data.type === 'image' && data.image) Object.assign(slide, { image: data.image });
    else if (data.text) {
      const bullets = (slide.bullets as string[] | undefined) ?? [];
      Object.assign(slide, { bullets: [...bullets, ...data.text.split('\n').map((line) => line.trim()).filter(Boolean)] });
    }
  }
  return slides;
}

/** Slide-shaped content asked for as a document. */
function blocksFromSlides(slides: unknown[], deck: ContentRecord): BlockData[] {
  const text = (type: BlockData['type'], value: string): BlockData => ({ type, text: value, items: [], table: null, image: null, noindent: false });
  const list = (items: string[]): BlockData => ({ type: 'ul', text: '', items, table: null, image: null, noindent: false });
  const blocks: BlockData[] = [];
  if (typeof deck.title === 'string' && deck.title.trim()) blocks.push(text('h1', deck.title));
  if (typeof deck.subtitle === 'string' && deck.subtitle.trim()) blocks.push(text('p', deck.subtitle));
  for (const raw of slides) {
    const data = slideDataOf(raw);
    if (data.title) blocks.push(text('h2', data.title));
    if (data.lead) blocks.push(text('p', data.lead));
    if (data.bullets.length) blocks.push(list(data.bullets));
    for (const column of data.columns) {
      if (column.heading) blocks.push(text('h3', column.heading));
      if (column.points.length) blocks.push(list(column.points));
    }
    if (data.table) blocks.push({ type: 'table', text: '', items: [], table: data.table, image: null, noindent: false });
    if (data.stats.length) blocks.push(list(data.stats.map((card) => [card.value, card.label, card.note].filter(Boolean).join(' '))));
    if (data.chart) blocks.push({ type: 'table', text: '', items: [], table: { header: ['项目', '数值'], rows: data.chart.map((item) => [item.label, item.value]) }, image: null, noindent: false });
    if (data.image) blocks.push({ type: 'image', text: data.title, items: [], table: null, image: data.image, noindent: false });
    if (data.steps.length) blocks.push(list(data.steps.map((step) => [[step.label, step.title].filter(Boolean).join('　'), step.desc].filter(Boolean).join('：'))));
    for (const layer of data.layers) {
      if (layer.name) blocks.push(text('h3', layer.name));
      if (layer.items.length) blocks.push(list(layer.items));
    }
    if (data.callout) blocks.push(text('quote', data.callout));
  }
  return blocks;
}

// ---- templates -----------------------------------------------------------------------

/** Text with the two conventions models use everywhere: `**bold**` and `` `code` ``. Markup is escaped first. */
export function richText(text: string): string {
  let html = escapeText(text);
  html = html.replace(/\[([^\]\n]+)\]\([^)\n]*\)/g, '$1');
  html = html.replace(/\*\*([^*\n]+?)\*\*/g, '<b>$1</b>');
  html = html.replace(/`([^`\n]+)`/g, '<code>$1</code>');
  return html;
}

export const LAYOUT_LABEL: Record<LayoutId, string> = {
  cover: '封面',
  bullets: '要点',
  'two-column': '双栏',
  table: '表格',
  chart: '柱状图',
  'image-text': '图文',
  stats: '大数字卡片',
  process: '流程',
  timeline: '时间线',
  architecture: '架构',
  compare: '对比',
  toc: '目录',
  flow: '正文',
};

const bulletList = (items: string[], extraClass = ''): string =>
  items.length ? `<ul class="bullets${extraClass}"><li>${items.map(richText).join('</li><li>')}</li></ul>` : '';

const calloutHtml = (text: string): string => (text ? `<div class="callout">${richText(text)}</div>` : '');

const iconHtml = (icon: IconName | null): string => (icon ? `<span class="ico ico-${icon}"></span>` : '');

/** A page's table, with the few points written above it. */
function tableHtml(data: SlideData): string {
  if (!data.table) return '';
  const head = data.table.header.map((cell) => `<th>${richText(cell)}</th>`).join('');
  const rows = data.table.rows.map((row) => `<tr>${row.map((cell) => `<td>${richText(cell)}</td>`).join('')}</tr>`).join('');
  return `${bulletList(data.bullets, ' lead-in')}<table><thead><tr>${head}</tr></thead><tbody>${rows}</tbody></table>`;
}

/**
 * The steps of a process, as cards in a row with an arrow between two; or, down
 * a timeline, each on a node of a rail with the time or the phase above it.
 * `first` is the number of the first step on the page, so one that continues
 * another counts on. A step whose icon can be read off its words shows that
 * icon in its node instead of its number, unless the model named the icon.
 */
function stepsHtml(steps: StepData[], timeline: boolean, first: number): string {
  const rows = steps.map((step, at) => {
    const icon = iconHtml(step.icon ?? suggestIcon(`${step.title} ${step.label}`));
    const node = `<b class="step-no">${icon || at + first}</b>`;
    const body = [
      step.label ? `<span class="step-label">${richText(step.label)}</span>` : '',
      step.title ? `<h4>${richText(step.title)}</h4>` : '',
      step.desc ? `<p>${richText(step.desc)}</p>` : '',
    ].join('');
    if (timeline) return `<div class="step"><i class="track"></i>${node}<div class="step-body">${body}</div></div>`;
    return `<div class="step">${node}${body}</div>`;
  });
  return `<div class="steps${timeline ? ' vertical' : ''}">${rows.join(timeline ? '' : '<i class="arrow"></i>')}</div>`;
}

/** An architecture: its layers one above the other, each named in a band with what it holds beside it; the few points written above it. */
function architectureHtml(data: SlideData): string {
  const rows = data.layers
    .map((layer) => {
      const items = layer.items.map((item) => `<span>${richText(item)}</span>`).join('');
      return `<div class="layer"><h4>${iconHtml(layer.icon ?? suggestIcon(layer.name))}${richText(layer.name)}</h4><div class="layer-items">${items}</div></div>`;
    })
    .join('');
  return `${bulletList(data.bullets, ' lead-in')}<div class="arch">${rows}</div>`;
}

/** The columns of a table, every row padded to the widest one. */
const tableColumns = (table: { header: string[]; rows: string[][] }): number => Math.max(1, table.header.length, ...table.rows.map((row) => row.length));

/**
 * A comparison: the first column names what is compared, each column after it
 * is one side. Two columns are a list with a heading rather than two sides
 * against each other, so they are laid out as the table they are.
 */
function compareHtml(data: SlideData): string {
  const table = data.table;
  if (!table) return '';
  const columns = tableColumns(table);
  if (columns < 3) return tableHtml(data);
  const cells = (row: string[]): string[] => Array.from({ length: columns }, (_, at) => row[at] ?? '');
  const sides = (row: string[]): string => cells(row).slice(1).map((cell) => `<div class="cmp-cell">${richText(cell)}</div>`).join('');
  const head = `<div class="cmp-head"><h5 class="cmp-label"></h5><div class="cmp-cells">${cells(table.header).slice(1).map((cell) => `<h5 class="cmp-cell">${richText(cell)}</h5>`).join('')}</div></div>`;
  const rows = table.rows.map((row) => `<div class="cmp-row"><h5 class="cmp-label">${richText(cells(row)[0] ?? '')}</h5><div class="cmp-cells">${sides(row)}</div></div>`);
  return `${bulletList(data.bullets, ' lead-in')}<div class="compare">${head}${rows.join('')}</div>`;
}

function chartHtml(items: ChartItem[], bullets: string[], callout: string): string {
  const max = Math.max(...items.map((item) => item.number ?? 0), 1);
  const bars = items
    .map((item) => {
      // A value that is not a number still gets a token bar so its label stays on the axis.
      const height = item.number === null ? 2 : Math.max(2, Math.round((item.number / max) * 100));
      return `<div class="bar"><b>${richText(item.value)}</b><i style="height:${height}%"></i><span>${richText(item.label)}</span></div>`;
    })
    .join('');
  return `${bulletList(bullets, ' lead-in')}<div class="bars">${bars}</div>${calloutHtml(callout)}`;
}

function slideBody(data: SlideData, layout: LayoutId): string {
  switch (layout) {
    case 'two-column':
      return `<div class="cols">${data.columns
        .map((column) => `<div class="col"><i class="col-bar"></i>${column.heading ? `<h3>${iconHtml(column.icon ?? null)}${richText(column.heading)}</h3>` : ''}${column.points.length ? `<ul><li>${column.points.map(richText).join('</li><li>')}</li></ul>` : ''}</div>`)
        .join('')}</div>${calloutHtml(data.callout)}`;
    case 'table':
      return data.table ? `${tableHtml(data)}${calloutHtml(data.callout)}` : '';
    case 'image-text':
      return data.image ? `<div class="split">${bulletList(data.bullets)}<img src="${data.image}" alt="${escapeText(data.title)}"></div>${calloutHtml(data.callout)}` : '';
    case 'chart':
      return data.chart ? chartHtml(data.chart, data.bullets, data.callout) : '';
    case 'stats':
      return `<div class="stats">${data.stats
        .map((card) => `<div class="stat">${card.icon ? `<span class="ico ico-${card.icon}"></span>` : ''}<b class="${card.size ?? 'v-lg'}">${richText(card.value)}</b><span>${richText(card.label)}</span>${card.note ? `<small>${richText(card.note)}</small>` : ''}</div>`)
        .join('')}</div>${calloutHtml(data.callout)}`;
    case 'process':
    case 'timeline':
      return data.steps.length ? `${bulletList(data.bullets, ' lead-in')}${stepsHtml(data.steps, layout === 'timeline', data.stepsFrom ?? 1)}${calloutHtml(data.callout)}` : '';
    case 'architecture':
      return data.layers.length ? `${architectureHtml(data)}${calloutHtml(data.callout)}` : '';
    case 'compare':
      return data.table ? `${compareHtml(data)}${calloutHtml(data.callout)}` : '';
    default:
      return `${bulletList(data.bullets)}${calloutHtml(data.callout)}`;
  }
}

/** The three discs at the top right of every cover the service lays out; the stylesheet places them clear of the text. */
const COVER_ART = '<div class="cover-art"><i></i><i></i><i></i></div>';
/** What two lines of a cover title hold: 64px type in a column 600px wide. A longer title is set smaller (`.long-title`). */
const COVER_TITLE_EM = 18.75;

function coverBody(data: SlideData): string {
  const main = [
    data.kicker ? `<div class="kicker">${richText(data.kicker)}</div>` : '',
    data.title ? `<h1>${richText(data.title)}</h1>` : '',
    data.lead ? `<p class="lead">${richText(data.lead)}</p>` : '',
    '<div class="rule"></div>',
  ].join('');
  return [
    COVER_ART,
    `<div class="cover-main${emWidth(data.title) > COVER_TITLE_EM ? ' long-title' : ''}">${main}</div>`,
    data.meta ? `<div class="meta">${richText(data.meta)}</div>` : '',
  ].join('');
}

export function contentBody(data: SlideData, layout: LayoutId): string {
  return [
    data.kicker ? `<div class="kicker">${richText(data.kicker)}</div>` : '',
    data.title ? `<h2>${richText(data.title)}</h2>` : '',
    '<div class="rule"></div>',
    data.lead ? `<p class="lead">${richText(data.lead)}</p>` : '',
    slideBody(data, layout),
  ].join('');
}

interface TocEntry {
  title: string;
  kicker: string;
  /** Page number once known; 0 leaves the slot empty (filled in when a document is paginated). */
  page: number;
  /** Id of the heading this entry points at, for documents. */
  ref?: string;
  level?: number;
}

function tocBody(entries: TocEntry[], title: string): string {
  const items = entries
    .map((entry) => {
      const text = [entry.kicker, entry.title].filter(Boolean).join('　');
      const level = (entry.level ?? 1) > 1 ? ' toc-l2' : '';
      return `<li class="toc-item${level}"${entry.ref ? ` data-toc-ref="${entry.ref}"` : ''}><span class="toc-text">${richText(text)}</span><span class="toc-dots"></span><span class="toc-page">${entry.page > 0 ? entry.page : ''}</span></li>`;
    })
    .join('');
  return `<h2 class="toc-heading">${escapeText(title)}</h2><div class="rule"></div><ul class="toc${entries.length > 6 ? '' : ' single'}">${items}</ul>`;
}

// ---- layout decisions --------------------------------------------------------------------

export interface Planned {
  layout: LayoutId;
  data: SlideData;
  why: string;
}

const hasBody = (data: SlideData): boolean =>
  data.bullets.length > 0 || data.columns.length > 0 || !!data.table || !!data.chart || data.stats.length > 0 || !!data.image ||
  data.steps.length > 0 || data.layers.length > 0;

// ---- content read as a process, an architecture or a comparison ----------------------------

/** The arrows a model writes between the steps of a process. */
const ARROW = /\s*(?:→|⟶|➜|➔|⇒|⇨|▶|->|-->|=>)\s*/u;
/** What a step is numbered or boxed with: "1. 需求调研", "（一）方案设计". */
const STEP_TRIM = /^(?:\d{1,2}\s*[.、．)）]|[（(【\[][^）)】\]]*[）)】\]]\s*)|[。.；;]$/g;

/** The chain of step names a point is written as ("调研 → 设计 → 上线"), or null when it is not a chain. */
function chainOf(point: string): string[] | null {
  const parts = point.split(ARROW).map((part) => part.replace(STEP_TRIM, '').trim());
  return parts.length >= 3 && parts.every(Boolean) ? parts : null;
}

/**
 * A list of points as a process. Points written as chains joined by arrows give
 * the steps and the other points stay above them; when no point is a chain,
 * every point is one step, what precedes its colon being the step and what
 * follows its description. Null when the points do not make a process.
 */
export function processOfPoints(points: string[]): { steps: StepData[]; bullets: string[] } | null {
  const chains = points.map(chainOf);
  if (chains.some(Boolean)) {
    const steps = chains.flatMap((chain) => (chain ? chain.map((title) => ({ label: '', title, desc: '', icon: null })) : []));
    return steps.length ? { steps, bullets: points.filter((_, i) => !chains[i]) } : null;
  }
  if (points.length < 2 || points.length > 8) return null;
  const steps = points.flatMap((point) => {
    const text = point.trim();
    const split = /^([^：:]{2,16})[：:]\s*(.+)$/.exec(text);
    // A point that is a sentence rather than a step has no title to set large: it is the description alone.
    const [title, desc] = split ? [split[1] ?? '', split[2] ?? ''] : emWidth(text) <= 16 ? [text, ''] : ['', text];
    return title || desc ? [{ label: '', title, desc, icon: null }] : [];
  });
  return steps.length ? { steps, bullets: [] } : null;
}

/**
 * The process a page holds when nobody said it is one: every point that is a
 * chain is short names joined by arrows, three to eight of them, and the points
 * that are not chains are not paragraphs. Anything else may be arrows used for
 * something other than a flow, and stays a list.
 */
function processChain(points: string[]): { steps: StepData[]; bullets: string[] } | null {
  const chains = points.map(chainOf);
  if (!chains.some(Boolean)) return null;
  const nodes = chains.flatMap((chain) => chain ?? []);
  if (nodes.length < 3 || nodes.length > 8 || !nodes.every((node) => emWidth(node) <= 14)) return null;
  if (points.some((point, i) => !chains[i] && emWidth(point) > 30)) return null;
  return { steps: nodes.map((title) => ({ label: '', title, desc: '', icon: null })), bullets: points.filter((_, i) => !chains[i]) };
}

const ITEM_SPLIT = /[、，,；;|｜/]/;
const listOfItems = (text: string): string[] => text.split(ITEM_SPLIT).map((item) => item.trim()).filter(Boolean);
const shortName = (text: string): boolean => emWidth(text) > 0 && emWidth(text) <= 10;

/** The two-column table that is an architecture: its left column names the layers, its right says what each holds. */
function layersOfTable(table: TableData | null): LayerData[] | null {
  if (!table || tableColumns(table) !== 2 || table.rows.length < 2 || !table.rows.every((row) => shortName(row[0] ?? ''))) return null;
  return table.rows.map((row) => ({ name: row[0] ?? '', items: listOfItems(row[1] ?? ''), icon: null }));
}

/** Points that are layers: each names one before its colon and lists what it holds after it. */
export function layersOfPoints(points: string[]): LayerData[] | null {
  if (points.length < 2 || points.length > 8) return null;
  const split = points.map((point) => /^([^：:]{2,10})[：:]\s*(.+)$/.exec(point.trim()));
  if (!split.every(Boolean)) return null;
  return split.map((found) => ({ name: found?.[1] ?? '', items: listOfItems(found?.[2] ?? ''), icon: null }));
}

const UNIT_LABEL: Record<string, string> = { percent: '百分比', count: '数量', people: '人数', number: '数值' };

/** Units of a chart that would put different measures on one axis, else null. */
function mixedChart(data: SlideData): string[] | null {
  if (!data.chart || data.chart.length < 2) return null;
  const check = checkUnits(data.chart);
  return check.mixed ? check.units.map((unit) => UNIT_LABEL[unit] ?? unit) : null;
}

const drawable = (items: ChartItem[]): boolean => items.filter((item) => item.number !== null).length >= 2;

function canRender(layout: LayoutId, data: SlideData): boolean {
  switch (layout) {
    case 'bullets':
      return data.bullets.length > 0;
    case 'two-column':
      return data.columns.length > 0;
    case 'table':
      return !!data.table && data.table.rows.length > 0;
    case 'chart':
      return !!data.chart && drawable(data.chart) && !mixedChart(data);
    case 'image-text':
      return !!data.image;
    case 'stats':
      return data.stats.length > 0;
    case 'process':
    case 'timeline':
      return data.steps.length > 0;
    case 'architecture':
      return data.layers.length > 0;
    case 'compare':
      return !!data.table && data.table.rows.length > 0;
    default:
      return false;
  }
}

/** The same content reshaped for another layout, or null when it does not translate. */
function convertTo(layout: LayoutId, data: SlideData): SlideData | null {
  const base: SlideData = { ...data, bullets: [], columns: [], table: null, chart: null, stats: [], steps: [], layers: [] };
  switch (layout) {
    case 'stats': {
      const cards: StatCard[] = data.chart
        ? data.chart.map((item) => ({ value: item.value, label: item.label, note: '' }))
        : data.table && data.table.rows.every((row) => row.length >= 2)
          ? data.table.rows.map((row) => ({ value: row[1] ?? '', label: row[0] ?? '', note: row.slice(2).filter(Boolean).join(' ') }))
          : [];
      return cards.length ? { ...base, stats: cards } : null;
    }
    case 'table': {
      if (data.chart) return { ...base, table: { header: ['项目', '数值'], rows: data.chart.map((item) => [item.label, item.value]) } };
      if (data.stats.length) return { ...base, table: { header: ['指标', '数值', '说明'], rows: data.stats.map((card) => [card.label, card.value, card.note]) } };
      return null;
    }
    case 'bullets': {
      const bullets = [
        ...data.columns.flatMap((column) => column.points.map((point) => (column.heading ? `${column.heading}：${point}` : point))),
        ...data.stats.map((card) => [card.value, card.label, card.note].filter(Boolean).join(' ')),
        ...(data.chart ?? []).map((item) => `${item.label}：${item.value}`),
        ...(data.table?.rows ?? []).map((row) => row.filter(Boolean).join('；')),
        ...data.steps.map((step) => [[step.label, step.title].filter(Boolean).join('　'), step.desc].filter(Boolean).join('：')),
        ...data.layers.map((layer) => [layer.name, layer.items.join('、')].filter(Boolean).join('：')),
      ];
      return bullets.length ? { ...base, bullets } : null;
    }
    case 'process':
    case 'timeline': {
      // A table whose rows are a step and what is done in it, or groups that are steps, read as a process; so do points (see processOfPoints).
      const fromShape =
        data.table?.rows.length && data.table.rows.every((row) => row.length >= 2)
          ? {
              steps: data.table.rows.map((row) => ({ label: '', title: row[0] ?? '', desc: row.slice(1).filter(Boolean).join('；'), icon: null })),
              bullets: [] as string[],
            }
          : data.columns.length
            ? { steps: data.columns.map((column) => ({ label: '', title: column.heading, desc: column.points.join('；'), icon: column.icon ?? null })), bullets: [] as string[] }
            : null;
      const process = fromShape ?? processOfPoints(data.bullets);
      return process ? { ...base, ...process } : null;
    }
    case 'architecture': {
      const layers = data.columns.length
        ? data.columns.map((column) => ({ name: column.heading, items: column.points, icon: column.icon ?? null }))
        : (layersOfTable(data.table) ?? layersOfPoints(data.bullets));
      return layers?.length ? { ...base, layers } : null;
    }
    case 'compare':
      return data.table?.rows.length ? { ...base, table: data.table } : null;
    default:
      return null;
  }
}

function autoLayout(data: SlideData): LayoutId {
  if (data.stats.length) return 'stats';
  if (data.chart && drawable(data.chart)) return mixedChart(data) ? 'stats' : 'chart';
  if (data.layers.length) return 'architecture';
  if (data.steps.length) return data.steps.every((step) => step.label) ? 'timeline' : 'process';
  if (data.table?.rows.length) return 'table';
  if (data.image) return 'image-text';
  if (data.columns.length) return 'two-column';
  return 'bullets';
}

const AUTO_REASON: Partial<Record<LayoutId, string>> = {
  stats: '页面给了大数字卡片数据',
  chart: '页面给了同一单位的成组数值',
  architecture: '页面给了分层架构数据',
  process: '页面给了流程步骤',
  timeline: '页面给了带时间或阶段的步骤',
  table: '页面给了表格数据',
  'image-text': '页面带了图片',
  'two-column': '页面给了分组要点',
  bullets: '页面是要点列表',
};

function planSlide(data: SlideData, hint: LayoutId | null, explicit: LayoutId | null, sourcePage: number, warnings: string[]): Planned {
  const requested = hint ?? explicit;
  const mixed = mixedChart(data);

  // Figures in different units never share one axis, whoever asked for the chart.
  if (mixed && (requested === 'chart' || (!requested && !data.stats.length && !!data.chart))) {
    const cards = convertTo('stats', data);
    if (cards) return { layout: 'stats', data: cards, why: `图表各项的单位不同（${mixed.join('、')}），不能画在同一根坐标轴上，改用大数字卡片分开呈现` };
  }
  if (requested && canRender(requested, data)) {
    // A model that files a flow, an architecture or a comparison under "bullets" or "table" named the
    // shape it wrote them in, not what the page is. The caller's own hint is kept as it was given.
    const shaped = hint || (requested !== 'bullets' && requested !== 'table') ? null : reshape(data);
    if (shaped) return { ...shaped, why: `模型写了${LAYOUT_LABEL[requested]}；${shaped.why}` };
    return { layout: requested, data, why: hint ? `按版式提示使用${LAYOUT_LABEL[requested]}` : `模型指定了${LAYOUT_LABEL[requested]}版式` };
  }
  if (requested) {
    const converted = convertTo(requested, data);
    if (converted) return { layout: requested, data: converted, why: `按版式提示使用${LAYOUT_LABEL[requested]}，内容由页面上的其他数据转换而来` };
    const auto = autoPlan(data);
    warnings.push(`内容第 ${sourcePage} 页的版式提示 ${LAYOUT_LABEL[requested]} 没有可用数据，${auto.why}`);
    return { ...auto, why: `版式提示 ${LAYOUT_LABEL[requested]} 无法呈现；${auto.why}` };
  }
  return autoPlan(data);
}

/**
 * What a page is when nobody named a layout and its content says it itself: a
 * flow written with arrows, a table that is an architecture, or a table that
 * compares. Each is read only where the writing leaves no doubt; a list that
 * merely contains an arrow stays a list.
 */
function reshape(data: SlideData): Planned | null {
  if (!data.table && !data.columns.length && !data.stats.length && !data.chart && data.bullets.length) {
    const chain = processChain(data.bullets);
    if (chain) return { layout: 'process', data: { ...data, steps: chain.steps, bullets: chain.bullets }, why: '按内容自动选为流程：要点是用箭头连起来的步骤，画成流程图而不是一行箭头文字' };
  }
  const table = data.table;
  if (table?.rows.length && !data.columns.length) {
    const named = `${data.title} ${data.kicker}`;
    const names = table.rows.map((row) => row[0] ?? '');
    const layered =
      names.length >= 3 && names.length <= 10 && names.every(shortName) && (/架构|分层|层次|技术栈|体系结构|系统结构/.test(named) || names.every((name) => /层$/.test(name)))
        ? layersOfTable(table)
        : null;
    if (layered) return { layout: 'architecture', data: { ...data, layers: layered, table: null }, why: '按内容自动选为架构：表格左列是层名、右列是各层的组成，画成分层架构图而不是表格' };
    const first = (table.header[0] ?? '').trim();
    // A table of figures that merely has "对比" in its title is still a table: the first column has to name the points compared.
    if (comparesSides(table) && (/对比|比较|差异|优劣|versus|\bvs\.?\b/i.test(named) || /^(?:对比|比较)/.test(first))) {
      return { layout: 'compare', data, why: '按内容自动选为对比：标题说的是对比，表格的第一列是比较项、后面每列是一方' };
    }
  }
  return null;
}

/** The heading of a column that names the points compared ("对比项", "维度", "指标"), or one left empty. */
const NAMES_POINTS = /^(?:(?:对比|比较)?(?:维度|项|指标|方面|要素|内容|事项|项目)|差异|优劣|特点|特性|类别)$/;

/** Whether a table puts sides against each other: two to four columns after one that names the points compared. */
const comparesSides = (table: TableData): boolean => {
  const columns = tableColumns(table);
  const first = (table.header[0] ?? '').trim();
  return columns >= 3 && columns <= 5 && (first === '' || NAMES_POINTS.test(first));
};

/** Layout chosen from the shape of the content when nobody named one. */
function autoPlan(data: SlideData): Planned {
  const shaped = reshape(data);
  if (shaped) return shaped;
  const layout = autoLayout(data);
  if (canRender(layout, data)) return { layout, data, why: `按内容自动选为${LAYOUT_LABEL[layout]}：${AUTO_REASON[layout] ?? ''}` };
  // A chart with a single or non-numeric figure cannot be drawn: list the items rather than leave an empty page.
  const listed = convertTo('bullets', data);
  if (listed) return { layout: 'bullets', data: listed, why: '图表数值不足以成图，改为逐条列出' };
  return { layout, data, why: `按内容自动选为${LAYOUT_LABEL[layout]}` };
}

/** Balanced chunk sizes: 7 bullets become 4 + 3, not 6 + 1. */
export function chunkSizes(total: number, max: number): number[] {
  const count = Math.max(1, Math.ceil(total / max));
  const size = Math.ceil(total / count);
  return Array.from({ length: count }, (_, i) => Math.min(size, total - i * size)).filter((n) => n > 0);
}

function splitList<T>(items: T[], sizes: number[]): T[][] {
  const out: T[][] = [];
  let at = 0;
  for (const size of sizes) {
    out.push(items.slice(at, at + size));
    at += size;
  }
  return out;
}

// ---- what fits on a slide ----------------------------------------------------------------------

/** Body box between the running header and the footer, bottom padding excluded: 720 − 56 − 36 − 24. */
const BODY_BOX = 604;
/** The title block, in design px (CSS px at normal density). */
const KICKER_HEIGHT = 36;
const TITLE_LINE = 57.5;
const RULE_HEIGHT = 48;
const LEAD_LINE = 61;
/** A callout: its padding, a gap above it, and 30px per line of its text. */
const CALLOUT_BASE = 58;
const CALLOUT_LINE = 30;
/** A table row: 28px per line of its tallest cell, plus padding and the bottom border. */
const TABLE_PADDING = 25;
/** Flatter than this a chart is not worth its page, so the lead-in bullets make room first. */
const MIN_CHART_HEIGHT = 220;
/** More bullets than this next to a table or a chart get a page of their own. */
const MAX_LEAD_IN_BULLETS = 3;
/** Groups side by side on a two-column page, and bars on one chart. */
const MAX_COLUMNS = 4;
const MAX_BARS = 10;
/** Steps abreast on a process page, steps down a timeline, layers of an architecture, rows of a comparison. */
const MAX_STEPS = 6;
const MAX_TIMELINE = 6;
const MAX_LAYERS = 7;
const MAX_ROWS = 12;
/** A row of step cards is at least this tall, so a few short steps do not shrink into a strip. */
const STEP_MIN_HEIGHT = 240;
/** Figure sizes of a card's value, largest first: class, font px, line height. The smallest one wraps. */
const STAT_SIZES: ReadonlyArray<readonly [StatSize, number, number]> = [
  ['v-lg', 60, 1.15],
  ['v-md', 44, 1.15],
  ['v-sm', 34, 1.2],
];

/**
 * Predicts from the stylesheet how much room a slide's body has and how much a block
 * of content takes in it.
 *
 * compose has no browser, so nothing is measured: widths come from the character
 * table in estimate.ts and always err towards "needs more room". Sizes are design px
 * (CSS px at normal density). The density factor turns them into real px, except for
 * what keeps its size at every density: the slide itself, its margins, the running
 * header and the footer.
 */
class SlideFit {
  /** Room for the body below the title block, in design px. */
  readonly room: number;
  /** Height of the slide's callout, 0 when it has none. */
  readonly callout: number;

  constructor(
    data: SlideData,
    /** Real px per design px. */
    readonly k: number,
  ) {
    const title =
      (data.kicker ? KICKER_HEIGHT : 0) +
      TITLE_LINE * this.lines(data.title, BODY_WIDTH, 0, 38) +
      RULE_HEIGHT +
      (data.lead ? LEAD_LINE * this.lines(data.lead, BODY_WIDTH, 0, 22) : 0);
    this.room = BODY_BOX / k - title - 4;
    this.callout = data.callout ? CALLOUT_BASE + CALLOUT_LINE * this.lines(data.callout, BODY_WIDTH, 49, 20) : 0;
  }

  /** Lines `text` takes in a box `widthPx` real px wide with `paddingPx` design px of side padding, set in `fontPx` type. */
  lines(text: string, widthPx: number, paddingPx: number, fontPx: number): number {
    return lineCount(text, (widthPx - paddingPx * this.k) / (fontPx * this.k));
  }

  /** Width of one of `count` equal columns in a box `widthPx` real px wide, separated by gaps of `gapPx` design px. */
  column(count: number, gapPx: number, widthPx: number = BODY_WIDTH): number {
    return (widthPx - gapPx * this.k * (count - 1)) / count;
  }
}

/** One bullet: its lines and the gap below it. A lead-in bullet is set smaller and tighter. */
const bulletHeight = (fit: SlideFit, text: string, leadIn: boolean): number => {
  const font = leadIn ? 20 : 24;
  return font * (leadIn ? 1.45 : 1.5) * fit.lines(text, BODY_WIDTH, leadIn ? 26 : 30, font) + (leadIn ? 8 : 18);
};

/** The lead-in bullets above a table or a chart, the margin below the list included. */
const leadInHeight = (fit: SlideFit, bullets: string[]): number => bullets.reduce((sum, text) => sum + bulletHeight(fit, text, true), 0) + (bullets.length ? 18 : 0);

/** The largest figure that fits its card, or the smallest one, which wraps. With the card's height in design px. */
function statPlan(fit: SlideFit, card: StatCard, cardWidth: number): { size: StatSize; height: number } {
  const em = emWidth(card.value);
  const inner = cardWidth - 44 * fit.k;
  const [size, font, lineHeight] = STAT_SIZES.find(([, sizeFont]) => em * sizeFont * fit.k <= inner - 4) ?? STAT_SIZES[STAT_SIZES.length - 1]!;
  const figure = font * lineHeight * Math.max(1, Math.ceil((em * font * fit.k) / inner));
  return {
    size,
    height: 60 + figure + 26.4 * fit.lines(card.label, cardWidth, 44, 20) + 6 + (card.note ? 21.1 * fit.lines(card.note, cardWidth, 44, 16) + 6 : 0) + (card.icon ? 34 : 0),
  };
}

/** The tallest card of a process laid `count` abreast, in design px. */
function processHeight(fit: SlideFit, steps: StepData[], count: number): number {
  const width = fit.column(count, 44);
  const card = (step: StepData): number => {
    const parts = [
      ...(step.label ? [20 * fit.lines(step.label, width, 36, 14)] : []),
      ...(step.title ? [26 * fit.lines(step.title, width, 36, 20)] : []),
      ...(step.desc ? [24 * fit.lines(step.desc, width, 36, 16)] : []),
    ];
    // Padding and border, the node, and a gap on both sides of each part.
    return 38 + 34 + parts.reduce((sum, height) => sum + height, 0) + 8 * parts.length;
  };
  return Math.max(STEP_MIN_HEIGHT, ...steps.map(card));
}

/** Steps per page of a process: as many abreast as fit on every page, then evened out. */
function processSizes(fit: SlideFit, steps: StepData[], usable: number): number[] {
  let cap = Math.min(MAX_STEPS, steps.length);
  for (; cap > 1; cap -= 1) {
    let fits = true;
    for (let at = 0; fits && at + cap <= steps.length; at += 1) fits = processHeight(fit, steps.slice(at, at + cap), cap) <= usable;
    if (fits) break;
  }
  return chunkSizes(steps.length, cap);
}

/**
 * One step of a timeline in design px: a node of 50, or a taller text beside
 * it, in a row with its padding. The time or phase and the name share a line
 * while the two fit on one; a description takes lines of its own below.
 */
function timelineHeight(fit: SlideFit, step: StepData): number {
  const lines = (text: string, font: number): number => fit.lines(text, BODY_WIDTH, 110, font);
  const label = step.label ? 20 * lines(step.label, 14) : 0;
  const title = step.title ? 26 * lines(step.title, 20) : 0;
  const both = !!step.label && !!step.title;
  const abreast = !both || (emWidth(step.label) * 14 + emWidth(step.title) * 20 + 10) * fit.k <= BODY_WIDTH - 110 * fit.k;
  const head = abreast ? Math.max(label, title) : label + 4 + title;
  const desc = step.desc ? 24 * lines(step.desc, 16) : 0;
  return 20 + Math.max(50, head + (head && desc ? 4 : 0) + desc);
}

/** One layer of an architecture: its name band, or as many rows of items as wrap beside it. */
function architectureHeight(fit: SlideFit, layer: LayerData): number {
  const band = (layer.icon ? 22 : 0) + 24 * fit.lines(layer.name, 150, 16, 17) + 20;
  if (!layer.items.length) return band;
  const room = BODY_WIDTH - 162 * fit.k;
  const rows = layer.items.reduce(
    (state, item) => {
      const width = 26 * fit.k + 16 * fit.k * emWidth(item);
      const used = state.used + (state.count ? 8 * fit.k : 0) + width;
      // An item starts a new row only when something already sits in the one it would leave.
      return used > room && state.count ? { rows: state.rows + 1, used: width, count: 1 } : { rows: state.rows, used, count: state.count + 1 };
    },
    { rows: 1, used: 0, count: 0 },
  ).rows;
  return Math.max(band, rows * 44.4 + (rows - 1) * 8);
}

/** The rows of a comparison in design px: its name column takes 19% of the body, the sides share the rest. */
function compareHeights(fit: SlideFit, table: TableData): number[] {
  const columns = tableColumns(table);
  const side = (BODY_WIDTH * 0.81 - 10 * fit.k * (columns - 1)) / (columns - 1);
  return table.rows.map((row) => {
    const tallest = Math.max(0, ...Array.from({ length: columns - 1 }, (_, at) => 24.65 * fit.lines(row[at + 1] ?? '', side, 30, 17)));
    return Math.max(22.4 * fit.lines(row[0] ?? '', BODY_WIDTH * 0.19, 0, 16), 22 + tallest);
  });
}

/**
 * Consecutive pages that each fit `usable`: a page takes as many items as fit and is
 * never empty. The last two pages are then evened out, because 7 + 1 reads worse than 4 + 4.
 */
function packSizes(heights: number[], usable: number, maxPerPage: number = Number.POSITIVE_INFINITY): number[] {
  const sizes: number[] = [];
  let used = 0;
  let count = 0;
  for (const height of heights) {
    if (count > 0 && (used + height > usable || count >= maxPerPage)) {
      sizes.push(count);
      used = 0;
      count = 0;
    }
    used += height;
    count += 1;
  }
  if (count > 0) sizes.push(count);
  const sum = (from: number, to: number): number => {
    let total = 0;
    for (let i = Math.max(0, from); i < to; i++) total += heights[i] ?? 0;
    return total;
  };
  // One item at a time from the second-to-last page to the last, while the last keeps fitting.
  for (;;) {
    const last = sizes.length - 1;
    const previous = sizes[last - 1] ?? 0;
    const current = sizes[last] ?? 0;
    if (previous < current + 2) break;
    if (sum(heights.length - current - 1, heights.length) > usable || current >= maxPerPage) break;
    sizes[last - 1] = previous - 1;
    sizes[last] = current + 1;
  }
  return sizes;
}

/** Splits a planned page that holds more than one slide's worth of content. */
export function expandSlide(page: Planned, k: number, sourcePage: number, warnings: string[]): Planned[] {
  const { data, layout } = page;
  const fit = new SlideFit(data, k);
  const note = (why: string): string => `${page.why}；${why}`;
  const whole = (sizes: number[]): string => sizes.join(' + ');
  const bullets = data.bullets.length;

  if (layout === 'bullets') {
    const sizes = packSizes(
      data.bullets.map((text) => bulletHeight(fit, text, false)),
      fit.room - fit.callout,
      BULLETS_PER_PAGE,
    );
    return splitList(data.bullets, sizes).map((items, i) => ({
      layout,
      data: { ...data, bullets: items, callout: i === sizes.length - 1 ? data.callout : '' },
      why:
        sizes.length === 1
          ? page.why
          : note(
              bullets > BULLETS_PER_PAGE
                ? `要点 ${bullets} 条超过单页上限 ${BULLETS_PER_PAGE} 条，拆成 ${whole(sizes)} 条`
                : `要点 ${bullets} 条文字较长，一页放不下，拆成 ${whole(sizes)} 条`,
            ),
    }));
  }

  const leadIn = leadInHeight(fit, data.bullets);
  /** The lead-in bullets get a page of their own; the table or the chart keeps the rest. */
  const bulletsFirst = (why: string): Planned[] => [
    ...expandSlide({ layout: 'bullets', data: { ...data, table: null, chart: null, image: null, callout: '' }, why: note(why) }, k, sourcePage, warnings),
    ...expandSlide({ layout, data: { ...data, bullets: [] }, why: page.why }, k, sourcePage, warnings),
  ];
  // A process, an architecture and a comparison take a few points above them the way a table does; more than
  // three would leave the drawing a sliver of the page, so they get a page of their own first.
  const drawn =
    layout === 'process' || layout === 'timeline' || layout === 'architecture' || (layout === 'compare' && !!data.table && tableColumns(data.table) >= 3);
  if (drawn && bullets > MAX_LEAD_IN_BULLETS) {
    warnings.push(`内容第 ${sourcePage} 页的要点与${LAYOUT_LABEL[layout]}放在同一页会溢出，已拆成两页`);
    return bulletsFirst(`要点与${LAYOUT_LABEL[layout]}同页放不下，要点单独成页`);
  }
  if ((layout === 'process' || layout === 'timeline') && data.steps.length) {
    const usable = fit.room - fit.callout - leadIn - 4;
    const sizes = layout === 'timeline' ? packSizes(data.steps.map((step) => timelineHeight(fit, step)), usable, MAX_TIMELINE) : processSizes(fit, data.steps, usable);
    const groups = splitList(data.steps, sizes);
    if (groups.length === 1) return [page];
    warnings.push(`内容第 ${sourcePage} 页的${LAYOUT_LABEL[layout]}有 ${data.steps.length} 个步骤，一页放不下，拆成 ${whole(sizes)} 个`);
    let from = 0;
    return groups.map((steps, i) => {
      const first = from;
      from += steps.length;
      return {
        layout,
        data: { ...data, steps, stepsFrom: first + 1, bullets: i === 0 ? data.bullets : [], callout: i === groups.length - 1 ? data.callout : '' },
        why: note(`步骤较多，本页是第 ${first + 1} 到第 ${from} 步`),
      };
    });
  }

  if (layout === 'architecture' && data.layers.length) {
    const sizes = packSizes(data.layers.map((layer) => architectureHeight(fit, layer)), fit.room - fit.callout - leadIn - 12, MAX_LAYERS);
    const groups = splitList(data.layers, sizes);
    if (groups.length === 1) return [page];
    warnings.push(`内容第 ${sourcePage} 页的架构有 ${data.layers.length} 层，一页放不下，拆成 ${whole(sizes)} 层`);
    let first = 0;
    return groups.map((layers, i) => {
      const from = first;
      first += layers.length;
      return {
        layout,
        data: { ...data, layers, bullets: i === 0 ? data.bullets : [], callout: i === groups.length - 1 ? data.callout : '' },
        why: note(`层数较多，本页是第 ${from + 1} 到第 ${first} 层`),
      };
    });
  }

  if (layout === 'compare' && data.table && tableColumns(data.table) >= 3) {
    const sizes = packSizes(compareHeights(fit, data.table), fit.room - fit.callout - leadIn - 44, MAX_ROWS);
    if (sizes.length === 1) return [page];
    const table = data.table;
    return splitList(table.rows, sizes).map((rows, i) => ({
      layout,
      data: { ...data, bullets: i === 0 ? data.bullets : [], callout: i === sizes.length - 1 ? data.callout : '', table: { header: table.header, rows } },
      why: note(`对比 ${table.rows.length} 行超过单页容量，拆成 ${whole(sizes)} 行`),
    }));
  }

  // A comparison of two columns is laid out as the table it is, and is measured as one.
  const tabular = layout === 'table' || (layout === 'compare' && !!data.table && tableColumns(data.table) < 3);
  // Bullets beside a table or a chart: up to three serve as a lead-in on the same page;
  // more would leave the table a sliver of the page, so they get a page of their own first.
  if ((tabular || layout === 'chart') && bullets > MAX_LEAD_IN_BULLETS) {
    warnings.push(`内容第 ${sourcePage} 页的要点与${LAYOUT_LABEL[layout]}放在同一页会溢出，已拆成两页`);
    return bulletsFirst(`要点与${LAYOUT_LABEL[layout]}同页放不下，要点单独成页`);
  }

  if (tabular && data.table) {
    const table = data.table;
    const columns = Math.max(1, table.header.length, ...table.rows.map((row) => row.length));
    // Cells are given equal widths. That is what a browser does with a table whose cells
    // all need the same room, and the cautious reading for one where they do not.
    const cellEm = (BODY_WIDTH / columns - 32 * k) / (20 * k);
    const rowHeight = (cells: string[]): number => 28 * Math.max(1, ...cells.map((cell) => lineCount(cell, cellEm))) + TABLE_PADDING;
    const sizes = packSizes(table.rows.map(rowHeight), fit.room - fit.callout - leadIn - rowHeight(table.header));
    if (sizes.length === 1) return [page];
    return splitList(table.rows, sizes).map((rows, i) => ({
      layout,
      data: { ...data, bullets: i === 0 ? data.bullets : [], callout: i === sizes.length - 1 ? data.callout : '', table: { header: table.header, rows } },
      why: note(`表格 ${table.rows.length} 行超过单页容量，拆成 ${whole(sizes)} 行`),
    }));
  }

  if (layout === 'chart' && data.chart) {
    const chart = data.chart;
    // A label or a value wider than its bar's column would run into its neighbours: long ones get fewer bars per page.
    const widest = k * Math.max(...chart.map((item) => Math.max(emWidth(item.label) * 18, emWidth(item.value) * 22))) + 6;
    let perPage = 2;
    for (let n = Math.min(MAX_BARS, chart.length); n > 2; n--) {
      if (fit.column(n, 44, BODY_WIDTH - 60 * k) >= widest) {
        perPage = n;
        break;
      }
    }
    if (chart.length > perPage) {
      const sizes = chunkSizes(chart.length, perPage);
      return splitList(chart, sizes).map((items, i) => ({
        layout,
        data: { ...data, chart: items, bullets: i === 0 ? data.bullets : [], callout: i === sizes.length - 1 ? data.callout : '' },
        why: note(`柱子 ${chart.length} 根超过单页容量，拆成 ${whole(sizes)} 根`),
      }));
    }
    // What is left below the bullets must still be a chart.
    if (bullets > 0 && leadIn > fit.room - fit.callout - MIN_CHART_HEIGHT) return bulletsFirst('图表上方放不下这么多要点，要点单独成页');
  }

  if (layout === 'stats' && data.stats.length) {
    const cards = data.stats.length;
    const perRow = Math.min(cards, MAX_COLUMNS);
    const plan = data.stats.map((card) => ({ card, ...statPlan(fit, card, fit.column(perRow, 24)) }));
    // Two rows when even the tallest card fits twice over; otherwise one.
    const tallest = Math.max(...plan.map((item) => item.height));
    const sizes = chunkSizes(cards, 2 * tallest + 24 <= fit.room - fit.callout ? 2 * perRow : perRow);
    return splitList(plan, sizes).map((group, i) => ({
      layout,
      data: { ...data, stats: group.map((item) => ({ ...item.card, size: item.size })), callout: i === sizes.length - 1 ? data.callout : '' },
      why: sizes.length === 1 ? page.why : note(`卡片 ${cards} 张超过单页容量，拆成 ${whole(sizes)} 张`),
    }));
  }

  if (layout === 'two-column' && data.columns.length) {
    const groups = chunkSizes(data.columns.length, MAX_COLUMNS);
    if (groups.length > 1) warnings.push(`内容第 ${sourcePage} 页有 ${data.columns.length} 个分组，一页最多并排放 ${MAX_COLUMNS} 组，已拆成 ${whole(groups)} 组`);
    const pages: Planned[] = [];
    for (const columns of splitList(data.columns, groups)) {
      const width = fit.column(columns.length, 28);
      // A column's side padding and border are 54 design px; a point adds its own 22px hanging indent.
      const pointHeight = (text: string): number => 30 * fit.lines(text, width, 76, 20) + 10;
      // An icon in front of a heading takes 30 design px off the width its text has.
      const heading = Math.max(...columns.map((column) => 31.7 * fit.lines(column.heading, width, 54 + (column.icon ? 30 : 0), 24) + 14));
      const longest = Math.max(...columns.map((column) => column.points.length));
      // Points are aligned across the columns, so the i-th row of a page needs the tallest i-th point of any column.
      const heights = Array.from({ length: longest }, (_, i) =>
        Math.max(0, ...columns.map((column) => (column.points[i] === undefined ? 0 : pointHeight(column.points[i] ?? '')))),
      );
      const sizes = packSizes(heights, fit.room - fit.callout - 46 - heading);
      let at = 0;
      sizes.forEach((size, i) => {
        pages.push({
          layout,
          data: {
            ...data,
            columns: columns.map((column) => ({ ...column, points: column.points.slice(at, at + size) })),
            callout: i === sizes.length - 1 ? data.callout : '',
          },
          why:
            sizes.length > 1
              ? note(`分组要点 ${longest} 条超过单页容量，拆成 ${whole(sizes)} 条`)
              : groups.length > 1
                ? note(`${data.columns.length} 个分组，本页并排 ${columns.length} 组`)
                : page.why,
        });
        at += size;
      });
    }
    return pages;
  }

  if (layout === 'image-text' && data.image) {
    // The picture takes the left column; as many bullets as fit beside it stay, the rest get pages of their own.
    const sizes = packSizes(
      data.bullets.map((text) => 36 * fit.lines(text, (BODY_WIDTH - 40 * k) / 2.1, 30, 24) + 18),
      fit.room - fit.callout,
    );
    if (sizes.length === 1) return [page];
    const kept = sizes[0] ?? 0;
    return [
      { layout, data: { ...data, bullets: data.bullets.slice(0, kept), callout: '' }, why: note(`图文页放不下 ${bullets} 条要点，图旁保留 ${kept} 条，其余另起一页`) },
      ...expandSlide(
        { layout: 'bullets', data: { ...data, image: null, bullets: data.bullets.slice(kept) }, why: '图文页放不下的要点' },
        k,
        sourcePage,
        warnings,
      ),
    ];
  }
  return [page];
}

export const emptySlide = (): SlideData => ({
  title: '', kicker: '', lead: '', meta: '', callout: '', bullets: [], columns: [], table: null, chart: null, stats: [], image: null, steps: [], layers: [],
});

// ---- slides ---------------------------------------------------------------------------

function composeSlides(content: ContentRecord, style: Style, hints: Array<LayoutId | null>, flags: Flags, warnings: string[]): Composed {
  const rawSlides = (content.slides ?? content.pages) as unknown[];
  if (rawSlides.length === 0) throw unprocessable('EMPTY_DOCUMENT', 'content has no slides', null);

  const planned: Planned[] = [];
  let modelCover: SlideData | null = null;
  /** The cover was not written as one: the first page merely reads like one. */
  let coverRead = false;
  let tocAfter = -1;
  let tocTitle = '目录';

  for (let i = 0; i < rawSlides.length; i++) {
    const raw = rawSlides[i];
    const data = slideDataOf(raw);
    const sourcePage = i + 1;
    const explicit = normalizeLayout(isRecord(raw) ? raw.layout : null);
    const hint = hints[i] ?? null;
    const askedImage = isRecord(raw) ? (raw.image ?? raw.img ?? raw.picture ?? raw.src) : undefined;
    if (!isBlank(askedImage) && !data.image) {
      warnings.push(`内容第 ${sourcePage} 页的图片不是内嵌数据（data:image），离线环境无法加载，已忽略`);
    }

    if (explicit === 'cover' || hint === 'cover') {
      if (!modelCover) modelCover = data;
      else planned.push({ layout: 'cover', data, why: '模型指定了封面版式，作为章节页' });
      continue;
    }
    if (!hasBody(data)) {
      // A leading page with a title and a subtitle but no body reads as a cover.
      if (i === 0 && !modelCover && data.title && (data.lead || data.meta)) {
        modelCover = data;
        coverRead = true;
        continue;
      }
      warnings.push(`内容第 ${sourcePage} 页“${data.title || '无标题'}”只有标题没有正文，已丢弃`);
      continue;
    }
    if (explicit === 'toc' || hint === 'toc') {
      if (tocAfter < 0) {
        tocAfter = planned.length;
        tocTitle = data.title || '目录';
      }
      continue;
    }
    planned.push(...expandSlide(planSlide(data, hint, explicit, sourcePage, warnings), DENSITY_SCALE[style.density], sourcePage, warnings));
  }
  // A deck in which every slide was dropped would come out as a bare cover: that is an empty draft, so it is refused.
  if (!planned.length) {
    throw unprocessable('EMPTY_DOCUMENT', 'no slide has content beyond a title, so there is nothing to compose', { slides: rawSlides.length });
  }

  const foundCover: SlideData | null = modelCover;
  // A deck is named by its own title or by its cover, never by a page of its content: the name runs
  // as the header above every page, and the first page's heading there is wrong on all the others.
  const declared = textOf(content.title).trim();
  let cover = foundCover;
  if (cover && coverRead && declared && cover.title !== declared) {
    // The first page only read like a cover. To a deck that declares a name of its own it is that deck's
    // cover under the declared name, its own heading having been the heading of a page; what it wrote
    // as a subtitle stays the subtitle.
    cover = { ...emptySlide(), kicker: cover.kicker, title: declared, lead: cover.lead, meta: cover.meta };
  }
  const deckTitle = declared || cover?.title || '';
  const coverFromModel = !!foundCover;
  // The model's own cover carries its own subtitle; a generated one takes the deck's.
  const subtitle = coverFromModel
    ? foundCover?.lead ?? ''
    : textOf(content.subtitle).trim() || textOf(content.description).trim();
  const meta = coverFromModel ? foundCover?.meta ?? '' : [textOf(content.meta).trim(), textOf(content.author).trim()].filter(Boolean).join(' · ');
  if (!cover && flags.cover !== false && (flags.cover === true || deckTitle)) {
    cover = { ...emptySlide(), title: deckTitle || '未命名', kicker: textOf(content.kicker).trim(), lead: subtitle, meta };
  }
  // The running header carries the deck's declared name; a deck that declares none is named by its cover.
  const title = declared || cover?.title || '';

  const contentCount = planned.filter((page) => page.layout !== 'cover').length;
  // A table of contents of pages that carry neither title nor kicker would list page numbers alone, so it is
  // generated on its own only when an entry has text. Asked for explicitly, or written by the model, it always is.
  // To a page count that was asked for it is not added of the service's own: that would make one page more.
  // A floor is the exception: one page more is still at least as many as were asked for.
  const listable = planned.some((page) => page.data.title || page.data.kicker);
  const contentsWanted = tocAfter < 0 && flags.toc !== false && (flags.toc === true || (contentCount >= AUTO_TOC_MIN_PAGES && (!flags.pages || flags.pagesRule === 'least')));
  if (contentsWanted && flags.toc !== true && !listable) warnings.push('各页都没有标题，未自动生成目录');
  const autoToc = contentsWanted && (flags.toc === true || listable);
  const tocWhy = tocAfter >= 0 ? '模型指定了目录页，条目由系统生成' : flags.toc === true ? '按要求生成目录' : '内容页较多，系统自动生成目录';

  // One slot per page; the table of contents is a single slot until the number of its pages is known.
  const sequence: Array<Planned | 'toc'> = [];
  if (cover) sequence.push({ layout: 'cover', data: cover, why: coverFromModel ? '模型写了封面' : '系统根据标题生成封面' });
  if (tocAfter >= 0) {
    planned.forEach((page, i) => {
      if (i === tocAfter) sequence.push('toc');
      sequence.push(page);
    });
  } else {
    if (autoToc) sequence.push('toc');
    sequence.push(...planned);
  }
  const tocAt = sequence.indexOf('toc');
  const listed = sequence.flatMap((slot, position) => (slot === 'toc' || (position === 0 && slot.layout === 'cover') ? [] : [{ slot, position }]));

  // A table of contents lists two columns of entries; a long one continues on as many pages as it needs,
  // and every page after it moves down by the extra pages.
  const tocRows = Math.max(1, Math.floor((new SlideFit({ ...emptySlide(), title: tocTitle }, DENSITY_SCALE[style.density]).room - TITLE_LINE - RULE_HEIGHT + 14) / 47));
  const tocCapacity = tocRows * 2;
  const tocPages = tocAt < 0 ? 0 : listed.length <= 6 ? 1 : Math.ceil(listed.length / tocCapacity);
  const entries: TocEntry[] = listed.map(({ slot, position }) => ({
    page: position + 1 + (tocAt >= 0 && position > tocAt ? tocPages - 1 : 0),
    title: slot.data.title || slot.data.kicker,
    // The kicker is written above the title; when the page has no title it is the entry, once.
    kicker: slot.data.title && slot.data.kicker !== slot.data.title ? slot.data.kicker : '',
  }));
  const contents: Planned[] = Array.from({ length: tocPages }, (_, i) => ({
    layout: 'toc',
    data: { ...emptySlide(), title: i === 0 ? tocTitle : `${tocTitle}（续）` },
    why: i === 0 ? tocWhy : `${tocWhy}；条目较多，目录接下一页`,
  }));
  const tocSlice = (i: number): TocEntry[] => (tocPages > 1 ? entries.slice(i * tocCapacity, (i + 1) * tocCapacity) : entries);

  const ordered: Planned[] = sequence.flatMap((slot) => (slot === 'toc' ? contents : [slot]));
  const total = ordered.length;
  const off = pagesOff(flags, total);
  if (off) {
    const count = (layout: LayoutId): number => ordered.filter((page) => page.layout === layout).length;
    const kept = count('cover') + count('toc');
    const parts = [count('cover') ? `封面 ${count('cover')} 页` : '', count('toc') ? `目录 ${count('toc')} 页` : '', `内容 ${total - kept} 页`].filter(Boolean).join('、');
    warnings.push(countWarning(flags, total, kept, off, parts));
  }
  const pages: PageSpec[] = [];
  let contentsShown = 0;
  for (const [i, page] of ordered.entries()) {
    const isCover = page.layout === 'cover';
    pages.push({
      layout: page.layout,
      cover: isCover,
      theme: null,
      title: page.data.title,
      header: !isCover && flags.headerFooter && title ? makeHeader(title) : null,
      body: isCover
        ? coverBody(page.data)
        : page.layout === 'toc'
          ? tocBody(tocSlice(contentsShown++), page.data.title)
          : contentBody(page.data, page.layout),
      footer: !isCover && flags.headerFooter ? makeFooter('slides', i + 1, total) : null,
    });
  }
  const spec: DocSpec = { kind: 'slides', theme: style.theme, density: style.density, fonts: style.fonts, title, paginated: false, pages, ...(style.brand ? { brand: style.brand } : {}) };
  return {
    html: buildDocument(spec),
    pages: pages.map((page, i) => ({ index: i + 1, layout: page.layout, title: page.title })),
    decisions: ordered.map((page, i) => ({ page: i + 1, layout: page.layout, why: page.why })),
    warnings,
    spec,
    style: applied(style),
  };
}

// ---- documents ------------------------------------------------------------------------

const headingLevel = (type: BlockData['type']): number => (type === 'h1' ? 1 : type === 'h2' ? 2 : type === 'h3' ? 3 : type === 'h4' ? 4 : 0);

function blockHtml(block: BlockData, id: string | null): string {
  const anchor = id ? ` id="${id}"` : '';
  switch (block.type) {
    case 'h1':
    case 'h2':
    case 'h3':
    case 'h4':
      return block.text ? `<${block.type}${anchor}>${richText(block.text)}</${block.type}>` : '';
    case 'ul':
    case 'ol': {
      const items = block.items.map((item) => `<li>${richText(item)}</li>`).join('');
      return items ? `<${block.type}>${items}</${block.type}>` : '';
    }
    case 'table': {
      if (!block.table) return '';
      const head = block.table.header.map((cell) => `<th>${richText(cell)}</th>`).join('');
      const rows = block.table.rows.map((row) => `<tr>${row.map((cell) => `<td>${richText(cell)}</td>`).join('')}</tr>`).join('');
      return `<table><thead><tr>${head}</tr></thead><tbody>${rows}</tbody></table>${block.text ? `<p class="caption">${richText(block.text)}</p>` : ''}`;
    }
    case 'image':
      return block.image
        ? `<figure><img src="${block.image}" alt="${escapeText(block.text)}">${block.text ? `<figcaption class="caption">${richText(block.text)}</figcaption>` : ''}</figure>`
        : '';
    case 'quote':
      return block.text ? `<blockquote>${richText(block.text)}</blockquote>` : '';
    default: {
      if (!block.text) return '';
      return `<p${block.noindent ? ' class="noindent"' : ''}>${block.text.split('\n').map((line) => richText(line.trim())).join('<br>')}</p>`;
    }
  }
}

function composeFlow(content: ContentRecord, style: Style, flags: Flags, warnings: string[], orientation: Orientation | undefined): Composed {
  const rawBlocks = (content.blocks ?? content.sections ?? content.body) as unknown[];
  const blocks = rawBlocks.map(blockDataOf).filter((block) => block.text || block.items.length || block.table || block.image);
  if (blocks.length === 0) throw unprocessable('EMPTY_DOCUMENT', 'content has no blocks with text', null);

  const declaredTitle = textOf(content.title).trim();
  // A report usually opens with one heading above its chapters ("XX 总结报告", then "一、…").
  // When the outermost heading level occurs once, that heading is the document title and
  // chapters are the next level down; otherwise chapters sit at the outermost level.
  const headingLevels = blocks.map((block) => headingLevel(block.type)).filter((level) => level > 0);
  const outermost = headingLevels.length ? Math.min(...headingLevels) : 0;
  const loneOuter = headingLevels.filter((level) => level === outermost).length === 1;
  const chapterLevel = loneOuter && headingLevels.some((level) => level > outermost) ? Math.min(...headingLevels.filter((level) => level > outermost)) : outermost;
  const firstOuter = blocks.find((block) => headingLevel(block.type) === outermost && block.text);
  // With no title of its own the document is named after its lone outer heading, which then is not repeated in the body.
  const titleFromHeading = !declaredTitle && loneOuter ? (firstOuter?.text ?? '') : '';
  const title = declaredTitle || titleFromHeading;
  const squeeze = (text: string): string => text.replace(/\s+/g, '');
  const subtitle = textOf(content.subtitle).trim();
  const meta = [textOf(content.meta).trim(), textOf(content.author).trim()].filter(Boolean).join(' · ');

  // One flow section per chapter; heading ids are what the table of contents points at.
  const sections: Array<{ title: string; html: string }> = [];
  let current = { title: '', html: '' };
  let headingCount = 0;
  const tocEntries: TocEntry[] = [];
  for (const block of blocks) {
    const level = headingLevel(block.type);
    if (level && block.text) {
      // The title itself lives on the cover and in the running header, not once more at the top of the body.
      if (block === firstOuter && (titleFromHeading || (declaredTitle && squeeze(block.text) === squeeze(declaredTitle)))) continue;
      const isChapter = level === chapterLevel;
      const refId = isChapter || level === chapterLevel + 1 ? `h-${++headingCount}` : null;
      if (isChapter && (current.title || current.html)) {
        sections.push({ title: current.title || title, html: current.html });
        current = { title: '', html: '' };
      }
      if (isChapter && !current.title) current.title = block.text;
      if (refId) tocEntries.push({ title: block.text, kicker: '', page: 0, ref: refId, level: isChapter ? 1 : 2 });
      current.html += blockHtml(block, refId);
      continue;
    }
    current.html += blockHtml(block, null);
  }
  if (current.title || current.html) sections.push({ title: current.title || title, html: current.html });

  const showCover = flags.cover !== false && (flags.cover === true || !!title);
  const showToc = flags.toc !== false && (flags.toc === true || tocEntries.length >= 3);

  const pages: PageSpec[] = [];
  const decisions: LayoutDecision[] = [];
  if (showCover) {
    pages.push({
      layout: 'cover',
      cover: true,
      theme: null,
      title,
      header: null,
      body: `<div class="doccover"><h1>${richText(title || '未命名')}</h1>${subtitle ? `<p class="sub">${richText(subtitle)}</p>` : ''}${meta ? `<p class="sub">${richText(meta)}</p>` : ''}</div>`,
      footer: null,
    });
    decisions.push({ page: pages.length, layout: 'cover', why: flags.cover === true ? '按要求生成封面' : '系统根据标题生成封面' });
  }
  if (showToc) {
    pages.push({
      layout: 'toc',
      cover: false,
      theme: null,
      title: '目录',
      header: null,
      body: tocBody(tocEntries.slice(0, 60), '目录'),
      footer: null,
    });
    decisions.push({ page: pages.length, layout: 'toc', why: flags.toc === true ? '按要求生成目录' : '标题较多，系统自动生成目录；页码在排版时按实际分页填写' });
  }
  for (const section of sections) {
    pages.push({ layout: 'flow', cover: false, theme: null, title: section.title, header: null, body: section.html, footer: null });
    decisions.push({ page: pages.length, layout: 'flow', why: orientation === 'landscape' ? '正文按章节分节，渲染时自动分页为 A4 横向' : '正文按章节分节，渲染时自动分页为 A4' });
  }
  const spec: DocSpec = {
    kind: 'document', theme: style.theme, density: style.density, fonts: style.fonts, title, paginated: false, pages,
    ...(style.brand ? { brand: style.brand } : {}), ...(orientation ? { orientation } : {}),
  };
  return {
    html: buildDocument(spec),
    pages: pages.map((page, i) => ({ index: i + 1, layout: page.layout, title: page.title })),
    decisions,
    warnings,
    spec,
    style: applied(style),
  };
}

// ---- pages the model wrote itself ---------------------------------------------------------

/**
 * Pages the model wrote as HTML, wrapped in JSON, that arrived at compose: they are
 * free-path markup, so they are sanitised exactly as /v1/sanitize would, and what
 * that removed or repaired is reported as warnings. `wrapped` is the JSON text.
 */
function composeWritten(wrapped: string, markup: string, style: Style, styleNamed: boolean, warnings: string[]): ComposeResult {
  const clean = sanitizeDocument(markup);
  const where = (page: number): string => (page > 0 ? `第 ${page} 页` : '页面之外');
  for (const item of clean.removed) warnings.push(`${where(item.page)}去掉了 ${item.what}（${item.count} 处），这些内容或标记不允许出现`);
  for (const item of clean.repaired) warnings.push(`${where(item.page)}修复了未闭合或不匹配的标记：${item.what}（${item.count} 处）`);
  // A theme named in the request wins over the one in the wrapper; otherwise the wrapper's is kept. A brand likewise.
  const brand = style.brand ?? clean.spec.brand;
  const spec: DocSpec = { ...clean.spec, ...(styleNamed ? { theme: style.theme } : {}), density: style.density, fonts: style.fonts, ...(brand ? { brand } : {}) };
  const appliedStyle: AppliedStyle = { theme: spec.theme, density: spec.density, fonts: spec.fonts, ...(brand ? { brand } : {}) };
  const why = '模型直接写了这一页的 HTML，去掉不允许的内容后按原样使用';
  const named = ((): unknown => {
    try {
      return (JSON.parse(wrapped.trim()) as { theme?: unknown }).theme;
    } catch {
      return null;
    }
  })();
  return {
    html: buildDocument(spec),
    pages: spec.pages.map((page, i) => ({ index: i + 1, layout: page.layout, title: page.title })),
    decisions: spec.pages.map((page, i) => ({ page: i + 1, layout: page.layout, why })),
    warnings,
    recovered: { theme: normalizeTheme(named), changes: null },
    spec,
    style: appliedStyle,
  };
}

const DENSITY_LABEL: Record<DensityId, string> = { compact: '紧凑', normal: '标准', comfortable: '宽松' };

/**
 * Lays a deck out again at another density when the first layout misses the page count that
 * was asked for and the caller named no density of its own. Tighter pages hold more, so fewer
 * are needed; roomier pages need more. The second layout is kept only when it comes closer to
 * the count than the first, and the warnings then say which density was used.
 */
function fitToCount(first: Composed, content: ContentRecord, style: Style, hints: Array<LayoutId | null>, flags: Flags, warnings: string[], own: number, densityNamed: boolean): Composed {
  if (!flags.pages || densityNamed) return first;
  const off = pagesOff(flags, first.pages.length);
  const density: DensityId | null = off > 0 ? 'compact' : off < 0 ? 'comfortable' : null;
  if (!density) return first;
  const trial: string[] = warnings.slice(0, own);
  const second = composeSlides(content, { ...style, density }, hints, flags, trial);
  const secondOff = pagesOff(flags, second.pages.length);
  if (secondOff !== 0 && Math.abs(secondOff) >= Math.abs(off)) return first;
  trial.push(`为贴近要求的 ${flags.pages} 页，疏密由“标准”改为“${DENSITY_LABEL[density]}”`);
  warnings.length = own;
  warnings.push(...trial);
  return second;
}

/** Composes a page document from structured content. Throws ServiceError 400/422. No browser involved. */
export function composeDocument(input: ComposeInput): ComposeResult {
  const warnings: string[] = [];
  const kind = parseKind(input.kind);
  const style = parseStyle(input.style, warnings);
  const styleNamed = isRecord(input.style) && !isBlank(input.style.theme);
  const orientation = parseOrientation(input.orientation, kind, warnings);
  const hints = parseHints(input.layout_hints, warnings);
  const flags = parseFlags(input, warnings);

  // Pages the model wrote as HTML, wrapped in JSON, are free-path markup whatever kind was asked for.
  const wrapped = typeof input.content === 'string' ? input.content : isRecord(input.content) ? JSON.stringify(input.content) : null;
  const markup = wrapped === null ? null : htmlJsonToMarkup(wrapped);
  if (markup && wrapped !== null) {
    if (kind === 'document') warnings.push('内容是模型写好的幻灯片页面（HTML），已按幻灯片处理');
    return composeWritten(wrapped, markup, style, styleNamed, warnings);
  }
  let content = readContent(input.content, warnings);

  // The model may name a theme in its answer. An explicit style in the request still wins.
  const namedTheme = normalizeTheme(content.theme);
  if (!styleNamed && namedTheme) style.theme = namedTheme;
  else if (!styleNamed && !isBlank(content.theme)) warnings.push(`内容里的风格 ${shown(content.theme).slice(0, 40)} 不在内置范围内，改用默认风格 ${style.theme}`);
  const recovered: Recovered = {
    theme: namedTheme,
    changes: typeof content.changes === 'string' && content.changes.trim() ? content.changes.trim().slice(0, 2000) : null,
  };

  // Content shaped for the other kind is converted rather than refused.
  const slides = content.slides ?? content.pages;
  const blocks = content.blocks ?? content.sections ?? content.body;
  if (kind === 'slides' && !Array.isArray(slides)) {
    content = { ...content, slides: slidesFromBlocks(Array.isArray(blocks) ? blocks : []) };
    warnings.push('content 是文档结构（blocks），已按标题拆成幻灯片');
  } else if (kind === 'document' && !Array.isArray(blocks)) {
    content = { ...content, blocks: blocksFromSlides(Array.isArray(slides) ? slides : [], content) };
    warnings.push('content 是幻灯片结构（slides），已转换成文档段落');
  }
  if (kind === 'slides') {
    const own = warnings.length;
    const densityNamed = isRecord(input.style) && !isBlank(input.style.density);
    return { ...fitToCount(composeSlides(content, style, hints, flags, warnings), content, style, hints, flags, warnings, own, densityNamed), recovered };
  }
  return { ...composeFlow(content, style, flags, warnings, orientation), recovered };
}
