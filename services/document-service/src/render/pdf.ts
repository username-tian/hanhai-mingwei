/**
 * Page count of a PDF as printed by Chromium, read without a PDF library.
 * Chromium writes page objects uncompressed (`/Type /Page`, not to be confused
 * with the page tree's `/Type /Pages`). Returns 0 for anything that does not
 * look like such a file, so callers skip the check instead of guessing.
 */
const SLASH = 0x2f;
const DELIMITERS = new Set([0x09, 0x0a, 0x0c, 0x0d, 0x20, 0x3c, 0x3e, 0x5b, 0x5d, 0x28, 0x29, 0x7b, 0x7d, 0x2f, 0x25]);

const startsWith = (bytes: Uint8Array, at: number, text: string): boolean => {
  if (at + text.length > bytes.length) return false;
  for (let i = 0; i < text.length; i++) if (bytes[at + i] !== text.charCodeAt(i)) return false;
  return true;
};

export function countPdfPages(bytes: Uint8Array): number {
  if (!startsWith(bytes, 0, '%PDF')) return 0;
  let count = 0;
  for (let i = 0; i + 11 < bytes.length; i++) {
    if (bytes[i] !== SLASH || !startsWith(bytes, i, '/Type')) continue;
    let j = i + 5;
    while (j < bytes.length && (bytes[j] === 0x20 || bytes[j] === 0x09 || bytes[j] === 0x0a || bytes[j] === 0x0d)) j++;
    if (!startsWith(bytes, j, '/Page')) continue;
    const after = bytes[j + 5];
    if (after !== undefined && !DELIMITERS.has(after)) continue;
    count++;
    i = j + 5;
  }
  return count;
}

/** A page's box as Chromium writes it: `/MediaBox [x0 y0 x1 y1]`, in PostScript points. */
const MEDIA_BOX = /\/MediaBox\s*\[\s*(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)\s+(-?\d+(?:\.\d+)?)\s*\]/g;

/**
 * Width and height of every page of a PDF as it was printed, in points, in page
 * order. Read off each page object's own box, so it is the size of the paper
 * that comes out and not the size the document was asked for. Empty for
 * anything that does not have one box per page, so callers skip the check
 * instead of guessing.
 */
export function pdfPageBoxes(bytes: Uint8Array): Array<{ width: number; height: number }> {
  if (!startsWith(bytes, 0, '%PDF')) return [];
  const boxes = [...Buffer.from(bytes).toString('latin1').matchAll(MEDIA_BOX)].map((match) => ({
    width: Number(match[3]) - Number(match[1]),
    height: Number(match[4]) - Number(match[2]),
  }));
  return boxes.length > 0 && boxes.length === countPdfPages(bytes) ? boxes : [];
}

/** The pages of a printed PDF, 1-based, that are turned the other way from the pages that were laid out. */
export function turnedPages(boxes: ReadonlyArray<{ width: number; height: number }>, laidOut: { width: number; height: number }): number[] {
  const wide = laidOut.width > laidOut.height;
  return boxes.flatMap((box, at) => ((box.width > box.height) !== wide ? [at + 1] : []));
}
