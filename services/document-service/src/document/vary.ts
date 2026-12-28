/**
 * A deck that reads as one list after another, laid out differently without a
 * model.
 *
 * The render measures a deck and says when four content pages in a row are laid
 * out one way, or seven in ten are plain lists. Asked again, a model may or may
 * not cure it, and it costs a call. This is the cure the system has on its own:
 * a page that is nothing but a list, in a deck that reads so, is laid out
 * another way its own points support.
 *
 *  - points that each open with a time or a stage become a timeline;
 *  - points that each open with "第 N 步" become a process;
 *  - points that each name a layer and what it holds become an architecture;
 *  - points that each pair a name with what it says of it, or a few short
 *    points, become cards side by side.
 *
 * What is bound to stay as it was, stays: not a word, the page count, the pages
 * that are not lists. A page is only taken where its words laid out the new way
 * come to the very same words, and where they fit the one page with room to
 * spare; anywhere else it is left as it is, for the caller to have a model see
 * to. In such a deck every page that is a drawing is drawn, and cards are laid
 * out only as far as it takes for the deck to stop reading as one list after
 * another; a deck that does not read so is not touched at all. Both paths
 * arrive here as the same page document, so a page the templates laid out and a
 * page a model wrote are read alike.
 */
import { parseFragment, type DefaultTreeAdapterTypes as PTree } from 'parse5';
import { DENSITY_SCALE, type LayoutId } from '../design/constants.js';
import { suggestIcon } from '../design/icons.js';
import type { Relaid } from '../render/contract.js';
import type { ColumnData, SlideData, StepData } from './coerce.js';
import { contentBody, emptySlide, expandSlide, layersOfPoints, LAYOUT_LABEL, processOfPoints, richText, type Planned } from './compose.js';
import { emWidth } from './estimate.js';
import { buildDocument, escapeText, type DocSpec } from './page-doc.js';

type PNode = PTree.Node;
type PElement = PTree.Element;

const isElement = (node: PNode | undefined): node is PElement => !!node && 'tagName' in node && node.nodeName === node.tagName;
const isText = (node: PNode): node is PTree.TextNode => node.nodeName === '#text';
const childrenOf = (node: PNode): PNode[] => ('childNodes' in node ? (node.childNodes as PNode[]) : []);
const tagOf = (node: PElement): string => node.tagName.toLowerCase();
const classesOf = (node: PElement): string[] => (node.attrs.find((attr) => attr.name === 'class')?.value ?? '').split(/\s+/).filter(Boolean);
const isTagged = (node: PNode | undefined, tag: string, cls?: string): node is PElement =>
  isElement(node) && tagOf(node) === tag && (!cls || classesOf(node).includes(cls));
const blank = (node: PNode): boolean => isText(node) && !/\S/.test(node.value);
const fragmentOf = (html: string): PNode[] => (parseFragment(html).childNodes as PNode[]).filter((node) => !blank(node));

// ---- a page read as a list ----------------------------------------------------------------

/** Beyond its words, a text slot may hold the two marks the templates write: bold and code. */
const MARKS = new Set(['b', 'strong', 'code']);

/** A text slot as the text a template takes back, its marks in the two conventions it reads; null where the slot holds anything else. */
function readSlot(nodes: PNode[]): string | null {
  let text = '';
  for (const node of nodes) {
    if (isText(node)) {
      text += node.value;
      continue;
    }
    if (!isElement(node) || node.attrs.length || !MARKS.has(tagOf(node))) return null;
    const inner = readSlot(childrenOf(node));
    if (inner === null) return null;
    text += tagOf(node) === 'code' ? `\`${inner}\`` : `**${inner}**`;
  }
  return text;
}

/** The slot as a template writes it, to be sure the text read off it lays out word for word. */
function writtenOf(nodes: PNode[]): string {
  return nodes
    .map((node) => {
      if (isText(node)) return escapeText(node.value);
      if (!isElement(node)) return '';
      return tagOf(node) === 'code' ? `<code>${writtenOf(childrenOf(node))}</code>` : `<b>${writtenOf(childrenOf(node))}</b>`;
    })
    .join('');
}

