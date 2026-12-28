/**
 * Render: HTML in, a ZIP of files out. Every health figure in the manifest is
 * read from the real browser layout of the very document that is exported.
 *
 * Pipeline: validate → sanitise (input is never trusted, see `document/sanitize`)
 * → (a deck asked to vary) lay its lists out differently where they read as one
 * list after another (`document/vary`, no model) → load into the shared browser
 * with every network guard on, at the size of its page, portrait or turned →
 * (documents) cut the flow into real A4 pages → per page: measure, read the
 * drawn items, capture → export the requested files and read the page box back
 * out of the PDF and the Word file → ZIP with the manifest first.
 *
 * A page that cannot be measured or captured is reported on that page and still
 * exported; nothing is dropped silently. The only whole-job failures are inputs
 * the service must refuse (invalid request, truncated or nested markup) and a
 * document longer than the page limit.
 */
import { setTimeout as sleep } from 'node:timers/promises';
import type { Page } from 'playwright-core';
import { withCsp, type BrowserManager } from '../browser/manager.js';
import { CHAR_LIMIT, DESIGN_CLASSES, DOC_HEIGHT, DOC_WIDTH, EMPTY_PAGE_CHARS, MIN_FONT_PX, SLIDE_HEIGHT, SLIDE_WIDTH, type PageKind } from '../design/constants.js';
import { themes } from '../design/themes.js';
import { sanitizeDocument } from '../document/sanitize.js';
import { varyDocument } from '../document/vary.js';
import { describeError, ServiceError, unprocessable } from '../errors.js';
import { buildDocxFromPages } from '../export/docx.js';
import { buildEditablePptx, buildImagePptx } from '../export/pptx.js';
import { buildZip, jsonBytes, type ZipEntry } from '../export/zip.js';
import { pageBlocks, type PageBlocks } from '../inpage/blocks.js';
import { extractItems, iconImages, imagesToPng, type DrawItem } from '../inpage/extract.js';
import { measurePage, type PageMeasure } from '../inpage/health.js';
import { paginateDocument, type PaginateResult } from '../inpage/paginate.js';
import { countPdfPages, pdfPageBoxes, turnedPages as pdfTurnedPages } from './pdf.js';
import { docxPageBox, officeDefect } from './filecheck.js';
import {
  DEFAULT_DPI, MAX_PAGES, pageFile, parseRenderRequest,
  type HealthIssue, type IssueCode, type Manifest, type ManifestPage, type Printed, type RenderRequest, type Severity,
} from './contract.js';
import { SERVICE_VERSION } from '../version.js';

/** Upper bound for any single browser step. The job timeout is enforced above this. */
const STEP_TIMEOUT_MS = 30_000;
/** Health issues listed per page and code; the rest are counted in a summary issue. */
const MAX_ISSUES_PER_CODE = 5;
const MAX_BLOCKED_LISTED = 20;
/**
 * What the size of a document's type may be set to, to print the document as
 * exactly a number of pages: never below FIT_MIN nor above FIT_MAX, and sought
 * to FIT_STEP. Type a reader would stumble on is not a page count's to ask.
 */
const FIT_MIN = 0.8;
const FIT_MAX = 1.25;
const FIT_STEP = 0.005;

export interface RenderOutcome {
  zip: Uint8Array;
  manifest: Manifest;
  /** Phase durations in ms, for the job log line. Includes zipping. */
  timings: Record<string, number>;
}

interface PageMeta {
  layout: string;
  title: string;
  cover: boolean;
}

// ---- in-page helpers: serialised into the page, so each must be self-contained -------------------

const imageSources = (): string[] => [...document.images].map((img) => img.src).filter((src) => src.startsWith('data:image/'));

const pendingImages = (): number => [...document.images].filter((img) => !img.complete).length;

function replaceImages(map: Record<string, string>): void {
  for (const img of document.images) {
    const png = map[img.src];
    if (png) img.src = png;
  }
}

function pageMetaInPage(): PageMeta[] {
  return [...document.querySelectorAll<HTMLElement>('section.page')].map((section) => ({
    layout: section.dataset.layout ?? '',
    title: section.dataset.title ?? '',
    cover: section.classList.contains('cover'),
  }));
}

