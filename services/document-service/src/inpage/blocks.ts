/**
 * Turns each page's structure into native Word building blocks: paragraphs with
 * their real character formatting, heading levels, lists, tables and pictures.
 * Word re-flows the text itself, so only structure and emphasis are carried over,
 * never pixel positions.
 *
 * Runs inside the page; must stay self-contained.
 */

export interface RunInfo {
  text: string;
  bold: boolean;
  italic: boolean;
  color: string;
  sizePx: number;
}

export type BlockInfo =
  | { type: 'heading'; level: 1 | 2 | 3; runs: RunInfo[] }
  | { type: 'paragraph'; runs: RunInfo[]; indent: boolean; align: 'left' | 'center' | 'right'; shade: string | null; sizePx: number }
  | { type: 'list'; ordered: boolean; items: RunInfo[][] }
  /** Head rows, each a list of cells, each cell a list of runs. */
  | { type: 'table'; head: RunInfo[][][]; rows: Array<Array<{ runs: RunInfo[]; shaded: boolean }>> }
  | { type: 'image'; src: string; width: number; height: number; caption: string }
  | { type: 'cover'; title: string; lines: string[] }
  | { type: 'toc'; title: string; entries: string[] }
  /** Start a new Word page here (between slides). */
  | { type: 'break' };

export interface PageBlocks {
  layout: string;
  cover: boolean;
  title: string;
  blocks: BlockInfo[];
}

/**
 * Reads the structure of every page in the document. Self-contained: the function
 * is serialised and run in the page on its own, so every helper it needs is
 * declared inside it.
 */
