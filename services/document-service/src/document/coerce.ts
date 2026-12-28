/**
 * Turns whatever a model put into content fields into the shapes the templates
 * accept. Objects where text was expected (a stat card nested inside a column's
 * points) become readable sentences, never raw JSON.
 */
import { iconOf, type IconName } from '../design/icons.js';
import { DATA_IMAGE_PATTERN } from './images.js';

const TEXT_KEYS = ['value', 'label', 'heading', 'title', 'text', 'name', 'note'] as const;

/** Readable text for any JSON value: primitives as-is, objects as their values joined by spaces. */
export function textOf(value: unknown, depth = 0): string {
  if (value === null || value === undefined) return '';
  if (typeof value !== 'object') {
    if (typeof value === 'string') return value;
    // A number or a flag is shown as written; anything else (a symbol) has no readable form.
    return typeof value === 'number' || typeof value === 'boolean' || typeof value === 'bigint' ? String(value) : '';
  }
  if (depth > 8) return '';
  if (Array.isArray(value)) {
    return value
      .map((item) => textOf(item, depth + 1))
      .filter(Boolean)
      .join(' ');
  }
  const record = value as Record<string, unknown>;
  let parts = TEXT_KEYS.map((key) => textOf(record[key], depth + 1)).filter(Boolean);
  if (!parts.length) {
    parts = Object.values(record)
      .map((item) => textOf(item, depth + 1))
      .filter(Boolean);
  }
  return [...new Set(parts)].join(' ');
}

/** A list of text from a list, a single value, or a map of values. */
export function listOf(value: unknown): string[] {
  if (value === null || value === undefined) return [];
  const one = (item: unknown): string[] => {
    const text = textOf(item).replace(/\s+/g, ' ').trim();
    return text ? [text] : [];
  };
  if (Array.isArray(value)) return value.flatMap(one);
  if (typeof value === 'object') return Object.values(value as Record<string, unknown>).flatMap(one);
  return one(value);
}

const isRecord = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value);

/** Finite number from "1,240", "92%", 120 …; null when there is no number. */
export function numberOf(value: unknown): number | null {
  if (typeof value === 'number') return Number.isFinite(value) ? value : null;
  if (typeof value !== 'string') return null;
  const match = /[-+]?\d[\d,]*(?:\.\d+)?/.exec(value);
  if (!match) return null;
  const parsed = Number(match[0].replace(/,/g, ''));
  return Number.isFinite(parsed) ? parsed : null;
}

/** An embedded raster image (`data:image/…;base64,…`) or null for anything else. */
export function dataImageOf(value: unknown): string | null {
  if (typeof value !== 'string') return null;
  const match = DATA_IMAGE_PATTERN.exec(value.replace(/\s+/g, ''));
  if (!match) return null;
  const type = (match[1] ?? 'png').toLowerCase();
  return `data:image/${type === 'jpg' ? 'jpeg' : type};base64,${match[2] ?? ''}`;
}

/** Figure size of a big-number card, largest to smallest. compose picks it from the value's estimated width. */
export type StatSize = 'v-lg' | 'v-md' | 'v-sm';

export interface StatCard {
  value: string;
  label: string;
  note: string;
  /** Set while a deck is composed; a card that was not planned yet shows its value at the largest size. */
  size?: StatSize;
  /** The icon the model named for the card, when it named one that exists. */
  icon?: IconName | null;
}

/** One step of a process or of a timeline. `label` is the time or the phase the step falls in. */
export interface StepData {
  label: string;
  title: string;
  desc: string;
  /** The icon the model named for the step, when it named one that exists. */
  icon: IconName | null;
}

/** One layer of an architecture: what it is called and what it holds. */
export interface LayerData {
  name: string;
  items: string[];
  /** The icon the model named for the layer, when it named one that exists. */
  icon: IconName | null;
}

export interface ChartItem {
  label: string;
  /** The figure as written, e.g. "40分钟", "1,286", "92%". */
  value: string;
  number: number | null;
  unit: string | null;
}

export interface TableData {
  header: string[];
  rows: string[][];
}

export interface ColumnData {
  heading: string;
  points: string[];
  /** The icon the model named for the group, when it named one that exists. */
  icon?: IconName | null;
}

