/**
 * Reads the real layout of the page out of the browser: every painted box as a
 * shape, every text node as a text box with its runs, every image as an image.
 * Positions are CSS px relative to the page. The PowerPoint exporter turns
 * these items into native, editable objects.
 *
 * Runs inside the page; must stay self-contained.
 */

export interface RunInfo {
  text?: string;
  /** A forced line break before the next run. */
  br?: boolean;
  bold: boolean;
  italic: boolean;
  underline: boolean;
  strike: boolean;
  color: string;
  fontSizePx: number;
  fontFamily: string;
  /** Letter spacing in px, when the text is tracked out. */
  spacingPx?: number;
}

export interface ShapeItem {
  type: 'shape';
  x: number;
  y: number;
  w: number;
  h: number;
  fill: string;
  /** Corner radius in px; 0 for a plain rectangle. */
  radius: number;
  ellipse?: boolean;
  /** A block arrow pointing right: the connector between two steps of a process. */
  arrow?: boolean;
}

export interface TextItem {
  type: 'text';
  /** The content box (inside padding), not the element's outer box. */
  x: number;
  y: number;
  w: number;
  h: number;
  /** How many lines the browser laid out; 1 means the text must never be re-wrapped. */
  lines: number;
  runs: RunInfo[];
  align: string;
  /** Line height as a multiple of the font size. */
  lineHeightMultiple: number;
}

export interface ImageItem {
  type: 'image';
  x: number;
  y: number;
  w: number;
  h: number;
  src: string;
  alt: string;
}

export type DrawItem = ShapeItem | TextItem | ImageItem;