/** Sets the size of a document's type, 1 being the size it was laid out with. */
function setTypeScale(scale: number): void {
  document.documentElement.style.setProperty('--fit', String(scale));
}

/**
 * The size of type a document prints as exactly `wanted` pages with, or null
 * where none within FIT_MIN and FIT_MAX does. `printed` is how many pages the
 * document prints with at a size; more type prints more pages, so the size is
 * sought by halving the interval, and what comes back is the largest that
 * prints no more than wanted. The caller loads the document at that size and
 * counts its pages: where a page is still short, the count jumps over the
 * wanted one between two sizes, and cannot be made. What comes back as well is
 * how many pages the document prints at the two ends of the interval.
 */
async function typeScaleFor(printed: (scale: number) => Promise<number>, wanted: number): Promise<{ scale: number | null; least: number; most: number }> {
  const least = await printed(FIT_MIN);
  const most = await printed(FIT_MAX);
  if (wanted < least || wanted > most) return { scale: null, least, most };
  let low = FIT_MIN;
  let high = FIT_MAX;
  while (high - low > FIT_STEP) {
    const middle = (low + high) / 2;
    if ((await printed(middle)) > wanted) high = middle;
    else low = middle;
  }
  return { scale: low, least, most };
}

const percent = (scale: number): number => Math.round(scale * 100);

/** Puts one page at the top of the viewport; hit tests in the health check only see the viewport. */
function scrollPageIntoView(index: number): void {
  const section = document.querySelectorAll<HTMLElement>('section.page')[index];
  if (section) window.scrollTo(0, section.getBoundingClientRect().top + window.scrollY);
}

/**
 * Waits for embedded images, from this side. Timers and animation frames
 * scheduled inside the page never fire when the page's own JavaScript is
 * disabled (measured: `setTimeout` and `requestAnimationFrame` callbacks do not
 * run), so nothing here may wait on a promise the page has to settle later.
 * Layout itself is synchronous: the first geometry query forces it.
 */
async function settle(page: Page): Promise<void> {
  const deadline = Date.now() + STEP_TIMEOUT_MS;
  for (let pending = await page.evaluate(pendingImages); pending > 0; pending = await page.evaluate(pendingImages)) {
    if (Date.now() > deadline) throw new ServiceError(503, 'IMAGES_PENDING', `${pending} embedded image(s) did not finish loading`);
    await sleep(20);
  }
}

// ---- job plumbing -------------------------------------------------------------------------------

/** What an abort means for the caller: the reason the job was given, a step that ran too long, or a plain abort. */
const abortFailure = (signal: AbortSignal, phase: string): Error => {
  if (signal.reason instanceof ServiceError) return signal.reason;
  if (signal.reason instanceof Error && signal.reason.name === 'TimeoutError') {
    return new ServiceError(503, 'STEP_TIMEOUT', `browser step "${phase}" did not finish within ${STEP_TIMEOUT_MS} ms`);
  }
  return new ServiceError(503, 'ABORTED', 'the job was aborted');
};

/**
 * Bounds one browser step by its own timeout and by the job's abort signal.
 * The page is closed by the caller, which is what actually ends an abandoned step.
 */
function bounded<T>(work: Promise<T>, signal: AbortSignal | undefined, phase: string): Promise<T> {
  const limit = AbortSignal.any([AbortSignal.timeout(STEP_TIMEOUT_MS), ...(signal ? [signal] : [])]);
  if (limit.aborted) {
    work.catch(() => undefined);
    return Promise.reject(abortFailure(limit, phase));
  }
  return new Promise<T>((resolve, reject) => {
    const onAbort = (): void => reject(abortFailure(limit, phase));
    limit.addEventListener('abort', onAbort, { once: true });
    work.then(
      (value) => {
        limit.removeEventListener('abort', onAbort);
        resolve(value);
      },
      (err: unknown) => {
        limit.removeEventListener('abort', onAbort);
        reject(err instanceof Error ? err : new Error(String(err)));
      },
    );
  });
}

