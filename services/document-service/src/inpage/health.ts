/**
 * Design health check, computed inside the real browser from the real layout.
 *
 * This function is serialised and run in the page by the renderer. It must be
 * self-contained: no imports, no references to anything outside its own body.
 *
 * What it reports, and how each item is measured:
 *  - overflows: an element reaching past the page box; a clipping box whose
 *    content is taller or wider than the box (scrollWidth/scrollHeight against
 *    clientWidth/clientHeight); a text block whose text spills out of its own
 *    box; text running out of a bordered card or callout it belongs to.
 *  - overlaps: two text lines covering the same pixels, or text covered by a
 *    painted box (a bar, a card, a callout) that is not its own ancestor. Every
 *    candidate is confirmed with `elementFromPoint` hit tests, so geometry that
 *    is clipped away or hidden behind something else is not reported.
 *  - density: visible characters, judged by the caller against a stated limit;
 *  - empty pages and raw JSON rendered as text.
 */

export interface HealthArgs {
  /** 0-based position of the page among `section.page`; the page must be scrolled into the viewport. */
  index: number;
  /** Text smaller than this (CSS px) is reported as hard to read. */
  minFontPx: number;
  /** Class names of the design system, used to build short stable selectors. */
  classes: string[];
}

export interface OverflowItem {
  /** CSS selector relative to the page, e.g. `div.page-body > ul.bullets > li:nth-child(7)`. */
  selector: string;
  /** First characters of the element's text. */
  text: string;
  /** How far it overflows, in CSS px. */
  by: number;
  /** `page-edge`: past the page box; `clip`: cut off by a box that hides its overflow; `text-spill`: text outside the box that should hold it. */
  kind: 'page-edge' | 'clip' | 'text-spill';
}

export interface OverlapItem {
  /** Selector of the text that collides. */
  a: string;
  /** Selector of what it collides with: another text block, or a painted box. */
  b: string;
  /** Short excerpts of both. */
  aText: string;
  bText: string;
  /** Size of the intersection, in CSS px. */
  w: number;
  h: number;
  /** `text-text` or `text-shape`. */
  kind: 'text-text' | 'text-shape';
}

export interface PageMeasure {
  /** Page box in CSS px. */
  width: number;
  height: number;
  /** Visible, non-whitespace characters outside the running header and footer. */
  chars: number;
  overflows: OverflowItem[];
  overlaps: OverlapItem[];
  has: { image: boolean; table: boolean; chart: boolean; cards: boolean };
  /** Fewer than 20 visible characters and nothing visual; a cover or a table of contents is never empty. */
  empty: boolean;
  /** A text slot on the page shows a raw JSON/JS object instead of readable text; holds an excerpt. */
  rawJson: string | null;
  /** Smallest font size of any visible body text, CSS px. */
  smallestFontPx: number | null;
  /** Text only: no image, table, chart or card. */
  textOnly: boolean;
}

type Box = { top: number; left: number; bottom: number; right: number };

interface TextLine {
  el: HTMLElement;
  box: Box;
  text: string;
}

interface Painted {
  el: HTMLElement;
  box: Box;
  /** Has a visible border or is an image, i.e. its outline is where content is meant to stay. */
  outlined: boolean;
}

