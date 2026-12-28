/**
 * Brand colours: the primary and the accent a caller gives a document in place
 * of its theme's own, as an organisation's colours are. Everything else the
 * theme says stays — the background, the text, the cards, the cover — so the
 * document keeps the theme's light or dark and changes what is coloured. It is
 * what lets two documents of one theme look apart, and a restyled one look
 * restyled, without a word of its content being touched.
 */

export interface Brand {
  /** `#RRGGBB`, in capitals. */
  primary: string;
  accent: string;
  /** The colour text takes on the primary: dark on a light colour, white on a dark one. */
  onPrimary: string;
  /** The colour text takes on the accent. */
  onAccent: string;
}

const HEX = /^#?[0-9a-f]{6}$/i;

/** A colour as `#RRGGBB`, or null for anything else. */
export const hexColor = (value: unknown): string | null => (typeof value === 'string' && HEX.test(value.trim()) ? `#${value.trim().replace('#', '').toUpperCase()}` : null);

/** Relative luminance of a `#RRGGBB` colour, 0 for black and 1 for white. */
const luminance = (color: string): number => {
  const channel = (at: number): number => {
    const c = parseInt(color.slice(at, at + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(1) + 0.7152 * channel(3) + 0.0722 * channel(5);
};

/** The colour text takes on a colour of the brand: where white and dark read equally, most of a page's text is dark. */
export const inkOn = (color: string): string => (luminance(color) > 0.2 ? '#111827' : '#FFFFFF');

/** A brand as a caller writes it in the document's own attribute, `primary,accent`; undefined for anything else. */
export const brandOf = (value: string): Brand | undefined => {
  const [primary, accent] = value.split(',').map((part) => hexColor(part.trim()));
  if (!primary || !accent) return undefined;
  return { primary, accent, onPrimary: inkOn(primary), onAccent: inkOn(accent) };
};

/** The brand's colours in place of the theme's accents, on the document and on every page of it. */
export const brandCss = (brand: Brand): string =>
  `html:root,section.page{--accent:${brand.primary};--accent-2:${brand.accent};--on-accent:${brand.onPrimary};--on-accent-2:${brand.onAccent}}`;

/** The brand as it is written into a document's own attribute. */
export const brandAttr = (brand: Brand): string => `${brand.primary},${brand.accent}`;