/** WebP and BMP are re-encoded as PNG in the page itself: PowerPoint and Word everywhere open PNG. */
async function normaliseImages(page: Page): Promise<void> {
  const sources: string[] = await page.evaluate(imageSources);
  const odd = sources.filter((src) => !/^data:image\/(?:png|jpeg|jpg|gif);/i.test(src));
  if (!odd.length) return;
  const converted: Record<string, string> = await page.evaluate(imagesToPng, odd);
  if (!Object.keys(converted).length) return;
  await page.evaluate(replaceImages, converted);
}

const quote = (text: string): string => (text ? `"${text}"` : 'content');

function overflowDetail(item: PageMeasure['overflows'][number]): string {
  const where = item.selector ? ` (${item.selector})` : '';
  if (item.kind === 'page-edge') return `${quote(item.text)} runs ${item.by}px past the page edge${where}`;
  if (item.kind === 'clip') return `${quote(item.text)} is cut off by ${item.by}px${where}`;
  return `${quote(item.text)} spills ${item.by}px out of its box${where}`;
}

function overlapDetail(item: PageMeasure['overlaps'][number]): string {
  return item.kind === 'text-text'
    ? `"${item.aText}" overlaps "${item.bText}" by ${item.w}×${item.h}px (${item.a} / ${item.b})`
    : `"${item.aText}" is covered by a box containing "${item.bText}" by ${item.w}×${item.h}px (${item.a} / ${item.b})`;
}

/**
 * Why a deck reads as pages of text, when it does: four content pages in a row
 * with one layout, or seven content pages in ten that are plain lists. Empty
 * when the deck varies its layouts. Covers and contents pages do not count.
 */
function monotonyOf(pages: ManifestPage[]): string {
  const content = pages.filter((page) => !page.cover && page.layout !== 'toc');
  let longest = 0;
  let run = 0;
  let previous = '';
  let repeated = '';
  for (const page of content) {
    run = page.layout === previous ? run + 1 : 1;
    previous = page.layout;
    if (run > longest) {
      longest = run;
      repeated = page.layout;
    }
  }
  if (longest >= 4) return `${longest} content pages in a row are laid out the same way (${repeated}); the deck reads as one long list`;
  const listed = content.filter((page) => page.layout === 'bullets').length;
  if (content.length >= 4 && listed * 10 >= content.length * 7) return `${listed} of ${content.length} content pages are plain lists; the deck reads as one long list`;
  return '';
}

/**
 * Why the titles of a deck read as one title on every page, when they do: one
 * title on three or more content pages that carry a title, and on at least half
 * of them: the pages, and what is said of it. None when every page is titled
 * after itself. Covers and contents pages do not count. A document is never
 * judged by this: its pages are named after the chapter they fall in, and one
 * chapter runs over several pages.
 */
function alikeTitlesOf(pages: ManifestPage[]): { pages: number[]; detail: string } | null {
  const titled = pages.filter((page) => !page.cover && page.layout !== 'toc' && page.title.trim());
  if (titled.length < 3) return null;
  const groups = new Map<string, ManifestPage[]>();
  for (const page of titled) {
    const key = page.title.trim().replace(/\s+/g, ' ').toLowerCase();
    groups.set(key, [...(groups.get(key) ?? []), page]);
  }
  const alike = [...groups.values()].sort((a, b) => b.length - a.length)[0] ?? [];
  if (alike.length < 3 || alike.length * 2 < titled.length) return null;
  const numbers = alike.map((page) => page.index);
  return {
    pages: numbers,
    detail: `${alike.length} of ${titled.length} titled content pages carry the same title "${alike[0]?.title.trim()}": pages ${numbers.join(', ')}; a page is titled after what it alone says`,
  };
}

// ---- the renderer --------------------------------------------------------------------------------

export class Renderer {
  constructor(private readonly browser: BrowserManager) {}

