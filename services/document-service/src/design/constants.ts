/**
 * Design-system vocabulary shared by the templates, the sanitizer and the model prompts.
 * Whatever is not named here is not part of the design system and is stripped
 * from model-written markup.
 */
import { ICON_NAMES } from './icons.js';

export const SLIDE_WIDTH = 1280;
export const SLIDE_HEIGHT = 720;
/** A4 at 96 CSS px per inch, rounded. The stylesheet itself uses millimetres. */
export const DOC_WIDTH = 794;
export const DOC_HEIGHT = 1123;

export const PAGE_KINDS = ['slides', 'document'] as const;
export type PageKind = (typeof PAGE_KINDS)[number];

/** Which way a document's page is turned. Slides name none: a slide is a slide. */
export const ORIENTATIONS = ['portrait', 'landscape'] as const;
export type Orientation = (typeof ORIENTATIONS)[number];

export const THEMES = ['navy', 'dark', 'fresh'] as const;
export type ThemeId = (typeof THEMES)[number];

export const DENSITIES = ['compact', 'normal', 'comfortable'] as const;
export type DensityId = (typeof DENSITIES)[number];

/** Font stacks shipped with the image. Offline means no font is ever downloaded. */
export const FONT_STACKS = ['sans', 'serif'] as const;
export type FontStackId = (typeof FONT_STACKS)[number];

/**
 * Layouts a model may ask for. A process is steps with arrows between them and a
 * timeline the same steps along a rail, each with the time or phase it falls in;
 * an architecture is layers stacked one above the other; a compare sets two or
 * more sides against each other, row by row.
 */
export const CONTENT_LAYOUTS = ['cover', 'bullets', 'two-column', 'table', 'chart', 'image-text', 'stats', 'process', 'timeline', 'architecture', 'compare'] as const;
/** Layouts only the system generates. */
export const SYSTEM_LAYOUTS = ['toc', 'flow'] as const;
export const LAYOUTS = [...CONTENT_LAYOUTS, ...SYSTEM_LAYOUTS] as const;
export type LayoutId = (typeof LAYOUTS)[number];

/** A bullets page holds at most this many bullets before it is split. */
export const BULLETS_PER_PAGE = 6;
/**
 * Above this many visible characters a page counts as too dense.
 *  - slides: the POC's calibration for a 16:9 slide.
 *  - document: a full A4 page of body text holds about 1200–1300 characters and the
 *    paginator fills every page, so the limit sits above that; only a page crammed
 *    with small dense content (a wide table at compact density) goes beyond it.
 */
export const CHAR_LIMIT: Record<PageKind, number> = { slides: 220, document: 1400 };
/**
 * Text smaller than this is hard to read, in CSS px.
 *  - slides: 14px on a projected 16:9 slide (the POC's figure).
 *  - document: 10px in print is 7.5pt, the smallest size Chinese office documents use
 *    for notes. The stylesheet itself sets table and caption text to 14px, which is
 *    12.3px at compact density, so the slide figure would flag every such page.
 */
export const MIN_FONT_PX: Record<PageKind, number> = { slides: 14, document: 10 };
/**
 * Real pixels per design px for each density. The stylesheet multiplies every size by
 * it (`--k`), and the layout estimates in compose divide the room by it.
 */
export const DENSITY_SCALE: Record<DensityId, number> = { compact: 0.88, normal: 1, comfortable: 1.12 };
/** Fewer visible characters than this (and nothing visual) makes a page empty. */
export const EMPTY_PAGE_CHARS = 20;
/** From this many content pages onwards a table of contents is generated on its own, as long as a page has a title to list. */
export const AUTO_TOC_MIN_PAGES = 5;

const ALIASES: Record<string, LayoutId> = {
  cover: 'cover',
  封面: 'cover',
  title: 'cover',
  bullets: 'bullets',
  bullet: 'bullets',
  list: 'bullets',
  要点: 'bullets',
  'two-column': 'two-column',
  two_column: 'two-column',
  twocolumn: 'two-column',
  'two-columns': 'two-column',
  columns: 'two-column',
  '2col': 'two-column',
  双栏: 'two-column',
  table: 'table',
  tables: 'table',
  表格: 'table',
  chart: 'chart',
  charts: 'chart',
  bar: 'chart',
  'bar-chart': 'chart',
  'bar_chart': 'chart',
  图表: 'chart',
  'image-text': 'image-text',
  image_text: 'image-text',
  imagetext: 'image-text',
  'image+text': 'image-text',
  'text-image': 'image-text',
  image: 'image-text',
  图文: 'image-text',
  stats: 'stats',
  stat: 'stats',
  cards: 'stats',
  card: 'stats',
  kpi: 'stats',
  numbers: 'stats',
  number: 'stats',
  'big-number': 'stats',
  'big-numbers': 'stats',
  'bignumber': 'stats',
  'big-number-cards': 'stats',
  'big_number_cards': 'stats',
  'number-cards': 'stats',
  大数字: 'stats',
  大数字卡片: 'stats',
  process: 'process',
  processes: 'process',
  steps: 'process',
  'step-by-step': 'process',
  'flow-chart': 'process',
  flowchart: 'process',
  'flow-diagram': 'process',
  'process-flow': 'process',
  流程: 'process',
  流程图: 'process',
  步骤: 'process',
  步骤图: 'process',
  timeline: 'timeline',
  'time-line': 'timeline',
  roadmap: 'timeline',
  milestones: 'timeline',
  时间线: 'timeline',
  路线图: 'timeline',
  阶段: 'timeline',
  阶段图: 'timeline',
  architecture: 'architecture',
  arch: 'architecture',
  'tech-stack': 'architecture',
  架构: 'architecture',
  架构图: 'architecture',
  分层: 'architecture',
  compare: 'compare',
  comparison: 'compare',
  versus: 'compare',
  'vs': 'compare',
  对比: 'compare',
  对比表: 'compare',
  对比矩阵: 'compare',
  toc: 'toc',
  agenda: 'toc',
  'table-of-contents': 'toc',
  contents: 'toc',
  目录: 'toc',
  flow: 'flow',
  text: 'flow',
};