export function measurePage(args: HealthArgs): PageMeasure {
  const page = document.querySelectorAll<HTMLElement>('section.page')[args.index];
  if (!page) {
    return {
      width: 0, height: 0, chars: 0, overflows: [], overlaps: [],
      has: { image: false, table: false, chart: false, cards: false },
      empty: true, rawJson: null, smallestFontPx: null, textOnly: false,
    };
  }
  const maxOverflowItems = 20;
  const maxOverlapItems = 12;
  /** Fewer visible characters than this, with nothing visual, makes a page empty. */
  const emptyPageChars = 20;
  /** A JSON object (quoted key then value), a JS object literal, or what String() makes of an object. */
  const rawJsonPattern = /"[^\s"]{1,60}"\s*:\s*("|[-\d[{tfn])|\{\s*[\w$]{1,40}\s*:\s*('[^'\n]{0,200}'|"[^"\n]{0,200}"|[^,{}\n]{1,80})\s*(,\s*[\w$]{1,40}\s*:\s*[^,{}\n]{1,80})+\s*\}|\[object Object\]/;
  const designClasses = new Set(args.classes);
  const cover = page.classList.contains('cover');
  const pageRect = page.getBoundingClientRect();
  const styleCache = new Map<Element, CSSStyleDeclaration>();
  const styleOf = (el: Element): CSSStyleDeclaration => {
    let style = styleCache.get(el);
    if (!style) {
      style = getComputedStyle(el);
      styleCache.set(el, style);
    }
    return style;
  };
  const excerpt = (el: Element): string => (el.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 40);

  // ---- selectors: a child-combinator path from the page, unique inside it -----------------
  const selectorCache = new Map<Element, string>();
  const selectorOf = (el: Element): string => {
    const cached = selectorCache.get(el);
    if (cached !== undefined) return cached;
    const parts: string[] = [];
    for (let node: Element | null = el; node && node !== page && node.parentElement; node = node.parentElement) {
      const parent = node.parentElement;
      const tag = node.tagName.toLowerCase();
      const ownClass = [...node.classList].find((name) => designClasses.has(name));
      const rivals = [...parent.children].filter((sibling) => sibling.tagName === node.tagName && (!ownClass || sibling.classList.contains(ownClass)));
      const index = [...parent.children].indexOf(node) + 1;
      parts.unshift(rivals.length > 1 ? `${tag}${ownClass ? `.${ownClass}` : ''}:nth-child(${index})` : `${tag}${ownClass ? `.${ownClass}` : ''}`);
    }
    const selector = parts.join(' > ');
    selectorCache.set(el, selector);
    return selector;
  };

  const rendered = (el: Element): boolean => {
    for (let node: Element | null = el; node && node !== page; node = node.parentElement) {
      const style = styleOf(node);
      if (style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse') return false;
    }
    return true;
  };

  // ---- visible text ------------------------------------------------------------------------
  const lines: TextLine[] = [];
  let chars = 0;
  let smallestFontPx: number | null = null;
  let rawJson: string | null = null;
  const walker = document.createTreeWalker(page, NodeFilter.SHOW_TEXT);
  const range = document.createRange();
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const value = node.nodeValue ?? '';
    if (!/\S/.test(value)) continue;
    const parent = node.parentElement;
    if (!parent || parent.closest('.page-head,.page-foot') || !rendered(parent)) continue;
    const fontPx = parseFloat(styleOf(parent).fontSize);
    if (!(fontPx > 0)) continue;
    chars += value.replace(/\s+/g, '').length;
    if (smallestFontPx === null || fontPx < smallestFontPx) smallestFontPx = fontPx;
    // Only a text slot that is itself an object counts; prose that quotes JSON does not.
    const trimmed = value.trim();
    if (rawJson === null && ((trimmed.startsWith('{') && trimmed.endsWith('}') && rawJsonPattern.test(trimmed)) || /\[object Object\]/.test(trimmed))) {
      rawJson = trimmed.slice(0, 80);
    }
    range.selectNodeContents(node);
    for (const rect of range.getClientRects()) {
      if (rect.width < 1 || rect.height < 1) continue;
      // Glyphs are about one em tall and centred in the line box: shrink to that, so
      // tight line spacing is not mistaken for text colliding with the line above it.
      const inset = Math.max(0, (rect.height - fontPx) / 2);
      lines.push({ el: parent, box: { top: rect.top + inset, bottom: rect.bottom - inset, left: rect.left, right: rect.right }, text: value });
    }
  }

  // ---- structure ----------------------------------------------------------------------------
  const has = {
    image: [...page.querySelectorAll('img')].some((img) => (img).naturalWidth > 0 && rendered(img)),
    table: [...page.querySelectorAll('table')].some(rendered),
    chart: [...page.querySelectorAll('.bars')].some(rendered),
    cards: [...page.querySelectorAll('.stats,.cols,.steps,.arch,.compare')].some(rendered),
  };
  const visual = has.image || has.table || has.chart || has.cards;

  // ---- painted boxes -------------------------------------------------------------------------
  const alpha = (color: string): number => {
    const match = /rgba?\(([^)]+)\)/.exec(color);
    if (!match) return 0;
    const parts = match[1]?.split(/[,\s/]+/).filter(Boolean).map(Number) ?? [];
    return parts.length >= 4 ? (parts[3] ?? 1) : parts.length >= 3 ? 1 : 0;
  };
  const painted: Painted[] = [];
  for (const el of [...page.querySelectorAll<HTMLElement>('*')]) {
    if (!rendered(el)) continue;
    const style = styleOf(el);
    const background = alpha(style.backgroundColor) > 0.02;
    const bordered = ['Top', 'Right', 'Bottom', 'Left'].some((side) => parseFloat(style.getPropertyValue(`border${side}Width`)) > 0 && alpha(style.getPropertyValue(`border${side}Color`)) > 0.02);
    const isImage = el.tagName === 'IMG' && (el as HTMLImageElement).naturalWidth > 0;
    if (!background && !bordered && !isImage) continue;
    const rect = el.getBoundingClientRect();
    if (rect.width < 2 || rect.height < 2) continue;
    painted.push({ el, box: { top: rect.top, bottom: rect.bottom, left: rect.left, right: rect.right }, outlined: bordered || isImage });
  }

  // ---- overflows -----------------------------------------------------------------------------
  const overflows: OverflowItem[] = [];
  const edgeCandidates: Element[] = [];
  const clips = (style: CSSStyleDeclaration): boolean => /(hidden|clip|auto|scroll)/.test(`${style.overflow}${style.overflowX}${style.overflowY}`);
  const directText = (el: Element): boolean => [...el.childNodes].some((child) => child.nodeType === Node.TEXT_NODE && /\S/.test(child.nodeValue ?? ''));

  for (const el of [...page.querySelectorAll<HTMLElement>('*')]) {
    if (!rendered(el)) continue;
    const rect = el.getBoundingClientRect();
    if (rect.width < 1 && rect.height < 1) continue;
    const style = styleOf(el);
    const fontPx = parseFloat(style.fontSize) || 16;
    const tolerance = Math.max(2, fontPx * 0.35);
    if (clips(style) && style.textOverflow !== 'ellipsis') {
      // A box that hides its overflow cuts off whatever does not fit (an ellipsis does so on purpose).
      const by = Math.max(el.scrollWidth - el.clientWidth, el.scrollHeight - el.clientHeight);
      if (by > 2) overflows.push({ selector: selectorOf(el), text: excerpt(el), by: Math.round(by), kind: 'clip' });
    } else if (directText(el) && !style.display.startsWith('inline')) {
      // A block whose own text does not fit spills it over whatever comes next.
      const by = Math.max(el.scrollWidth - el.clientWidth, el.scrollHeight - el.clientHeight);
      if (by > tolerance) overflows.push({ selector: selectorOf(el), text: excerpt(el), by: Math.round(by), kind: 'text-spill' });
    }
    if (el !== page && (rect.bottom > pageRect.bottom + 1 || rect.right > pageRect.right + 1 || rect.top < pageRect.top - 1 || rect.left < pageRect.left - 1)) {
      edgeCandidates.push(el);
    }
  }
  // Text running out of the card, column or callout it belongs to.
  for (const shape of painted) {
    if (!shape.outlined) continue;
    let worst = 0;
    for (const line of lines) {
      if (!shape.el.contains(line.el)) continue;
      worst = Math.max(
        worst,
        line.box.bottom - shape.box.bottom,
        line.box.right - shape.box.right,
        shape.box.top - line.box.top,
        shape.box.left - line.box.left,
      );
    }
    if (worst > 2) overflows.push({ selector: selectorOf(shape.el), text: excerpt(shape.el), by: Math.round(worst), kind: 'text-spill' });
  }
  // Past the page edge only the innermost elements are named: they are what actually gets cut.
  for (const el of edgeCandidates) {
    if (edgeCandidates.some((other) => other !== el && el.contains(other))) continue;
    const rect = el.getBoundingClientRect();
    const by = Math.max(0, rect.bottom - pageRect.bottom, rect.right - pageRect.right, pageRect.top - rect.top, pageRect.left - rect.left);
    overflows.push({ selector: selectorOf(el), text: excerpt(el), by: Math.round(by), kind: 'page-edge' });
  }
  if (page.scrollHeight - page.clientHeight > 1 && overflows.length === 0) {
    overflows.push({ selector: '', text: excerpt(page), by: Math.round(page.scrollHeight - page.clientHeight), kind: 'clip' });
  }
  overflows.sort((a, b) => b.by - a.by);

  // ---- overlaps ------------------------------------------------------------------------------
  const intersection = (a: Box, b: Box): { w: number; h: number } => ({
    w: Math.min(a.right, b.right) - Math.max(a.left, b.left),
    h: Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top),
  });
  const related = (hit: Element | null, el: Element): boolean => hit === el || (!!hit && (el.contains(hit) || hit.contains(el)));
  // True when the collision is actually visible: something of either party is what a pointer would hit there.
  const confirmed = (a: Box, aEl: Element, b: Box, bEl: Element): boolean => {
    const x0 = Math.max(a.left, b.left);
    const x1 = Math.min(a.right, b.right);
    const y0 = Math.max(a.top, b.top);
    const y1 = Math.min(a.bottom, b.bottom);
    const points: Array<[number, number]> = [[(x0 + x1) / 2, (y0 + y1) / 2], [x0 + 1, y0 + 1], [x1 - 1, y0 + 1], [x0 + 1, y1 - 1], [x1 - 1, y1 - 1]];
    for (const [x, y] of points) {
      if (x < 0 || y < 0 || x > window.innerWidth || y > window.innerHeight) continue;
      const hit = document.elementFromPoint(x, y);
      if (hit && (related(hit, aEl) || related(hit, bEl))) return true;
    }
    return false;
  };
  const blockOf = (el: Element): Element => (el.closest('div,section,li,td,th,tr,ul,ol,table,figure,header,footer,p,blockquote') ?? el);
  const overlaps: OverlapItem[] = [];
  // One defect per text element and block it collides with, whether that block is met as a box or as its text.
  const seen: Array<[Element, Element]> = [];
  const seenKey = (textEl: Element, other: Element): boolean => {
    const otherBlock = blockOf(other);
    for (const [a, b] of seen) if (a === textEl && b === otherBlock) return true;
    seen.push([textEl, otherBlock]);
    return false;
  };
  const short = (text: string): string => text.replace(/\s+/g, ' ').trim().slice(0, 24);

  // Text against painted boxes that do not contain it: bars, cards, callouts drawn over it.
  for (const line of lines) {
    for (const shape of painted) {
      if (shape.el.contains(line.el)) continue;
      const { w, h } = intersection(line.box, shape.box);
      if (w <= 4 || h <= 4 || seenKey(line.el, shape.el)) continue;
      if (!confirmed(line.box, line.el, shape.box, shape.el)) continue;
      overlaps.push({ a: selectorOf(line.el), b: selectorOf(shape.el), aText: short(line.text), bText: excerpt(shape.el).slice(0, 24), w: Math.round(w), h: Math.round(h), kind: 'text-shape' });
    }
  }
  // Text against text: the defect an overflow check never sees.
  for (let i = 0; i < lines.length; i++) {
    const first = lines[i]!;
    for (let j = i + 1; j < lines.length; j++) {
      const second = lines[j]!;
      if (first.box.bottom <= second.box.top || second.box.bottom <= first.box.top) continue;
      if (first.box.right <= second.box.left || second.box.right <= first.box.left) continue;
      // Inline runs of one block flow side by side by construction; only separate blocks can collide.
      if (first.el === second.el || first.el.contains(second.el) || second.el.contains(first.el)) continue;
      const { w, h } = intersection(first.box, second.box);
      if (w <= 4 || h <= 4 || seenKey(first.el, second.el)) continue;
      if (!confirmed(first.box, first.el, second.box, second.el)) continue;
      overlaps.push({ a: selectorOf(first.el), b: selectorOf(second.el), aText: short(first.text), bText: short(second.text), w: Math.round(w), h: Math.round(h), kind: 'text-text' });
    }
  }
  overlaps.sort((x, y) => y.w * y.h - x.w * x.h);

  return {
    width: Math.round(pageRect.width * 100) / 100,
    height: Math.round(pageRect.height * 100) / 100,
    chars,
    overflows: overflows.slice(0, maxOverflowItems),
    overlaps: overlaps.slice(0, maxOverlapItems),
    has,
    // A cover may legitimately hold nothing but a short title, and a table of contents holds only what it lists.
    empty: !cover && page.dataset.layout !== 'toc' && chars < emptyPageChars && !visual,
    rawJson,
    smallestFontPx,
    // Covers and tables of contents are text by nature; that is not a finding.
    textOnly: !visual && chars > 0 && !cover && page.dataset.layout !== 'toc',
  };
}