export function pageBlocks(): PageBlocks[] {
  const inlineTags = new Set(['A', 'B', 'I', 'U', 'S', 'STRONG', 'EM', 'SPAN', 'SMALL', 'SUP', 'SUB', 'CODE', 'BR']);
  const headings: Record<string, 1 | 2 | 3> = { H1: 1, H2: 2, H3: 3 };
  const toHex = (color: string): string | null => {
    const match = color && /rgba?\(([^)]+)\)/.exec(color);
    if (!match) return null;
    const parts = match[1]?.split(/[,\s/]+/).filter(Boolean).map(Number) ?? [];
    return parts.length >= 3 ? parts.slice(0, 3).map((value) => Math.round(value).toString(16).padStart(2, '0')).join('').toUpperCase() : null;
  };
  const textOf = (el: Element | null): string => (el?.textContent ?? '').replace(/\s+/g, ' ').trim();
  const runsOf = (el: HTMLElement): RunInfo[] => {
    const out: RunInfo[] = [];
    const walk = (node: Node, bold: boolean, italic: boolean, color: string, sizePx: number): void => {
      for (const child of node.childNodes) {
        if (child.nodeType === Node.TEXT_NODE) {
          const text = (child.nodeValue ?? '').replace(/\s+/g, ' ');
          if (text.trim()) out.push({ text, bold, italic, color, sizePx });
          continue;
        }
        if (!(child instanceof HTMLElement) || !inlineTags.has(child.tagName) || child.tagName === 'BR') continue;
        const style = getComputedStyle(child);
        walk(child, bold || parseInt(style.fontWeight, 10) >= 600, italic || style.fontStyle === 'italic', toHex(style.color) ?? color, parseFloat(style.fontSize) || sizePx);
      }
    };
    const style = getComputedStyle(el);
    walk(el, parseInt(style.fontWeight, 10) >= 600, style.fontStyle === 'italic', toHex(style.color) ?? '000000', parseFloat(style.fontSize) || 16);
    return out;
  };

  const cellsOf = (tr: HTMLElement): Array<{ runs: RunInfo[]; shaded: boolean }> =>
    [...tr.children].map((cell) => {
      const style = getComputedStyle(cell);
      const fill = toHex(style.backgroundColor);
      const head = cell.tagName === 'TH';
      const runs = runsOf(cell as HTMLElement).map((run) => ({ ...run, bold: head || run.bold }));
      return { runs, shaded: head || (!!fill && !/^FFFFFF$/i.test(fill)) };
    });

  const tableOf = (table: HTMLElement): BlockInfo => ({
    type: 'table',
    head: [...table.querySelectorAll(':scope > thead > tr')].map((tr) => cellsOf(tr as HTMLElement).map((cell) => cell.runs)),
    rows: [...table.querySelectorAll(':scope > tbody > tr')].map((tr) => cellsOf(tr as HTMLElement)),
  });

  /** Big-number cards become one column per card: the figure on top, its label and note below. */
  const statTable = (stats: HTMLElement): BlockInfo => {
    const cards = [...stats.querySelectorAll<HTMLElement>(':scope > .stat')];
    const accent = toHex(getComputedStyle(cards[0]?.querySelector('b') ?? stats).color) ?? '1E3A8A';
    const big = (value: string): RunInfo => ({ text: value, bold: true, italic: false, color: accent, sizePx: 24 });
    const normal = (value: string, sizePx = 16): RunInfo => ({ text: value, bold: false, italic: false, color: '000000', sizePx });
    const line = (selector: string, sizePx: number) => cards.map((card) => ({ runs: [normal(textOf(card.querySelector(selector)), sizePx)], shaded: false }));
    return {
      type: 'table',
      head: [cards.map((card) => [big(textOf(card.querySelector('b') ?? card))])],
      rows: [line('span:not(small)', 16), line('small', 14)],
    };
  };

  const imageOf = (img: HTMLImageElement, caption: string): BlockInfo => ({
    type: 'image',
    src: img.src,
    width: img.naturalWidth || Math.round(img.getBoundingClientRect().width),
    height: img.naturalHeight || Math.round(img.getBoundingClientRect().height),
    caption,
  });

  // One content element → Word blocks. Anything unknown is walked into.
  const blocksOf = (el: HTMLElement, ctx: { slide: boolean }): BlockInfo[] => {
    const tag = el.tagName;
    const cls = el.classList;
    const style = getComputedStyle(el);
    if (tag === 'DIV' && cls.contains('rule')) return [];
    if (headings[tag] && textOf(el)) {
      // On a slide the page title is the top heading; column titles sit one level below.
      const level = ctx.slide ? ((tag === 'H2' ? 1 : tag === 'H1' ? 1 : 2)) : headings[tag];
      return [{ type: 'heading', level, runs: runsOf(el) }];
    }
    if (tag === 'P' || (tag === 'DIV' && cls.contains('callout'))) {
      const runs = runsOf(el);
      if (!runs.length) return [];
      const fill = toHex(style.backgroundColor);
      const align = style.textAlign === 'center' ? 'center' : style.textAlign === 'right' || style.textAlign === 'end' ? 'right' : 'left';
      return [{ type: 'paragraph', runs, indent: ctx.slide ? false : style.textIndent !== '0px' && !cls.contains('noindent') && !cls.contains('lead') && !cls.contains('caption') && !cls.contains('sub'), align, shade: cls.contains('callout') ? (fill ?? 'F3F6FB') : null, sizePx: parseFloat(style.fontSize) || 16 }];
    }
    if (tag === 'UL' || tag === 'OL') {
      const items = [...el.querySelectorAll(':scope > li')].map((li) => runsOf(li as HTMLElement)).filter((runs) => runs.length);
      return items.length ? [{ type: 'list', ordered: tag === 'OL', items }] : [];
    }
    if (tag === 'TABLE') return [tableOf(el)];
    if (tag === 'IMG') return [imageOf(el as HTMLImageElement, '')];
    if (tag === 'FIGURE') {
      const img = el.querySelector('img');
      const out: BlockInfo[] = img ? [imageOf(img, textOf(el.querySelector('figcaption') ?? el))] : [];
      const caption = el.querySelector('figcaption');
      if (caption) out.push({ type: 'paragraph', runs: runsOf(caption), indent: false, align: 'center', shade: null, sizePx: parseFloat(getComputedStyle(caption).fontSize) || 14 });
      return out;
    }
    if (cls.contains('bars')) {
      const bars = [...el.querySelectorAll(':scope > .bar')];
      return bars.length
        ? [{
            type: 'table',
            head: [[[{ text: '项目', bold: true, italic: false, color: 'FFFFFF', sizePx: 16 }]], [[{ text: '数值', bold: true, italic: false, color: 'FFFFFF', sizePx: 16 }]]],
            rows: bars.map((bar) => [
              { runs: runsOf((bar.querySelector('span') ?? bar) as HTMLElement).map((run) => ({ ...run, sizePx: 16, color: '000000' })), shaded: false },
              { runs: runsOf((bar.querySelector('b') ?? bar) as HTMLElement).map((run) => ({ ...run, sizePx: 16, color: '000000' })), shaded: false },
            ]),
          }]
        : [];
    }
    if (cls.contains('stats')) return [statTable(el)];
    if (tag === 'BLOCKQUOTE') {
      const runs = runsOf(el);
      return runs.length ? [{ type: 'paragraph', runs, indent: false, align: 'left', shade: 'F3F6FB', sizePx: parseFloat(style.fontSize) || 16 }] : [];
    }
    // Generic containers (columns, split layouts, anything a model wrapped): keep the order of what is inside.
    const out: BlockInfo[] = [];
    for (const child of el.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) {
        const text = (child.nodeValue ?? '').replace(/\s+/g, ' ');
        if (text.trim()) out.push({ type: 'paragraph', runs: [{ text, bold: false, italic: false, color: '000000', sizePx: parseFloat(style.fontSize) || 16 }], indent: false, align: 'left', shade: null, sizePx: parseFloat(style.fontSize) || 16 });
      } else if (child instanceof HTMLElement && getComputedStyle(child).display !== 'none') {
        out.push(...blocksOf(child, ctx));
      }
    }
    return out;
  };

  return [...document.querySelectorAll<HTMLElement>('section.page')].map((page) => {
    const cover = page.classList.contains('cover');
    const slide = (document.documentElement.dataset.kind ?? 'slides') === 'slides';
    let blocks: BlockInfo[] = [];
    if (cover) {
      const body = page.querySelector('.page-body') ?? page;
      const title = textOf(body.querySelector('h1') ?? body);
      const lines = [...body.querySelectorAll('.lead,.meta,.sub')].map(textOf).filter(Boolean);
      blocks = [{ type: 'cover', title, lines }];
    } else if (page.dataset.layout === 'toc') {
      blocks = [{ type: 'toc', title: textOf(page.querySelector('.toc-heading') ?? page) || '目录', entries: [...page.querySelectorAll('.toc-item')].map(textOf).filter(Boolean) }];
    } else {
      const body = page.querySelector('.page-body');
      if (body) {
        for (const child of body.children) {
          if (!(child instanceof HTMLElement)) continue;
          if (child.classList.contains('kicker') && textOf(child)) {
            blocks.push({ type: 'paragraph', runs: runsOf(child).map((run) => ({ ...run, bold: true })), indent: false, align: 'left', shade: null, sizePx: 14 });
            continue;
          }
          blocks.push(...blocksOf(child, { slide }));
        }
      }
    }
    return { layout: page.dataset.layout ?? '', cover, title: page.dataset.title ?? '', blocks };
  });
}