/** Maps whatever name a model or caller used onto a layout id, or null when unknown. */
export function normalizeLayout(name: unknown): LayoutId | null {
  if (typeof name !== 'string') return null;
  const key = name.trim().toLowerCase().replace(/\s+/g, '-');
  return ALIASES[key] ?? ALIASES[name.trim()] ?? null;
}

const THEME_ALIASES: Record<string, ThemeId> = {
  navy: 'navy',
  blue: 'navy',
  business: 'navy',
  深蓝: 'navy',
  深蓝商务: 'navy',
  商务: 'navy',
  dark: 'dark',
  tech: 'dark',
  technology: 'dark',
  黑: 'dark',
  深色: 'dark',
  深色科技: 'dark',
  科技: 'dark',
  fresh: 'fresh',
  light: 'fresh',
  green: 'fresh',
  浅色: 'fresh',
  清新: 'fresh',
  浅色清新: 'fresh',
};

export function normalizeTheme(name: unknown): ThemeId | null {
  if (typeof name !== 'string') return null;
  const key = name.trim().toLowerCase();
  return THEME_ALIASES[key] ?? THEME_ALIASES[name.trim()] ?? null;
}

const DENSITY_ALIASES: Record<string, DensityId> = {
  compact: 'compact',
  tight: 'compact',
  dense: 'compact',
  紧凑: 'compact',
  normal: 'normal',
  default: 'normal',
  标准: 'normal',
  comfortable: 'comfortable',
  spacious: 'comfortable',
  loose: 'comfortable',
  relaxed: 'comfortable',
  宽松: 'comfortable',
};

export function normalizeDensity(name: unknown): DensityId | null {
  if (typeof name !== 'string') return null;
  const key = name.trim().toLowerCase();
  return DENSITY_ALIASES[key] ?? null;
}

export function normalizeFontStack(name: unknown): FontStackId | null {
  if (typeof name !== 'string') return null;
  const key = name.trim().toLowerCase();
  if (key === 'sans' || key === '黑体' || key === 'heiti' || key === 'default') return 'sans';
  if (key === 'serif' || key === '宋体' || key === 'songti') return 'serif';
  return null;
}

/**
 * Class names the design system defines. A model-written page may only use these;
 * every other class is removed.
 */
export const DESIGN_CLASSES: readonly string[] = [
  // page chrome and structure
  'page',
  'cover',
  'page-head',
  'page-head-title',
  'page-body',
  'page-foot',
  'page-num',
  // typography
  'kicker',
  'lead',
  'rule',
  'meta',
  'noindent',
  'caption',
  'doccover',
  'sub',
  // bullets
  'bullets',
  'lead-in',
  // two-column
  'cols',
  'col',
  'col-bar',
  // the cover's own shapes
  'cover-art',
  'cover-main',
  'long-title',
  // process and timeline; a timeline is the same steps down the page (`vertical`)
  'steps',
  'vertical',
  'step',
  'step-no',
  'step-body',
  'step-label',
  'track',
  'arrow',
  // architecture
  'arch',
  'layer',
  'layer-items',
  // compare
  'compare',
  'cmp-head',
  'cmp-row',
  'cmp-label',
  'cmp-cells',
  'cmp-cell',
  // chart
  'bars',
  'bar',
  // big-number cards
  'stats',
  'stat',
  'v-lg',
  'v-md',
  'v-sm',
  // callout
  'callout',
  // image + text
  'split',
  // table of contents
  'toc',
  'single',
  'toc-item',
  'toc-l2',
  'toc-text',
  'toc-dots',
  'toc-page',
  'toc-heading',
  // icons the service carries itself; one class per drawing
  'ico',
  ...ICON_NAMES.map((name) => `ico-${name}`),
];

export const DESIGN_CLASS_SET: ReadonlySet<string> = new Set(DESIGN_CLASSES);

/** Page marker used when a model separates pages with a line instead of <section> elements. */
export const PAGE_MARKER = '--page--';
