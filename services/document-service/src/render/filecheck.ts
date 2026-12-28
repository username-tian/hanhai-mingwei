/**
 * Checks an exported file from the outside, as the program that opens it will:
 * the archive unpacks, the parts the format cannot do without are in it, and a
 * deck holds one slide per page. The exporters are trusted for what they write;
 * what they cannot see is whether what reached the caller is still that file.
 */
import { strFromU8, unzipSync } from 'fflate';

type OfficeFormat = 'pptx' | 'docx';

const NEEDED: Record<OfficeFormat, string[]> = {
  pptx: ['[Content_Types].xml', '_rels/.rels', 'ppt/presentation.xml'],
  docx: ['[Content_Types].xml', '_rels/.rels', 'word/document.xml'],
};

const missing = (parts: Record<string, Uint8Array>, format: OfficeFormat): string =>
  NEEDED[format].filter((path) => !parts[path]).join(', ');

/** What is wrong with an exported Office file, in a sentence; '' when nothing is. `pages` is the page count a deck must have. */
export function officeDefect(format: OfficeFormat, file: Uint8Array, pages?: number): string {
  let parts: Record<string, Uint8Array>;
  try {
    parts = unzipSync(file);
  } catch (err) {
    return `the ${format} file is not an archive Office can open: it does not unpack (${err instanceof Error ? err.message : String(err)})`;
  }
  const absent = missing(parts, format);
  if (absent) return `the ${format} file lacks parts it cannot open without: ${absent}`;
  if (format === 'docx') return '';
  const slides = Object.keys(parts).filter((path) => /^ppt\/slides\/slide\d+\.xml$/.test(path)).length;
  if (pages !== undefined && slides !== pages) return `the PowerPoint file has ${slides} slide${slides === 1 ? '' : 's'} for ${pages} page${pages === 1 ? '' : 's'}`;
  const listed = (strFromU8(parts['ppt/presentation.xml'] ?? new Uint8Array()).match(/<p:sldId\b/g) ?? []).length;
  if (listed !== slides) return `the PowerPoint file lists ${listed} slides but holds ${slides}`;
  return '';
}

/**
 * The box of the pages of a Word file, as read back from the file in CSS px
 * (twips are a twentieth of a point, and 96 px make an inch); null where the
 * file has no page size to read. The orientation Word is told of is not what is
 * measured: the width and the height are.
 */
export function docxPageBox(file: Uint8Array): { width: number; height: number } | null {
  const document = strFromU8(unzipSync(file)['word/document.xml'] ?? new Uint8Array());
  const size = /<w:pgSz\b([^>]*)\/?>/.exec(document)?.[1] ?? '';
  const twips = (name: string): number => Number(new RegExp(`\\bw:${name}="(-?\\d+)"`).exec(size)?.[1] ?? Number.NaN);
  const width = twips('w') / 15;
  const height = twips('h') / 15;
  return width > 0 && height > 0 ? { width, height } : null;
}