/**
 * The page as a list of points, where it is nothing else: a kicker, a title,
 * the rule, a lead, the points and a callout, as the templates write them or as
 * a model wrote the same. Every slot has to read back into the very markup it
 * has. A page with anything more on it, or a slot that would not come back the
 * same, is not a list page here.
 */
function readList(body: string): { data: SlideData; nodes: PNode[] } | null {
  const top = fragmentOf(body);
  let at = 0;
  /** The next slot where the page has one there: its text, '' where it has none; null where the text would not lay out as the very markup it has. */
  const slot = (tag: string, cls?: string): string | null => {
    const node = top[at];
    if (!isTagged(node, tag, cls)) return '';
    at++;
    const text = readSlot(childrenOf(node));
    return text !== null && richText(text) === writtenOf(childrenOf(node)) ? text : null;
  };
  let text = slot('div', 'kicker');
  if (text === null) return null;
  const kicker = text;
  text = slot('h2');
  if (text === null) return null;
  const title = text;
  slot('div', 'rule');
  text = slot('p', 'lead');
  if (text === null) return null;
  const lead = text;
  const list = top[at];
  if (!isTagged(list, 'ul', 'bullets')) return null;
  at++;
  const items = childrenOf(list).filter((node) => !blank(node));
  if (!items.length) return null;
  const bullets: string[] = [];
  for (const item of items) {
    if (!isTagged(item, 'li') || item.attrs.length) return null;
    text = readSlot(childrenOf(item));
    if (text === null || !text.trim() || richText(text) !== writtenOf(childrenOf(item))) return null;
    bullets.push(text.trim());
  }
  text = slot('div', 'callout');
  if (text === null || at !== top.length) return null;
  return { data: { ...emptySlide(), title, kicker, lead, callout: text, bullets }, nodes: top };
}

// ---- what a list can be laid out as -------------------------------------------------------

/**
 * A time or a stage or a step at the head of a point, closed by a pause:
 * "2025年Q1：", "3月底，", "第一阶段：", "第一步：". A number of months is neither
 * ("3个月内完成" names no date).
 */
const HEAD = /^\s*((?:(?:19|20)\d{2}\s*年(?:\s*\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?)?(?:\s*(?:[Qq][1-4]|上半年|下半年|第?\s*[一二三四1-4]\s*季度|年初|年中|年底|初|中|底|末))?|\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?(?:初|中|底|末)?|第?\s*[一二三四五六七八九十\d]+\s*(?:阶段|季度|期)|步骤\s*[一二三四五六七八九十\d]+|第\s*[一二三四五六七八九十\d]+\s*步))\s*[：:，,、]\s*/;

interface Headed {
  head: string;
  rest: string;
  step: boolean;
}

/** Every point opened by such a head, with the head and what follows it; null where one does not. */
function headed(bullets: string[]): Headed[] | null {
  if (bullets.length < 3 || bullets.length > 8) return null;
  const heads: Headed[] = [];
  for (const bullet of bullets) {
    const found = HEAD.exec(bullet);
    if (!found) return null;
    const head = (found[1] ?? '').replace(/\s+/g, '');
    heads.push({ head, rest: bullet.slice(found[0].length).trim(), step: /步/.test(head) });
  }
  // One head on every point says how the page was written, not what happens in it.
  if (new Set(heads.map((item) => item.head)).size < 2) return null;
  return heads;
}

/** What follows a head: a name where it is short enough to set large, a description otherwise, as a process reads it. */
const split = (rest: string): { title: string; desc: string } => (emWidth(rest) <= 16 ? { title: rest, desc: '' } : { title: '', desc: rest });

/** A point that pairs a name of two to twelve characters with what it says of it. */
const NAMED = /^([^：:]{2,12})[：:]\s*([\s\S]+)$/;
const namedCards = (bullets: string[]): ColumnData[] | null => {
  if (bullets.length < 2 || bullets.length > 8) return null;
  const cards: ColumnData[] = [];
  for (const bullet of bullets) {
    const found = NAMED.exec(bullet);
    if (!found) return null;
    const heading = (found[1] ?? '').trim();
    cards.push({ heading, points: [(found[2] ?? '').trim()], icon: suggestIcon(heading) });
  }
  return cards;
};