export interface SlideData {
  title: string;
  kicker: string;
  lead: string;
  meta: string;
  callout: string;
  bullets: string[];
  columns: ColumnData[];
  table: TableData | null;
  chart: ChartItem[] | null;
  stats: StatCard[];
  image: string | null;
  /** The steps of a process or of a timeline; empty for every other page. */
  steps: StepData[];
  /** The layers of an architecture; empty for every other page. */
  layers: LayerData[];
  /** Where the steps on this page are numbered from: 1, or further on when a long process was split over pages. */
  stepsFrom?: number;
}

export interface BlockData {
  type: 'h1' | 'h2' | 'h3' | 'h4' | 'p' | 'ul' | 'ol' | 'table' | 'image' | 'quote';
  text: string;
  items: string[];
  table: TableData | null;
  image: string | null;
  noindent: boolean;
}

const clean = (value: unknown): string => textOf(value).replace(/\s+/g, ' ').trim();
const pick = (record: Record<string, unknown>, keys: string[]): unknown => {
  for (const key of keys) if (record[key] !== undefined && record[key] !== null) return record[key];
  return undefined;
};

/** A list of steps, each an object with a title and a description, or just its title. A bare string is one step. */
function stepsOf(value: unknown): StepData[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((item): StepData[] => {
    if (!isRecord(item)) {
      const title = clean(item);
      return title ? [{ label: '', title, desc: '', icon: null }] : [];
    }
    let title = clean(pick(item, ['title', 'name', 'heading', 'step']));
    let desc = clean(pick(item, ['desc', 'description', 'detail', 'content', 'points', 'text', 'note']));
    if (!title && desc) [title, desc] = [desc, ''];
    if (!title) return [];
    return [{ label: clean(pick(item, ['label', 'time', 'phase', 'stage', 'period', 'when'])), title, desc, icon: iconOf(item.icon) }];
  });
}

/** A list of layers, each an object with a name and what it holds. A layer written as one string is named by it and holds nothing. */
function layersOf(value: unknown): LayerData[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((item): LayerData[] => {
    if (!isRecord(item)) {
      const name = clean(item);
      return name ? [{ name, items: [], icon: null }] : [];
    }
    const name = clean(pick(item, ['name', 'title', 'layer', 'heading', 'label']));
    const held = pick(item, ['items', 'components', 'modules', 'points', 'services', 'text']);
    const items = held === undefined ? [] : listOf(held);
    if (!name && !items.length) return [];
    return [{ name, items, icon: iconOf(item.icon) }];
  });
}

function tableOf(value: unknown): TableData | null {
  if (Array.isArray(value)) {
    // Rows only: the first row is the header.
    const rows = value.map((row) => listOf(row));
    const header = rows.shift() ?? [];
    return rows.length || header.length ? { header, rows: rows.filter((row) => row.length) } : null;
  }
  if (!isRecord(value)) return null;
  const header = listOf(pick(value, ['header', 'headers', 'columns', 'head']));
  const rows = listOfRows(pick(value, ['rows', 'body', 'data']) ?? []);
  const all = listOf(value);
  if (!header.length && !rows.length) return all.length > 1 ? { header: all, rows: [] } : null;
  return { header, rows };
}

const listOfRows = (value: unknown): string[][] => {
  if (!Array.isArray(value)) return [];
  return value
    .map((row) => (isRecord(row) ? Object.values(row).map((cell) => clean(cell)) : listOf(row)))
    .filter((row) => row.some(Boolean));
};

function chartOf(value: unknown): ChartItem[] | null {
  let items: unknown = value;
  let unit: unknown = null;
  if (isRecord(value) && !Array.isArray(value)) {
    items = pick(value, ['items', 'data', 'series', 'values', 'points']) ?? [];
    unit = pick(value, ['unit', 'unitName']);
  }
  if (!Array.isArray(items)) return null;
  return (items as unknown[])
    .map((item: unknown) => {
      const record = isRecord(item) ? item : null;
      const label = clean(record ? pick(record, ['label', 'name', 'category', 'x', 'key']) : item);
      const rawValue = record ? pick(record, ['value', 'y', 'count', 'amount', 'number']) : item;
      const itemUnit = record ? clean(pick(record, ['unit', 'unitName'])) : '';
      const value = clean(rawValue);
      return { label, value, number: numberOf(rawValue), unit: itemUnit || clean(unit) || null };
    })
    .filter((item) => item.label || item.value);
}

