/**
 * PowerPoint export, written by this service (no HTML-to-PPTX library).
 *
 * Editable deck: the browser's computed layout is carried into native objects —
 * every painted box becomes a shape, every text node a text box with its runs,
 * every image an embedded picture. Three details decide whether the result looks
 * like the web page in a real Office (each was a defect in the first attempt):
 *   - a text box is the element's content box (inside padding), not its outer box;
 *   - borders are drawn side by side, so a one-sided accent bar stays one-sided;
 *   - multi-line text gets an exact line pitch in points, single-line text gets a
 *     wide box that never wraps.
 *
 * Image deck: one full-bleed picture per page, identical to the preview.
 *
 * The slide size follows the page kind: 16:9 for slides, A4 portrait for
 * documents, A4 landscape where the document's pages were turned, so a page is
 * never stretched or letterboxed.
 */
import { DOC_HEIGHT, DOC_WIDTH, SLIDE_HEIGHT, SLIDE_WIDTH, type PageKind } from '../design/constants.js';
import { parseDataImage } from '../document/images.js';
import type { DrawItem, TextItem } from '../inpage/extract.js';
import { createDeck, type Deck, type DeckRun, type DeckSlide, type ShapeOptions } from './pptxlib.js';

/** CSS px → inches, the unit PowerPoint files are written in. */
const PX = 1 / 96;
/** Extra width given to a single-line text box so font differences cannot force a wrap. */
const SINGLE_LINE_SLACK_IN = 0.6;

const DECK_SIZE: Record<PageKind, { layout: string; width: number; height: number }> = {
  slides: { layout: 'DOCSVC_WIDE_16_9', width: SLIDE_WIDTH * PX, height: SLIDE_HEIGHT * PX },
  document: { layout: 'DOCSVC_A4_PORTRAIT', width: DOC_WIDTH * PX, height: DOC_HEIGHT * PX },
};

/**
 * Font family names in the container are not installed on the machines that open
 * the file. CJK families are mapped onto the one every Chinese Windows and WPS has.
 */
function portableFont(family: string): string {
  if (/serif|song|sun|宋/i.test(family)) return 'SimSun';
  if (/mono|consolas|courier/i.test(family)) return family;
  return 'Microsoft YaHei';
}

const toPoints = (px: number): number => Math.max(6, Math.round(px * 0.75 * 10) / 10);

function addShape(slide: DeckSlide, item: Extract<DrawItem, { type: 'shape' }>): void {
  const box = { x: item.x * PX, y: item.y * PX, w: item.w * PX, h: item.h * PX };
  const round = item.ellipse || (item.radius ?? 0) >= Math.min(item.w, item.h) / 2 - 0.5;
  const soft = !round && item.radius > 2 && Math.min(item.w, item.h) > 8;
  const options: ShapeOptions = { ...box, fill: { color: item.fill }, line: { type: 'none' } };
  if (item.arrow) slide.addShape('rightArrow', options);
  else if (round) slide.addShape('ellipse', options);
  else if (soft) slide.addShape('roundRect', { ...options, rectRadius: (item.radius ?? 0) * PX });
  else slide.addShape('rect', options);
}

function addText(slide: DeckSlide, item: TextItem, deckWidthIn: number): void {
  const base = item.runs.find((run) => !run.br);
  if (!base) return;
  const fontFace = portableFont(base.fontFamily);
  const fontSize = toPoints(base.fontSizePx);
  // A forced break ends the run before it: the library then starts a new paragraph,
  // which is what a browser line break is in PowerPoint. An empty run marked as a
  // break would not do — it is written as a stray paragraph-properties element.
  const text: DeckRun[] = [];
  for (const run of item.runs) {
    if (run.br) {
      const previous = text.at(-1);
      if (previous) previous.options = { ...previous.options, breakLine: true };
      else text.push({ text: '', options: { breakLine: true } });
      continue;
    }
    text.push({
      text: run.text ?? '',
      options: {
        bold: run.bold,
        italic: run.italic,
        underline: run.underline ? { style: 'sng' } : undefined,
        strike: run.strike || undefined,
        color: run.color,
        fontSize: toPoints(run.fontSizePx),
        fontFace: portableFont(run.fontFamily),
        ...(run.spacingPx && run.spacingPx > 0.1 ? { charSpacing: Math.round(run.spacingPx * 75) / 100 } : {}),
      },
    });
  }
  const align = item.align === 'center' ? 'center' : item.align === 'right' || item.align === 'end' ? 'right' : 'left';
  const single = item.lines <= 1;
  let x = item.x * PX;
  const width = item.w * PX;
  if (single && align === 'center') x -= SINGLE_LINE_SLACK_IN / 2;
  if (single && align === 'right') x -= SINGLE_LINE_SLACK_IN;
  // The widened box must still end inside the slide.
  const w = single ? Math.min(width + SINGLE_LINE_SLACK_IN, deckWidthIn - Math.max(0, x)) : width + 0.03;
  slide.addText(text, {
    x: Math.max(0, x),
    y: item.y * PX,
    w,
    h: item.h * PX,
    margin: 0,
    valign: 'top',
    align,
    fontFace,
    fontSize,
    color: base.color,
    fit: 'none',
    wrap: !single,
    // PowerPoint lays the lines out where the browser did only with an exact pitch;
    // a "multiple" is read differently by every renderer and wrapped text then
    // collides with what sits below it.
    ...(single ? {} : { lineSpacing: toPoints(base.fontSizePx * (item.lineHeightMultiple || 1.2)) }),
  });
}

