/**
 * Real pagination for documents, done by the browser that will also print them.
 *
 * The compose output is a flow: a cover, a table of contents and one section per
 * chapter, each as tall as its content. This function cuts the flow into A4
 * pages: it fills a real page element until it overflows, then moves the last
 * block to the next page. Lists and tables are split between items and rows
 * (the table header is repeated, list numbering continues), paragraphs and
 * figures stay whole, a table's caption stays with a row of its table, and a
 * heading never ends a page. Finally the page numbers in the table of contents
 * are filled in from where each heading landed.
 *
 * Runs inside the page that has the unpaginated document loaded; must stay self-contained.
 */

export interface PaginatedPage {
  /** 1-based page number. */
  index: number;
  layout: 'cover' | 'toc' | 'flow';
  title: string;
  cover: boolean;
  /** Top-level blocks placed on this page. */
  blocks: number;
}

export interface PaginateResult {
  /** The whole document, `<html>` … `</html>`, with real pages. */
  html: string;
  pages: PaginatedPage[];
  /** Where each referenced heading ended up. */
  toc: Array<{ ref: string; page: number }>;
  /** Pages that had to take a single block taller than a page; the health check reports them. */
  forced: number[];
  /** True when the safety limit on passes was hit; the remaining content is then left unplaced. */
  gaveUp: boolean;
}

interface WorkingPage {
  section: HTMLElement;
  body: HTMLElement;
  layout: 'toc' | 'flow';
  title: string;
}