function statsOf(value: unknown): StatCard[] {
  if (!Array.isArray(value)) return listOf(value).map((text) => ({ value: text, label: '', note: '' }));
  return value
    .map((item) => {
      if (!isRecord(item)) return { value: clean(item), label: '', note: '' };
      return {
        value: clean(pick(item, ['value', 'number', 'count', 'figure'])),
        label: clean(pick(item, ['label', 'name', 'title', 'metric'])),
        note: clean(pick(item, ['note', 'notes', 'desc', 'description', 'sub'])),
        icon: iconOf(item.icon),
      };
    })
    .filter((card) => card.value || card.label);
}

function columnsOf(value: unknown): ColumnData[] {
  if (!Array.isArray(value)) return [];
  return value
    .map((column): ColumnData => {
      if (!isRecord(column)) return { heading: '', points: listOf(column) };
      const heading = clean(pick(column, ['heading', 'title', 'name', 'label', 'header']));
      const rawPoints = pick(column, ['points', 'items', 'bullets', 'list']);
      return { heading, points: rawPoints === undefined ? [] : listOf(rawPoints), icon: iconOf(column.icon) };
    })
    .filter((column) => column.heading || column.points.length);
}

/** Coerces one model-written slide into template data. */
export function slideDataOf(raw: unknown): SlideData {
  const record = isRecord(raw) ? raw : {};
  const table = tableOf(pick(record, ['table', 'rows']));
  return {
    title: clean(pick(record, ['title', 'heading', 'name'])),
    kicker: clean(pick(record, ['kicker', 'section', 'tag', 'eyebrow'])),
    lead: clean(pick(record, ['lead', 'subtitle', 'summary'])),
    meta: clean(pick(record, ['meta', 'author', 'presenter', 'date'])),
    callout: clean(pick(record, ['callout', 'conclusion', 'takeaway', 'note'])),
    bullets: listOf(pick(record, ['bullets', 'points', 'items', 'list'])),
    columns: columnsOf(pick(record, ['columns', 'cols', 'compare'])),
    table: table && (table.header.length || table.rows.length) ? table : null,
    chart: chartOf(pick(record, ['chart', 'bars', 'graph'])),
    stats: statsOf(pick(record, ['stats', 'cards', 'numbers', 'kpi'])),
    image: dataImageOf(pick(record, ['image', 'img', 'src', 'picture'])),
    steps: stepsOf(pick(record, ['steps', 'process', 'flow', 'roadmap', 'phases', 'stages'])),
    layers: layersOf(pick(record, ['layers', 'architecture', 'arch'])),
  };
}

const BLOCK_ALIASES: Record<string, BlockData['type']> = {
  h1: 'h1', heading1: 'h1', 'heading-1': 'h1', title: 'h1',
  h2: 'h2', heading2: 'h2', 'heading-2': 'h2',
  h3: 'h3', heading3: 'h3', 'heading-3': 'h3',
  h4: 'h4', heading4: 'h4', 'heading-4': 'h4',
  p: 'p', paragraph: 'p', text: 'p', body: 'p',
  ul: 'ul', bullets: 'ul', bullet: 'ul', list: 'ul',
  ol: 'ol', 'numbered-list': 'ol', 'ordered': 'ol', numbered: 'ol',
  table: 'table',
  image: 'image', picture: 'image', img: 'image', figure: 'image',
  quote: 'quote', blockquote: 'quote', callout: 'quote', note: 'quote',
};

/** Coerces one model-written block into document data. Unknown block types keep their text as a paragraph. */
export function blockDataOf(raw: unknown): BlockData {
  const empty: BlockData = { type: 'p', text: '', items: [], table: null, image: null, noindent: false };
  if (!isRecord(raw)) {
    const text = clean(raw);
    return text ? { ...empty, text } : empty;
  }
  const declared = clean(raw.type ?? raw.kind).toLowerCase().replace(/\s+/g, '-');
  const type = BLOCK_ALIASES[declared] ?? null;
  const base: BlockData = { ...empty, noindent: raw.noindent === true || raw.indent === false };
  if (type === 'ul' || type === 'ol') {
    const items = listOf(pick(raw, ['items', 'points', 'bullets', 'list']) ?? (typeof raw.text === 'string' ? raw.text.split(/\n/) : []));
    return items.length ? { ...base, type, items } : { ...base, text: clean(pick(raw, ['text'])) };
  }
  if (type === 'table') {
    const table = tableOf(pick(raw, ['table', 'data']) ?? raw);
    return table ? { ...base, type, table, text: clean(raw.caption) } : { ...base, text: clean(raw) };
  }
  if (type === 'image') {
    const image = dataImageOf(pick(raw, ['src', 'image', 'url', 'data']));
    return image ? { ...base, type, image, text: clean(pick(raw, ['caption', 'alt', 'text'])) } : { ...base, text: clean(pick(raw, ['caption', 'text'])) };
  }
  const text = clean(pick(raw, ['text', 'content', 'body']) ?? (type ? '' : raw));
  return text ? { ...base, type: type ?? 'p', text } : (type && type.startsWith('h') ? base : empty);
}