/** A few short points as a card each; more of them, or longer ones, as two cards of half the points. */
const plainCards = (bullets: string[]): ColumnData[] | null => {
  const widths = bullets.map(emWidth);
  const card = (points: string[]): ColumnData => ({ heading: '', points, icon: null });
  if (bullets.length >= 2 && bullets.length <= 4 && widths.every((width) => width <= 16)) return bullets.map((bullet) => card([bullet]));
  if (bullets.length >= 3 && bullets.length <= 6 && widths.every((width) => width <= 40)) {
    const half = Math.ceil(bullets.length / 2);
    return [card(bullets.slice(0, half)), card(bullets.slice(half))];
  }
  return null;
};

/** The other layouts a list of points supports, the one that says most about them first. Each says why it was taken. */
function alternatesOf(data: SlideData): Planned[] {
  const { bullets } = data;
  const out: Planned[] = [];
  const take = (layout: LayoutId, changed: SlideData, why: string): void => {
    if (!out.some((other) => other.layout === layout)) out.push({ layout, data: changed, why });
  };
  const base: SlideData = { ...data, bullets: [] };
  const heads = headed(bullets);
  if (heads && heads.every((item) => item.step)) {
    const { steps } = processOfPoints(heads.map((item) => item.rest)) ?? { steps: heads.map((item): StepData => ({ label: '', ...split(item.rest), icon: null })), bullets: [] };
    take('process', { ...base, steps: steps.map((step, at): StepData => ({ ...step, label: heads[at]?.head ?? '' })) }, '要点是依次编号的步骤');
  }
  if (heads && heads.every((item) => !item.step)) {
    take('timeline', { ...base, steps: heads.map((item): StepData => ({ label: item.head, ...split(item.rest), icon: null })) }, '要点都带着时间或阶段');
  }
  // A layer names what it holds in a few words each: a sentence after the colon is a description, which is what the cards below are for.
  const layers = layersOfPoints(bullets);
  if (layers?.every((layer) => layer.items.length >= 2 && layer.items.every((item) => emWidth(item) <= 12))) {
    take('architecture', { ...base, layers }, '每条要点都是一个层和它由什么组成');
  }
  const named = namedCards(bullets);
  if (named) take('two-column', { ...base, columns: named }, '每条要点都是一个名称和它的说明');
  const plain = plainCards(bullets);
  if (plain) take('two-column', { ...base, columns: plain }, '几条并列的要点');
  return out;
}

// ---- the deck -----------------------------------------------------------------------------

/** What a page says, stripped of what carries no word: spaces, punctuation, and the number a step is decorated with. */
const wordsOf = (nodes: PNode[]): string => {
  let words = '';
  const walk = (list: PNode[]): void => {
    for (const node of list) {
      if (isText(node)) words += node.value;
      else if (isElement(node) && !classesOf(node).includes('step-no')) walk(childrenOf(node));
    }
  };
  walk(nodes);
  return words.replace(/[\s\p{P}]+/gu, '');
};

export interface Varied {
  spec: DocSpec;
  /** The canonical HTML of `spec`. */
  html: string;
  relaid: Relaid[];
}

/**
 * Re-lays the list pages of a deck that reads as one list after another, as far
 * as their points allow, until it no longer does: no four content pages in a
 * row with one layout, and plain lists under seven in ten. Every page whose
 * points are a process, a timeline or an architecture is drawn as one; the rest
 * is laid out as cards only as far as those two measures take. Null where
 * nothing could be laid out differently, and for anything that is not a deck
 * of slides.
 */