export function paginateDocument(): PaginateResult {
  const text = (element: Element | null | undefined): string => (element?.textContent ?? '').replace(/\s+/g, ' ').trim();
  const root = document.documentElement;
  const source = [...document.querySelectorAll<HTMLElement>('body section.page')];
  const result: PaginateResult = { html: '', pages: [], toc: [], forced: [], gaveUp: false };
  if (!source.length) {
    result.html = `<!doctype html>\n${root.outerHTML}`;
    return result;
  }
  root.dataset.paginated = 'true';
  const coverElement = source.find((section) => section.dataset.layout === 'cover');
  const deckTitle = (document.title || text(coverElement?.querySelector('h1') ?? coverElement)).slice(0, 200);
  const body = document.body;
  while (body.firstChild) body.removeChild(body.firstChild);
  const out = document.createElement('div');
  body.appendChild(out);

  const newPage = (layout: 'toc' | 'flow', title: string): WorkingPage => {
    const section = document.createElement('section');
    section.className = 'page';
    section.dataset.page = '';
    section.dataset.layout = layout;
    section.dataset.title = title;
    const head = document.createElement('header');
    head.className = 'page-head';
    if (deckTitle) {
      const span = document.createElement('span');
      span.className = 'page-head-title';
      span.textContent = deckTitle;
      head.appendChild(span);
    }
    const pageBody = document.createElement('div');
    pageBody.className = 'page-body';
    const foot = document.createElement('footer');
    foot.className = 'page-foot';
    const num = document.createElement('span');
    num.className = 'page-num';
    foot.appendChild(num);
    section.append(head, pageBody, foot);
    out.appendChild(section);
    return { section, body: pageBody, layout, title };
  };

  const recordPage = (page: { layout: 'cover' | 'toc' | 'flow'; title: string; cover: boolean; blocks: number }): void => {
    result.pages.push({ index: result.pages.length + 1, ...page });
  };

  // Covers are already pages: they go first, untouched.
  for (const section of source.filter((candidate) => candidate.dataset.layout === 'cover')) {
    out.appendChild(section);
    recordPage({ layout: 'cover', title: section.dataset.title ?? '', cover: true, blocks: 1 });
  }

  const rowsOf = (table: HTMLElement): HTMLElement[] => {
    const bodies = [...(table as HTMLTableElement).tBodies];
    return bodies.length ? bodies.flatMap((tbody) => [...tbody.rows]) : ([...table.children].filter((child) => child.tagName === 'TR') as HTMLElement[]);
  };
  const childrenOf = (node: HTMLElement): HTMLElement[] => (node.tagName === 'TABLE' ? rowsOf(node) : ([...node.children] as HTMLElement[]));
  const isListOrTable = (node: HTMLElement): boolean => /^(UL|OL|TABLE)$/.test(node.tagName);
  const isHeading = (node: Element | null): node is HTMLElement => !!node && /^H[1-6]$/.test(node.tagName);

  interface Unit {
    node: HTMLElement;
    splittable: boolean;
    layout: 'toc' | 'flow';
    title: string;
    /** Start a fresh page before this block (after the contents, at a section break). */
    breakBefore: boolean;
    /** The caption that follows a table: it never goes to a page without a row of that table. */
    caption: boolean;
  }

  const isTableCaption = (element: HTMLElement, before: HTMLElement | null): boolean => element.tagName === 'P' && element.classList.contains('caption') && before?.tagName === 'TABLE';

  const units: Unit[] = [];
  let previousLayout = '';
  for (const section of source.filter((candidate) => candidate.dataset.layout !== 'cover')) {
    const layout: 'toc' | 'flow' = section.dataset.layout === 'toc' ? 'toc' : 'flow';
    const title = section.dataset.title ?? '';
    const breakBefore = layout !== previousLayout;
    previousLayout = layout;
    const pageBody = section.querySelector<HTMLElement>('.page-body') ?? section;
    let first = true;
    let before: HTMLElement | null = null;
    for (const node of [...pageBody.childNodes]) {
      let element: HTMLElement | null = null;
      if (node.nodeType === Node.TEXT_NODE) {
        if (!/\S/.test(node.nodeValue ?? '')) continue;
        element = document.createElement('p');
        element.textContent = node.nodeValue ?? '';
      } else if (node instanceof HTMLElement) {
        element = node;
      }
      if (!element) continue;
      units.push({ node: element, splittable: isListOrTable(element) && childrenOf(element).length > 1, layout, title, breakBefore: breakBefore && first, caption: isTableCaption(element, before) });
      before = element;
      first = false;
    }
  }

  // A page body grows to its content and the footer is pushed to the bottom of the page box, which clips what does not fit. Overflow is read off the footer's own bottom edge, in fractions of a pixel: `scrollHeight` is rounded to whole pixels, and a page that overflows by a pixel and a half reads as overflowing by one, which the health check, reading edges as fractions, still reports as text past the page.
  const overflowing = (page: WorkingPage): boolean => {
    const foot = page.section.lastElementChild;
    return !!foot && foot.getBoundingClientRect().bottom > page.section.getBoundingClientRect().bottom + 0.5;
  };

  /**
   * Appends a copy of the node holding as many of its children (rows, items) as
   * fit on the page and returns how many were placed; the rest stay in the node.
   */
  const splitInto = (page: WorkingPage, node: HTMLElement): number => {
    const pageBody = page.body;
    const partial = node.cloneNode(false) as HTMLElement;
    const kids = childrenOf(node);
    let target: HTMLElement = partial;
    if (node.tagName === 'TABLE') {
      for (const child of [...node.children]) {
        if (child.tagName !== 'TBODY' && child.tagName !== 'TR') partial.appendChild(child.cloneNode(true));
      }
      target = document.createElement('tbody');
      partial.appendChild(target);
    }
    pageBody.appendChild(partial);
    const fill = (count: number): void => {
      while (target.firstChild) target.removeChild(target.firstChild);
      for (const kid of kids.slice(0, count)) target.appendChild(kid.cloneNode(true));
    };
    let best = 0;
    fill(kids.length);
    if (!overflowing(page)) {
      best = kids.length;
    } else {
      let low = 0;
      let high = kids.length - 1;
      while (low <= high) {
        const mid = (low + high) >> 1;
        fill(mid);
        if (overflowing(page)) high = mid - 1;
        else {
          best = mid;
          low = mid + 1;
        }
      }
    }
    if (best === 0 && pageBody.childElementCount === 1) {
      // Not even one row or item fits an empty page: it goes in anyway and the page is reported.
      best = 1;
      result.forced.push(result.pages.length + 1);
    }
    fill(best);
    for (const kid of kids.slice(0, best)) kid.remove();
    if (node.tagName === 'OL') node.setAttribute('start', String((parseInt(node.getAttribute('start') ?? '', 10) || 1) + best));
    return best;
  };

  let current: WorkingPage | null = null;
  let index = 0;
  let passes = 0;
  const passLimit = units.length * 20 + 500;

  /** Closes the current page; trailing headings move to the next page so none ends a page. */
  const close = (page: WorkingPage): void => {
    while (index < units.length) {
      const last = page.body.lastElementChild;
      if (!isHeading(last)) break;
      last.remove();
      units.splice(index, 0, { node: last, splittable: false, layout: page.layout, title: page.title, breakBefore: false, caption: false });
    }
    recordPage({ layout: page.layout, title: page.title, cover: false, blocks: page.body.childElementCount });
    current = null;
  };

  /**
   * The caption does not fit under its table on this page. Rows leave the table
   * until it does, and a continuation holding them is queued in front of the
   * caption, so the caption always follows a row of its table. Returns false
   * when the page does not end with a table.
   */
  const carryRowsFor = (page: WorkingPage, caption: Unit): boolean => {
    const table = page.body.lastElementChild as HTMLTableElement | null;
    if (!table || table.tagName !== 'TABLE') return false;
    const lastBody = table.tBodies.item(table.tBodies.length - 1);
    const rows = lastBody ? [...lastBody.rows] : [];
    const follow = (node: HTMLElement, splittable: boolean): void => {
      units.splice(index, 0, { node, splittable, layout: caption.layout, title: caption.title, breakBefore: false, caption: false });
    };
    if (rows.length < 2) {
      // One row, or the last row of a table that began on an earlier page: it travels with its caption.
      table.remove();
      follow(table, false);
      return true;
    }
    page.body.appendChild(caption.node);
    let moved = 0;
    while (overflowing(page) && moved < rows.length - 1) {
      moved += 1;
      rows[rows.length - moved]?.remove();
    }
    caption.node.remove();
    const continuation = table.cloneNode(false) as HTMLTableElement;
    for (const child of [...table.children]) {
      if (child.tagName !== 'TBODY' && child.tagName !== 'TR') continuation.appendChild(child.cloneNode(true));
    }
    const body = document.createElement('tbody');
    for (const row of rows.slice(rows.length - moved)) body.appendChild(row);
    continuation.appendChild(body);
    follow(continuation, moved > 1);
    return true;
  };

  while (index < units.length) {
    if (++passes > passLimit) {
      result.gaveUp = true;
      break;
    }
    const unit = units[index]!;
    if (!current) current = newPage(unit.layout, unit.title);
    else if (unit.breakBefore) {
      close(current);
      current = newPage(unit.layout, unit.title);
    }
    const page = current;
    const wasEmpty = page.body.childElementCount === 0;
    page.body.appendChild(unit.node);
    if (!overflowing(page)) {
      index += 1;
      continue;
    }
    unit.node.remove();

    if (unit.caption && carryRowsFor(page, unit)) {
      close(page);
      continue;
    }

    if (unit.splittable) {
      const placed = splitInto(page, unit.node);
      if (placed > 0) {
        // The page is filled up to the split; what is left of the list or table opens the next one.
        close(page);
        if (childrenOf(unit.node).length === 0) index += 1;
        continue;
      }
      const partial = page.body.lastElementChild as HTMLElement | null;
      if (partial && isListOrTable(partial) && partial.childElementCount === 0) partial.remove();
    }
    if (!wasEmpty) {
      // The block belongs on the next page.
      close(page);
      continue;
    }
    // A single block taller than a whole page: place it and let the health check report the page.
    page.body.appendChild(unit.node);
    result.forced.push(result.pages.length + 1);
    close(page);
    index += 1;
  }
  if (current) close(current);

  // Number the pages, then tell the contents where every referenced heading ended up.
  const pages = [...out.querySelectorAll<HTMLElement>('section.page')];
  pages.forEach((section, i) => {
    section.dataset.page = String(i + 1);
    const num = section.querySelector('.page-num');
    if (num) num.textContent = `第 ${i + 1} 页 · 共 ${pages.length} 页`;
  });
  for (const item of [...out.querySelectorAll<HTMLElement>('[data-toc-ref]')]) {
    const ref = item.dataset.tocRef ?? '';
    const section = document.getElementById(ref)?.closest<HTMLElement>('section.page');
    const slot = item.querySelector('.toc-page');
    if (section && slot) {
      slot.textContent = section.dataset.page ?? '';
      result.toc.push({ ref, page: Number(section.dataset.page) || 0 });
    }
  }
  result.html = `<!doctype html>\n${root.outerHTML}`;
  return result;
}