// ---- units -----------------------------------------------------------------------

const PERCENT_WORDS = new Set(['%', '％', '百分比', '百分数', '百分', 'pct']);
const COUNT_WORDS = new Set(['个', '项', '份', '条', '件', '次', '名']);
const PEOPLE_WORDS = new Set(['人', '人数', '人次', '员工']);
/** Longest first so that 分钟 is not read as 分. */
const UNIT_WORDS = [
  '百分比', '百分数', '分钟', '小时', '个月', '万元', '亿元', '公里', '千米', '人次', '人数', '毫米', '厘米',
  '周', '月', '年', '天', '日', '元', '万', '亿', '分', '秒', '个', '项', '份', '条', '件', '次', '人', '名',
  '台', '套', '家', '户', '度', '吨', '岁', '%', '％',
];
const TIME_LABEL = /^(?:\d{4}\s*年(?:\s*\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?)?|\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?|第?\s*[一二三四五六七八九十\d]+\s*(?:季度|季|周|星期|个月|月|年|天|日)|[qh][1-4](?:\s*[-/'’]?\s*\d{2,4})?|fy\s?\d{2,4}|(?:上半|下半|前\d+|后\d+)\s*(?:年|月)|\d{4}\s*[-/]\s*\d{1,2})$/i;

const canonicalUnit = (word: string): string => {
  if (PERCENT_WORDS.has(word)) return 'percent';
  if (COUNT_WORDS.has(word)) return 'count';
  if (PEOPLE_WORDS.has(word)) return 'people';
  return word;
};

/** The unit a chart item is expressed in, from its `unit`, its value or its label; null = none stated. */
export function unitOfItem(item: { label: string; value: string; unit: string | null }): string | null {
  if (item.unit) return canonicalUnit(item.unit.trim());
  const valueTail = /^[^A-Za-z%％]*?(\d[\d,]*(?:\.\d+)?)\s*([^\d\s,.]+)?$/.exec(item.value.trim());
  if (valueTail?.[2]) return canonicalUnit(valueTail[2]);
  const label = item.label.trim();
  // A unit in brackets is the clearest signal: 平均查找耗时（分钟）.
  const bracket = /[（([【]\s*([^（）()[\]【】]{1,8})\s*[）)\]】]\s*$/.exec(label);
  if (bracket?.[1]) return canonicalUnit(bracket[1].trim());
  const bare = label.replace(/[（([【][^（）()[\]【】]*[）)\]】]\s*$/, '').replace(/[\s:：]+$/, '');
  if (TIME_LABEL.test(bare)) return null;
  for (const word of UNIT_WORDS) {
    if (bare.endsWith(word) && !TIME_LABEL.test(bare.slice(0, -word.length))) return canonicalUnit(word);
  }
  return null;
}

export interface UnitCheck {
  /** True when the items mix measures that have no common axis. */
  mixed: boolean;
  units: string[];
}

/**
 * Decides whether chart items belong on one axis. Time series (4月, 5月 …) and
 * plain categories do; minutes next to percentages next to head counts do not.
 */
export function checkUnits(items: Array<{ label: string; value: string; unit: string | null }>): UnitCheck {
  if (items.length < 2) return { mixed: false, units: [] };
  const units = new Set<string>();
  for (const item of items) {
    const label = item.label.trim();
    const isTime = TIME_LABEL.test(label.replace(/[（([【][^（）()[\]【】]*[）)\]】]\s*$/, '').trim());
    units.add(isTime && !item.unit ? 'number' : (unitOfItem(item) ?? 'number'));
  }
  const list = [...units];
  return { mixed: list.length > 1, units: list };
}