  async render(request: RenderRequest, options: { signal?: AbortSignal } = {}): Promise<RenderOutcome> {
    const input = parseRenderRequest(request);
    const signal = options.signal;
    if (signal?.aborted) throw abortFailure(signal, 'render');

    const started = performance.now();
    const timings: Record<string, number> = {};
    const issues: HealthIssue[] = [];
    const addIssue = (page: number, code: IssueCode, severity: Severity, detail: string, pages?: number[]): void => {
      issues.push({ page, code, severity, detail, ...(pages ? { pages } : {}) });
    };
    /** Runs one browser step under the abort signal and adds its duration to the phase total. */
    const run = async <T>(phase: string, work: () => Promise<T>): Promise<T> => {
      const at = performance.now();
      try {
        return await bounded(work(), signal, phase);
      } finally {
        timings[phase] = Math.round((timings[phase] ?? 0) + performance.now() - at);
      }
    };

    const sanitized = sanitizeDocument(input.html);
    timings.sanitize = Math.round(performance.now() - started);
    const kind: PageKind = sanitized.spec.kind;
    if (sanitized.pages > MAX_PAGES) {
      throw unprocessable('TOO_MANY_PAGES', `the document has ${sanitized.pages} pages; this service renders at most ${MAX_PAGES} in one job`, { pages: sanitized.pages, max: MAX_PAGES });
    }

    // A deck asked to vary its layouts is laid out differently where it reads as one list after another and a page's own points allow another layout. Nothing else on it changes, and what was done is in the manifest.
    const variedAt = performance.now();
    const varied = input.vary && kind === 'slides' ? varyDocument(sanitized.spec) : null;
    if (varied) timings.vary = Math.round(performance.now() - variedAt);
    const html = varied?.html ?? sanitized.html;
    // A document turns its pages where the document says so: the browser is opened at that size, and every page is measured in it.
    const turned = kind === 'document' && sanitized.spec.orientation === 'landscape';
    const pageSize =
      kind === 'slides' ? { width: SLIDE_WIDTH, height: SLIDE_HEIGHT }
      : turned ? { width: DOC_HEIGHT, height: DOC_WIDTH }
      : { width: DOC_WIDTH, height: DOC_HEIGHT };
    const charLimit = CHAR_LIMIT[kind];
    const minFontPx = MIN_FONT_PX[kind];
    const needsDocx = input.formats.includes('docx');
    const needsItems = input.formats.includes('pptx');
    const needsShots = input.screenshot || input.formats.includes('pptx-images');
    // An unpaginated document is one tall flow; the service cuts it into real pages.
    const needsPagination = kind === 'document' && !sanitized.spec.paginated;

    const opened = await run('browser_open', () => this.browser.openPage({ viewport: pageSize, deviceScaleFactor: input.dpi / DEFAULT_DPI }));
    const { page, close } = opened;
    try {
      // The document is loaded as it was sanitised, at the size of type `scale`, cut into pages where the service cuts, and its pages are read. Word needs whole lists and tables, so its structure is read before pagination cuts them.
      const load = async (scale: number, readBlocks: boolean): Promise<{ wordPages: PageBlocks[] | null; pagination: PaginateResult | null; meta: PageMeta[] }> => {
        await run('load', async () => {
          page.setDefaultTimeout(STEP_TIMEOUT_MS);
          await page.setContent(withCsp(html), { waitUntil: 'load', timeout: STEP_TIMEOUT_MS });
          if (scale !== 1) await page.evaluate(setTypeScale, scale);
          await settle(page);
          await normaliseImages(page);
        });
        const wordPages = readBlocks ? await run('blocks', () => page.evaluate(pageBlocks)) : null;
        const pagination = needsPagination ? await run('paginate', () => page.evaluate(paginateDocument)) : null;
        const meta = await run('meta', () => page.evaluate(pageMetaInPage));
        return { wordPages, pagination, meta };
      };
      let laid = await load(1, needsDocx);
      // A document asked to print as exactly a number of pages has the size of its type set to what makes that count, within FIT_MIN and FIT_MAX. A count that cannot be made is said, and the document prints as it came: it is never passed off as that count.
      const wanted = input.fitPages;
      let scale = 1;
      let made = wanted === null || laid.meta.length === wanted;
      if (wanted !== null && !made && needsPagination) {
        const sought = await typeScaleFor(async (at) => (await load(at, false)).meta.length, wanted);
        // The page in the browser is left at the last size that was tried: the document is loaded again at the size it is to be printed with.
        laid = await load(sought.scale ?? 1, needsDocx);
        made = laid.meta.length === wanted;
        if (made) {
          scale = sought.scale ?? 1;
          addIssue(0, 'PAGE_FIT', 'info', `type set to ${percent(scale)}% so that the document prints as exactly ${wanted} pages`);
        } else {
          if (sought.scale !== null) laid = await load(1, needsDocx);
          addIssue(0, 'PAGE_COUNT', 'warning', `cannot be printed as exactly ${wanted} pages: between ${percent(FIT_MIN)}% and ${percent(FIT_MAX)}% type size it prints ${sought.least} to ${sought.most} pages, and ${laid.meta.length} as it came`);
        }
      } else if (wanted !== null && !made) {
        // Its pages are the document's own, not this service's to cut.
        addIssue(0, 'PAGE_COUNT', 'warning', `cannot be printed as exactly ${wanted} pages: it has ${laid.meta.length}`);
      }
      const fit: Manifest['fit'] = wanted === null ? undefined : { pages: wanted, scale, fitted: made };
      const { wordPages, pagination, meta } = laid;
      if (!meta.length) throw unprocessable('NO_PAGES', 'the document has no pages');
      // Smaller type fits more on a page: a page is dense by what it holds at the size its type is, so the limit of characters is read at that size too.
      const charLimitAt = Math.round(charLimit / (scale * scale));
      if (meta.length > MAX_PAGES) {
        throw unprocessable('TOO_MANY_PAGES', `the document has ${meta.length} pages after pagination; this service renders at most ${MAX_PAGES} in one job`, { pages: meta.length, max: MAX_PAGES });
      }

      const manifestPages: ManifestPage[] = [];
      const items: DrawItem[][] = [];
      const shots: Uint8Array[] = [];
      const sections = page.locator('section.page');
      for (let i = 0; i < meta.length; i++) {
        const number = i + 1;
        const info: PageMeta = meta[i] ?? { layout: '', title: '', cover: false };
        const entry: ManifestPage = {
          index: number, layout: info.layout, title: info.title, cover: info.cover, file: null,
          width: pageSize.width, height: pageSize.height, chars: 0, density: 0,
          overflows: [], overlaps: [], has: { image: false, table: false, chart: false, cards: false },
          empty: false, raw_json: false, error: null,
        };
        // A per-page failure is recorded and the job goes on; an aborted job stops here.
        const fail = (code: IssueCode, err: unknown): void => {
          if (signal?.aborted) throw abortFailure(signal, 'render');
          const reason = describeError(err);
          entry.error = entry.error ? `${entry.error}; ${reason}` : reason;
          addIssue(number, code, 'error', reason);
        };

        try {
          const measure = await run('measure', async () => {
            await page.evaluate(scrollPageIntoView, i);
            return page.evaluate(measurePage, { index: i, minFontPx, classes: [...DESIGN_CLASSES] });
          });
          entry.width = measure.width || pageSize.width;
          entry.height = measure.height || pageSize.height;
          entry.chars = measure.chars;
          entry.density = Math.round((measure.chars / charLimitAt) * 100) / 100;
          entry.overflows = measure.overflows;
          entry.overlaps = measure.overlaps;
          entry.has = measure.has;
          entry.empty = measure.empty;
          entry.raw_json = measure.rawJson !== null;

          const listIssues = <L>(code: IssueCode, list: L[], detail: (item: L) => string): void => {
            list.slice(0, MAX_ISSUES_PER_CODE).forEach((item) => addIssue(number, code, 'error', detail(item)));
            if (list.length > MAX_ISSUES_PER_CODE) addIssue(number, code, 'error', `and ${list.length - MAX_ISSUES_PER_CODE} more on this page`);
          };
          listIssues('OVERFLOW', measure.overflows, overflowDetail);
          listIssues('OVERLAP', measure.overlaps, overlapDetail);
          if (measure.chars > charLimitAt) addIssue(number, 'TOO_DENSE', 'warning', `${measure.chars} visible characters, more than the limit of ${charLimitAt}`);
          if (measure.empty) addIssue(number, 'EMPTY_PAGE', 'error', `fewer than ${EMPTY_PAGE_CHARS} visible characters and no image, table, chart or card`);
          if (measure.rawJson !== null) addIssue(number, 'RAW_JSON', 'error', `a text slot shows a raw object instead of text: ${measure.rawJson}`);
          if (measure.smallestFontPx !== null && measure.smallestFontPx < minFontPx) addIssue(number, 'TINY_TEXT', 'warning', `text as small as ${measure.smallestFontPx}px; the minimum is ${minFontPx}px`);
          if (measure.textOnly) addIssue(number, 'TEXT_ONLY', 'info', 'text only: no image, table, chart or card on this page');
        } catch (err) {
          fail('PAGE_FAILED', err);
        }

        // Every array stays aligned with the pages: a failed page keeps its place with empty content.
        items.push([]);
        if (needsItems) {
          try {
            const drawn = await run('extract', () => page.evaluate(extractItems, i));
            const icons = await run('extract', () => page.evaluate(iconImages, i));
            items[i] = [...drawn, ...icons];
          } catch (err) {
            fail('PAGE_FAILED', err);
          }
        }
        if (needsShots) {
          try {
            const shot = await run('screenshot', () => sections.nth(i).screenshot({ type: 'png', timeout: STEP_TIMEOUT_MS }));
            shots.push(new Uint8Array(shot));
          } catch (err) {
            shots.push(new Uint8Array(0));
            fail('CAPTURE_FAILED', err);
          }
        }
        manifestPages.push(entry);
      }

      // ---- document-level findings ------------------------------------------------------------
      if (sanitized.removed.length) {
        const count = sanitized.removed.reduce((sum, item) => sum + item.count, 0);
        addIssue(0, 'SANITIZER_REMOVED', 'warning', `${count} element(s) removed while sanitising; see "removed"`);
      }
      if (sanitized.repaired.length) {
        const count = sanitized.repaired.reduce((sum, item) => sum + item.count, 0);
        addIssue(0, 'SANITIZER_REPAIRED', 'info', `${count} repair(s) to unbalanced markup; see "repaired"`);
      }
      if (pagination) {
        for (const number of pagination.forced) addIssue(number, 'PAGE_TOO_TALL', 'error', 'a single block is taller than a page; it is placed whole and will be cut off');
        if (pagination.gaveUp) addIssue(0, 'UNPLACED_CONTENT', 'error', 'pagination gave up; content after the last placed block is missing from the output');
        else if (!pagination.forced.length) addIssue(0, 'PAGINATED', 'info', `the service split the document into ${meta.length} pages`);
      }
      // Overflow, overlap and density say whether a deck is laid out correctly, not whether it is
      // pleasant to look at. What can be read off the layouts without judging taste is variety:
      // a deck that is one list after another looks like pages of text however clean each page is.
      if (kind === 'slides') {
        const monotony = monotonyOf(manifestPages);
        if (monotony) addIssue(0, 'MONOTONOUS', 'info', monotony);
        // The same heading on page after page is read off the titles as they are, as the layouts are: the pages it is on are named with it.
        const alike = alikeTitlesOf(manifestPages);
        if (alike) addIssue(0, 'SAME_TITLE', 'info', alike.detail, alike.pages);
      }
      const blocked = opened.blocked;
      if (blocked.length) addIssue(0, 'NETWORK_BLOCKED', 'warning', `${blocked.length} request(s) were refused by the browser; the first: ${blocked[0] ?? ''}`);

      // ---- files --------------------------------------------------------------------------------
      const entries: ZipEntry[] = [];
      const files: Manifest['files'] = [];
      const addFile = (format: string, path: string, data: Uint8Array, pages?: number): void => {
        entries.push({ path, data });
        files.push({ format, path, bytes: data.byteLength, ...(pages === undefined ? {} : { pages }) });
      };
      const title = sanitized.spec.title || 'Document';
      if (input.screenshot) {
        manifestPages.forEach((entry, i) => {
          const shot = shots[i];
          if (shot?.length) {
            addFile('png', pageFile(entry.index), shot);
            entry.file = pageFile(entry.index);
          }
        });
      }
      // Every file is checked after it is built, from the outside: what leaves here is what a user opens.
      // The page-shaped files are read back once they are built: the box of their pages is measured in the file, not taken from what was asked for.
      const readback: Printed[] = [];
      if (needsItems) {
        const pptx = await run('export_pptx', () => buildEditablePptx(items, kind, title, turned));
        const defect = officeDefect('pptx', pptx, meta.length);
        if (defect) addIssue(0, 'FILE_INVALID', 'error', defect);
        addFile('pptx', 'document.pptx', pptx, defect ? undefined : meta.length);
      }
      if (input.formats.includes('pptx-images')) {
        const pictures = await run('export_pptx_images', () => buildImagePptx(shots, kind, title, turned));
        const defect = officeDefect('pptx', pictures, meta.length);
        if (defect) addIssue(0, 'FILE_INVALID', 'error', defect);
        addFile('pptx-images', 'document-images.pptx', pictures, defect ? undefined : meta.length);
      }
      if (wordPages) {
        const docx = await run('export_docx', () => buildDocxFromPages(wordPages, { title, kind, accent: sanitized.spec.brand?.primary ?? themes[sanitized.spec.theme].vars.accent ?? '#1e3a8a', landscape: turned }));
        const defect = officeDefect('docx', docx);
        if (defect) addIssue(0, 'FILE_INVALID', 'error', defect);
        const box = defect ? null : docxPageBox(docx);
        if (box) readback.push({ format: 'docx', width: box.width, height: box.height });
        addFile('docx', 'document.docx', docx);
      }
      if (input.formats.includes('pdf')) {
        const pdf = new Uint8Array(await run('export_pdf', () => page.pdf({ preferCSSPageSize: true, printBackground: true })));
        const pages = countPdfPages(pdf);
        if (pages !== meta.length) {
          addIssue(0, 'PDF_PAGE_COUNT', 'error', `the printed PDF has ${pages} pages for ${meta.length} laid-out pages`);
        }
        const boxes = pdfPageBoxes(pdf);
        if (boxes.length === meta.length) {
          // The paper that comes out: a page printed the other way round from the pages that were laid out is not the document that was measured.
          const turnedPages = pdfTurnedPages(boxes, pageSize);
          if (turnedPages.length) {
            const first = boxes[(turnedPages[0] ?? 1) - 1];
            addIssue(0, 'PDF_PAGE_SIZE', 'error', `${turnedPages.length} of ${pages} printed pages are turned the other way from the ${meta.length} laid-out pages: page ${turnedPages[0]} prints ${first?.width}×${first?.height} pt where the laid-out pages are ${pageSize.width}×${pageSize.height} px`);
          }
          const first = boxes[0];
          if (first) readback.push({ format: 'pdf', pages, width: Math.round(((first.width * 4) / 3) * 100) / 100, height: Math.round(((first.height * 4) / 3) * 100) / 100 });
        }
        addFile('pdf', 'document.pdf', pdf, pages);
      }

      timings.total = Math.round(performance.now() - started);
      // The page box is the one the browser measured on the first page, rounded to whole pixels.
      const measured = manifestPages.find((page) => page.width > 0 && page.height > 0);
      const manifest: Manifest = {
        kind,
        page_size: measured ? { width: Math.round(measured.width), height: Math.round(measured.height) } : { width: pageSize.width, height: pageSize.height },
        pages: manifestPages,
        health: { ok: !issues.some((issue) => issue.severity === 'error'), issues },
        files,
        ...(varied ? { relaid: varied.relaid } : {}),
        ...(readback.length ? { printed: readback } : {}),
        removed: sanitized.removed,
        repaired: sanitized.repaired,
        blocked: blocked.slice(0, MAX_BLOCKED_LISTED),
        ...(fit === undefined ? {} : { fit }),
        thresholds: { char_limit: charLimitAt, min_font_px: minFontPx, empty_page_chars: EMPTY_PAGE_CHARS },
        timings_ms: timings,
        service_version: SERVICE_VERSION,
      };
      entries.unshift({ path: 'manifest.json', data: jsonBytes(manifest) });
      const zip = await run('zip', () => Promise.resolve(buildZip(entries)));
      return { zip, manifest, timings };
    } finally {
      await close();
    }
  }
}