/** Reads one page (0-based position among `section.page`) out of the document it is part of. */
export function extractItems(index: number): DrawItem[] {
  const page = document.querySelectorAll<HTMLElement>('section.page')[index];
  if (!page) return [];
  const items: DrawItem[] = [];
  const toHex = (color: string): string | null => {
    const match = color && /rgba?\(([^)]+)\)/.exec(color);
    if (!match) return null;
    const parts = match[1]?.split(/[,\s/]+/).filter(Boolean).map(Number) ?? [];
    if (parts.length < 3) return null;
    const alpha = parts.length >= 4 ? (parts[3] ?? 1) : 1;
    if (alpha === 0) return null;
    return parts
      .slice(0, 3)
      .map((value) => Math.round(value).toString(16).padStart(2, '0'))
      .join('')
      .toUpperCase();
  };
  const rect = (box: DOMRect, origin: DOMRect) => ({ x: box.left - origin.left, y: box.top - origin.top, w: box.width, h: box.height });
  const inlineTags = new Set(['A', 'B', 'I', 'U', 'S', 'STRONG', 'EM', 'SPAN', 'SMALL', 'SUP', 'SUB', 'CODE', 'MARK', 'FONT', 'BR', 'LABEL']);
  // An element is inline only when the tag is inline AND the browser lays it out inline
  // (the chart layout uses <i>/<b> as block bars).
  const isBlock = (el: Element): boolean => {
    if (!inlineTags.has(el.tagName)) return true;
    return !getComputedStyle(el).display.startsWith('inline');
  };
  const runStyle = (style: CSSStyleDeclaration, inherited: RunInfo): RunInfo => ({
    text: '',
    bold: parseInt(style.fontWeight, 10) >= 600,
    italic: style.fontStyle === 'italic',
    underline: style.textDecorationLine.includes('underline'),
    strike: style.textDecorationLine.includes('line-through'),
    color: toHex(style.color) ?? inherited.color,
    fontSizePx: parseFloat(style.fontSize) || inherited.fontSizePx,
    fontFamily: style.fontFamily.split(',')[0]?.replace(/["']/g, '').trim() || inherited.fontFamily,
    spacingPx: parseFloat(style.letterSpacing) || 0,
  });

  const collectRuns = (el: HTMLElement, inherited: RunInfo): RunInfo[] => {
    const runs: RunInfo[] = [];
    for (const node of el.childNodes) {
      if (node.nodeType === Node.TEXT_NODE) {
        if ((node.nodeValue ?? '').trim()) runs.push({ ...inherited, text: node.nodeValue ?? '' });
        continue;
      }
      if (node instanceof HTMLElement && node.tagName === 'BR') {
        runs.push({ ...inherited, br: true });
        continue;
      }
      if (!(node instanceof HTMLElement) || isBlock(node)) continue;
      const style = getComputedStyle(node);
      if (style.display === 'none') continue;
      runs.push(...collectRuns(node, runStyle(style, inherited)));
    }
    return runs;
  };

  // The nearest element a node's inline content is laid out in.
  const blockOf = (node: Element): Element => {
    for (let at = node.parentElement; at; at = at.parentElement) if (isBlock(at)) return at;
    return node;
  };

  const walk = (el: HTMLElement, origin: DOMRect): void => {
    const style = getComputedStyle(el);
    if (style.display === 'none' || style.visibility === 'hidden' || parseFloat(style.opacity) === 0) return;
    const box = el.getBoundingClientRect();
    if (box.width === 0 && box.height === 0) return;
    if (el.tagName === 'IMG') {
      const image = el as HTMLImageElement;
      if (image.naturalWidth > 0) items.push({ type: 'image', src: image.src, alt: image.alt, ...rect(box, origin) });
      return;
    }
    // An icon is a drawing used as a mask; `iconImages` carries it into the file as a picture, not a filled square.
    if (el.classList.contains('ico')) return;
    const fill = toHex(style.backgroundColor);
    if (fill && box.width > 1 && box.height > 1) {
      // A corner radius in per cent is so much of the side it rounds (50% of a 520px disc is 260px, not 50px).
      const corner = style.borderTopLeftRadius.trim();
      const radius = corner.endsWith('%') ? Math.max((parseFloat(corner) / 100) * box.width, (parseFloat(corner) / 100) * box.height) : parseFloat(corner) || 0;
      // The arrow between two steps is drawn with a clip path, which a shape cannot carry: it is written as a block arrow.
      items.push({ type: 'shape', ...rect(box, origin), fill, radius, ...(el.classList.contains('arrow') ? { arrow: true } : {}) });
    }
    // Borders are emitted side by side as thin filled rectangles: an element with
    // only a left accent bar must not grow a full frame.
    const sides: Array<[string, number, number, number | null, number | null]> = [
      ['Top', box.left, box.top, box.width, null],
      ['Bottom', box.left, box.bottom, box.width, null],
      ['Left', box.left, box.top, null, box.height],
      ['Right', box.right, box.top, null, box.height],
    ];
    for (const [side, sx, sy, sw, sh] of sides) {
      const width = parseFloat(style.getPropertyValue(`border${side}Width`)) || 0;
      const color = toHex(style.getPropertyValue(`border${side}Color`));
      if (width <= 0 || !color) continue;
      const thickness = Math.min(width, sw ?? sh ?? width);
      items.push({
        type: 'shape',
        x: sx - origin.left - (side === 'Right' ? thickness : 0),
        y: sy - origin.top - (side === 'Bottom' ? thickness : 0),
        w: sw ?? thickness,
        h: sh ?? thickness,
        fill: color,
        radius: 0,
      });
    }
    if (el.tagName === 'LI') {
      const marker = getComputedStyle(el, '::before');
      const color = toHex(marker.backgroundColor);
      if (marker.content && marker.content !== 'none' && color) {
        const w = parseFloat(marker.width);
        const h = parseFloat(marker.height);
        items.push({ type: 'shape', x: box.left - origin.left + parseFloat(marker.left), y: box.top - origin.top + parseFloat(marker.top), w, h, fill: color, radius: w / 2, ellipse: true });
      }
    }
    const hasText = [...el.childNodes].some((node) => node.nodeType === Node.TEXT_NODE && (node.nodeValue ?? '').trim());
    if (hasText) {
      const runs = collectRuns(el, runStyle(style, { text: '', bold: false, italic: false, underline: false, strike: false, color: '000000', fontSizePx: 16, fontFamily: 'Microsoft YaHei' }));
      const base = runs.find((run) => !run.br);
      if (base) {
        // The text box is the content box (inside padding), and the line count records
        // how the browser laid the text out so single-line text is never re-wrapped.
        const pads = ['paddingLeft', 'paddingTop', 'paddingRight', 'paddingBottom'].map((name) => parseFloat(style.getPropertyValue(name)) || 0);
        const tops = new Set<number>();
        // Where the text itself begins and ends, which is not at the content box when an icon sits in front of it.
        const extent = { left: Infinity, right: -Infinity, top: Infinity, first: Infinity };
        const range = document.createRange();
        for (const node of [el, ...el.querySelectorAll<HTMLElement>('*')]) {
          if (node !== el && isBlock(node)) continue;
          for (const child of node.childNodes) {
            if (child.nodeType === Node.TEXT_NODE && (child.nodeValue ?? '').trim()) {
              range.selectNodeContents(child);
              for (const line of range.getClientRects()) {
                tops.add(Math.round(line.top / 6));
                extent.left = Math.min(extent.left, line.left);
                extent.right = Math.max(extent.right, line.right);
                if (line.top < extent.top - 1) {
                  extent.top = line.top;
                  extent.first = line.left;
                } else if (line.top - extent.top <= 1) {
                  extent.first = Math.min(extent.first, line.left);
                }
              }
            }
          }
        }
        const lines = Math.max(1, tops.size);
        const contentLeft = box.left + (pads[0] ?? 0);
        const contentRight = box.right - (pads[2] ?? 0);
        // An icon inline in front of the text pushes that text right of where the content box begins. The
        // box then starts where the text does, so the text is not laid over the icon's picture. Text on one
        // line, or centred text, is taken from exactly where the browser put it; left-aligned text that
        // wraps starts with its first line and keeps the room up to the content box's right edge.
        const led = extent.left < Infinity && [...el.querySelectorAll<HTMLElement>('.ico')].some((icon) => !isBlock(icon) && blockOf(icon) === el);
        const exact = led && (lines <= 1 || style.textAlign === 'center');
        const left = led ? (exact ? extent.left : extent.first) : contentLeft;
        const right = exact ? extent.right : contentRight;
        items.push({
          type: 'text',
          x: left - origin.left,
          y: box.top - origin.top + (pads[1] ?? 0),
          w: Math.max(1, right - left),
          h: box.height - (pads[1] ?? 0) - (pads[3] ?? 0),
          lines,
          runs,
          align: style.textAlign,
          lineHeightMultiple: parseFloat(style.lineHeight) / base.fontSizePx || 1.2,
        });
      }
    }
    for (const child of el.children) if (child instanceof HTMLElement && isBlock(child)) walk(child, origin);
  };

  walk(page, page.getBoundingClientRect());
  return items;
}

/**
 * Re-encodes images as PNG so every exported file carries a format PowerPoint,
 * Word and LibreOffice all open. Returns original src → PNG data URL.
 */
export async function imagesToPng(sources: string[]): Promise<Record<string, string>> {
  const out: Record<string, string> = {};
  for (const src of sources) {
    if (!/^data:image\//.test(src)) continue;
    try {
      const image = new Image();
      image.src = src;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.naturalWidth;
      canvas.height = image.naturalHeight;
      canvas.getContext('2d')?.drawImage(image, 0, 0);
      out[src] = canvas.toDataURL('image/png');
    } catch {
      // Left out: a broken image stays broken instead of failing the whole export.
    }
  }
  return out;
}

/**
 * Every icon of one page as a picture, in the colour it has on the page. An
 * icon is a line drawing the stylesheet uses as a mask, so there is no element
 * to read a shape from: the drawing is painted on a canvas, tinted and read
 * back as PNG. Icons with the same drawing and colour share one picture.
 */
export async function iconImages(index: number): Promise<ImageItem[]> {
  const page = document.querySelectorAll<HTMLElement>('section.page')[index];
  if (!page) return [];
  const origin = page.getBoundingClientRect();
  const items: ImageItem[] = [];
  const pictures = new Map<string, string>();
  for (const icon of [...page.querySelectorAll<HTMLElement>('.ico')]) {
    const style = getComputedStyle(icon);
    if (style.display === 'none' || style.visibility === 'hidden') continue;
    const box = icon.getBoundingClientRect();
    if (box.width < 1 || box.height < 1) continue;
    const mask = style.maskImage || style.webkitMaskImage || '';
    const drawing = /url\((["']?)(.*?)\1\)/.exec(mask)?.[2] ?? '';
    const color = style.color;
    if (!drawing.startsWith('data:image/svg+xml') || !color) continue;
    const key = `${drawing}\n${color}`;
    let png = pictures.get(key);
    if (!png) {
      try {
        const image = new Image();
        image.src = drawing;
        await image.decode();
        // Four times the largest size an icon is shown at, so it stays sharp on a high-density screen.
        const side = 128;
        const canvas = document.createElement('canvas');
        canvas.width = side;
        canvas.height = side;
        const context = canvas.getContext('2d');
        if (!context) continue;
        context.drawImage(image, 0, 0, side, side);
        // The drawing is painted black; keeping only where it is and filling that with the icon's colour tints it.
        context.globalCompositeOperation = 'source-in';
        context.fillStyle = color;
        context.fillRect(0, 0, side, side);
        png = canvas.toDataURL('image/png');
      } catch {
        // Left out: an icon that cannot be drawn is missing from the file, not a reason to fail the page.
        continue;
      }
      pictures.set(key, png);
    }
    items.push({ type: 'image', x: box.left - origin.left, y: box.top - origin.top, w: box.width, h: box.height, src: png, alt: '' });
  }
  return items;
}