function addImage(slide: DeckSlide, item: Extract<DrawItem, { type: 'image' }>): void {
  const image = parseDataImage(item.src);
  if (!image || (image.extension !== 'png' && image.extension !== 'jpg' && image.extension !== 'gif')) return;
  slide.addImage({ data: `image/${image.extension};base64,${image.base64}`, x: item.x * PX, y: item.y * PX, w: item.w * PX, h: item.h * PX });
}

/** The size of the slides of a file: a deck's own, or the document's page turned where it was turned. */
function deckSize(kind: PageKind, landscape: boolean): { layout: string; width: number; height: number } {
  if (kind === 'document' && landscape) return { layout: 'DOCSVC_A4_LANDSCAPE', width: DOC_HEIGHT * PX, height: DOC_WIDTH * PX };
  return DECK_SIZE[kind];
}

/** Deck geometry shared by both exporters. */
function newDeck(kind: PageKind, title: string, landscape: boolean): Deck {
  const size = deckSize(kind, landscape);
  const deck = createDeck();
  deck.defineLayout({ name: size.layout, width: size.width, height: size.height });
  deck.layout = size.layout;
  deck.theme = { headFontFace: 'Microsoft YaHei', bodyFontFace: 'Microsoft YaHei' };
  deck.title = title;
  deck.subject = '';
  deck.company = 'document-service';
  return deck;
}

/** One slide per page, built from the layout items the browser reported. An empty page still gets its slide. `landscape` is a document's page turned. */
export async function buildEditablePptx(pages: DrawItem[][], kind: PageKind, title: string, landscape = false): Promise<Uint8Array> {
  const deck = newDeck(kind, title, landscape);
  const width = deckSize(kind, landscape).width;
  for (const items of pages) {
    const slide = deck.addSlide();
    // Shapes and text in document order, images on top.
    for (const item of items) {
      if (item.type === 'shape') addShape(slide, item);
      else if (item.type === 'text') addText(slide, item, width);
    }
    for (const item of items) if (item.type === 'image') addImage(slide, item);
  }
  return toBytes(await deck.write({ outputType: 'nodebuffer' }));
}

/** One full-bleed picture per page: identical to the preview, not editable. A page whose screenshot failed keeps an empty slide. */
export async function buildImagePptx(shots: Uint8Array[], kind: PageKind, title: string, landscape = false): Promise<Uint8Array> {
  const size = deckSize(kind, landscape);
  const deck = newDeck(kind, title, landscape);
  for (const shot of shots) {
    const slide = deck.addSlide();
    if (shot.length) slide.addImage({ data: `image/png;base64,${Buffer.from(shot).toString('base64')}`, x: 0, y: 0, w: size.width, h: size.height });
  }
  return toBytes(await deck.write({ outputType: 'nodebuffer' }));
}

function toBytes(output: string | ArrayBuffer | Blob | Uint8Array): Uint8Array {
  if (typeof output === 'string') return Buffer.from(output, 'binary');
  if (output instanceof ArrayBuffer) return new Uint8Array(output);
  if (output instanceof Uint8Array) return output;
  // Only reachable if pptxgenjs ever returned a Blob under Node, which it does not.
  throw new Error('unexpected PPTX output type');
}
