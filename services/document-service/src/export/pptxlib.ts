/**
 * The slice of pptxgenjs this service calls, declared here field by field.
 *
 * The library's own declaration file cannot be consumed under `module: NodeNext`:
 * it publishes the class as a UMD global whose default export refers back to the
 * module namespace, so a default import is typed as that namespace and is not
 * constructable (verified against 3.12.0 and 4.0.1). At run time the package's
 * ESM build exports the class itself as default, which is what the one cast
 * below relies on. Everything this exporter passes is listed in these types, so
 * a reader can see the exact API surface in use.
 */
import pptxgen from 'pptxgenjs';

export interface ShapeOptions {
  x: number;
  y: number;
  w: number;
  h: number;
  fill: { color: string };
  line: { type: 'none' };
  /** Corner radius in inches; only read for `roundRect`. */
  rectRadius?: number;
}

export interface RunOptions {
  bold?: boolean;
  italic?: boolean;
  /** Underlining is only written when a line style is given. */
  underline?: { style: 'sng' };
  strike?: boolean;
  color: string;
  /** Points. */
  fontSize: number;
  fontFace: string;
  /** Letter spacing in points; only written when the text is tracked out. */
  charSpacing?: number;
}

export interface DeckRun {
  text: string;
  /** Formatting of the run. `breakLine` ends the line after it; the next run opens a new paragraph. */
  options?: Partial<RunOptions> & { breakLine?: boolean };
}

export interface TextBoxOptions {
  x: number;
  y: number;
  w: number;
  h: number;
  margin: 0;
  valign: 'top';
  align: 'left' | 'center' | 'right';
  fontFace: string;
  /** Points. */
  fontSize: number;
  color: string;
  fit: 'none';
  wrap: boolean;
  /** Exact line pitch in points (`spcPts`), not a multiple. */
  lineSpacing?: number;
}

export interface ImageOptions {
  /** `image/<type>;base64,...` */
  data: string;
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface DeckSlide {
  addShape(shapeName: 'rect' | 'roundRect' | 'ellipse' | 'rightArrow', options?: ShapeOptions): DeckSlide;
  addText(text: string | DeckRun[], options?: TextBoxOptions): DeckSlide;
  addImage(options: ImageOptions): DeckSlide;
}

export interface Deck {
  defineLayout(layout: { name: string; width: number; height: number }): void;
  layout: string;
  theme: { headFontFace: string; bodyFontFace: string };
  title: string;
  subject: string;
  company: string;
  addSlide(): DeckSlide;
  write(props?: { outputType?: 'nodebuffer' }): Promise<string | ArrayBuffer | Blob | Uint8Array>;
}

const PptxGenJS = pptxgen as unknown as new () => Deck;

export const createDeck = (): Deck => new PptxGenJS();