export function varyDocument(spec: DocSpec): Varied | null {
  if (spec.kind !== 'slides') return null;
  const content = spec.pages.flatMap((page, at) => (page.cover || page.layout === 'toc' ? [] : [at]));
  if (content.length < 4) return null;
  const layouts = spec.pages.map((page) => page.layout as string);
  /** The longest run of content pages laid out one way, one after the other. */
  const runOf = (layout: string): { at: number; length: number } => {
    let best = { at: 0, length: 0 };
    let run = { at: 0, length: 0 };
    for (const at of content) {
      run = layouts[at] === layout ? { at: run.length ? run.at : at, length: run.length + 1 } : { at: 0, length: 0 };
      if (run.length > best.length) best = run;
    }
    return best;
  };
  const lists = (): number => content.filter((at) => layouts[at] === 'bullets').length;
  // Only a deck that reads as one list after another is touched, by the render's own two measures of it.
  if (runOf('bullets').length < 4 && lists() * 10 < content.length * 7) return null;

  // The other layout has to hold the page on one page as though the type were a size larger, so that it still does where the estimate errs.
  const roomy = DENSITY_SCALE[spec.density] * DENSITY_SCALE.comfortable;
  const spare = new Map<number, Planned[]>();
  const alternativesOf = (at: number): Planned[] => {
    const known = spare.get(at);
    if (known) return known;
    const page = spec.pages[at];
    const list = page ? readList(page.body) : null;
    const found: Planned[] = [];
    if (list) {
      for (const other of alternatesOf(list.data)) {
        if (expandSlide(other, roomy, at + 1, []).length !== 1) continue;
        // The page laid out the other way has to say exactly what it said as a list.
        if (wordsOf(fragmentOf(contentBody(other.data, other.layout))) === wordsOf(list.nodes)) found.push(other);
      }
    }
    spare.set(at, found);
    return found;
  };

  /** How much a page's other layout says about its points: a drawing of what they are comes before cards. */
  const RANK: Partial<Record<LayoutId, number>> = { process: 0, timeline: 0, architecture: 0 };
  const rankOf = (at: number): number => {
    const first = alternativesOf(at)[0];
    return first ? (RANK[first.layout] ?? 1) : 9;
  };

  const chosen = new Map<number, Planned>();
  /** Pages no other layout would take, or none that leaves four in a row. */
  const spent = new Set<number>();
  const lay = (at: number): boolean => {
    for (const other of alternativesOf(at)) {
      layouts[at] = other.layout;
      const fits = runOf(other.layout).length < 4;
      layouts[at] = 'bullets';
      if (!fits) continue;
      chosen.set(at, other);
      layouts[at] = other.layout;
      return true;
    }
    spent.add(at);
    return false;
  };

  // What the points are is drawn wherever they are in such a deck: a process, a timeline, an architecture.
  for (const at of content) if (rankOf(at) === 0) lay(at);
  // No four in a row. A long run of lists is cut where the page nearest its third is; what follows the cut is cut in its turn.
  const whole = new Set<number>();
  for (;;) {
    const run = runOf('bullets');
    if (run.length < 4 || whole.has(run.at)) break;
    const cuts = Array.from({ length: Math.min(3, run.length - 1) }, (_, i) => run.at + 1 + i).sort((a, b) => rankOf(a) - rankOf(b) || Math.abs(a - run.at - 2) - Math.abs(b - run.at - 2));
    const broke = cuts.some(lay) || content.filter((at) => at > run.at && at < run.at + run.length && !spent.has(at)).some(lay);
    if (!broke) whole.add(run.at);
  }
  // Lists under seven in ten: the pages whose points say most about their layout go first, and among equals the ones nearest the middle of the deck.
  for (;;) {
    if (lists() * 10 < content.length * 7) break;
    const middle = (content[0] ?? 0) + (content.length - 1) / 2;
    const left = content.filter((at) => layouts[at] === 'bullets' && !spent.has(at)).sort((a, b) => rankOf(a) - rankOf(b) || Math.abs(a - middle) - Math.abs(b - middle));
    if (!left.some(lay)) break;
  }

  if (!chosen.size) return null;
  const varied: DocSpec = {
    ...spec,
    pages: spec.pages.map((page, at) => {
      const other = chosen.get(at);
      return other ? { ...page, layout: other.layout, body: contentBody(other.data, other.layout) } : page;
    }),
  };
  const relaid = [...chosen].sort((a, b) => a[0] - b[0]).map(([at, other]): Relaid => ({ page: at + 1, from: 'bullets', to: other.layout, why: `第 ${at + 1} 页由要点列表改为${DRAWN[other.layout] ?? LAYOUT_LABEL[other.layout]}：${other.why}` }));
  return { spec: varied, html: buildDocument(varied), relaid };
}

/** How each layout is named where a user is told a page was changed into it. */
const DRAWN: Partial<Record<LayoutId, string>> = { process: '流程图', timeline: '时间线', architecture: '架构图', 'two-column': '双栏卡片' };
