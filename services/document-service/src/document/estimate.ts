/**
 * Layout estimates for the template path.
 *
 * compose has no browser (it is a light job), so it cannot measure text. These
 * figures predict how much room the shipped stylesheet gives a block, from a fixed
 * character-width table. They are the wide side of what the shipped CJK fonts need,
 * so an estimate never says "fits" where the real layout says "does not"; the real
 * layout is read by the health check when the page is rendered. When the two
 * disagree, the table is corrected here, never the other way round.
 */

/** Width of the slide body in CSS px: 1280 less the 72px margins on both sides. */
export const BODY_WIDTH = 1136;

/** ASCII signs that are nearly a full em wide in both fonts. */
const WIDE_ASCII = new Set([0x25, 0x2b, 0x3c, 0x3d, 0x3e, 0x23, 0x24, 0x26, 0x40]); // % + < = > # $ & @

/**
 * Width of `text` in em, always rounded towards "takes more room". Measured on
 * Microsoft YaHei and Noto Sans CJK: a CJK glyph, a full-width sign, an arrow or a
 * symbol is 1em; a digit or an ASCII letter about 0.62em; a percent sign (wide in
 * both fonts) about 0.93em; other ASCII punctuation about 0.3em; an accented Latin,
 * Greek or Cyrillic letter a little more than an ASCII one.
 */
export function emWidth(text: string): number {
  let em = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code >= 0x2000 || code === 0xa5 || code === 0xd7 || code === 0xf7) em += 1; // CJK, full-width forms, arrows, symbols, ¥ × ÷
    else if (code >= 0x80) em += 0.7; // Latin-1 letters, Greek, Cyrillic
    else if ((code >= 0x30 && code <= 0x39) || (code >= 0x41 && code <= 0x5a) || (code >= 0x61 && code <= 0x7a)) em += 0.62; // digits and letters
    else if (WIDE_ASCII.has(code)) em += 0.93;
    else if (code === 0x20) em += 0.3;
    else em += 0.4;
  }
  return em;
}

/** The characters a reader sees: the two markup conventions compose understands leave none behind. */
export const visibleText = (text: string): string => text.replace(/\[([^\]\n]+)\]\([^)\n]*\)/g, '$1').replace(/\*\*|`/g, '');

/**
 * Lines `text` takes in a box `widthEm` em wide: the greedy line breaking a browser
 * does, on the widths above. A line is filled character by character until the next
 * one would not fit, so a line usually ends short — a 23-character point in a
 * column 7.8 characters wide takes four lines, not the three that dividing gives.
 * A run of Latin letters and digits is one unbreakable word; a space that does not
 * fit at the end of a line costs nothing.
 */
export function lineCount(text: string, widthEm: number): number {
  const visible = visibleText(text);
  if (!visible.trim()) return 1;
  const width = Math.max(1, widthEm);
  const units = visible.match(/[A-Za-z0-9]+(?:[.,:'/%-][A-Za-z0-9]+)*|\s+|./gu) ?? [];
  let lines = 1;
  let used = 0;
  for (const unit of units) {
    const size = emWidth(unit);
    if (used + size > width) {
      if (!/\S/.test(unit)) continue;
      lines += 1;
      used = size;
    } else {
      used += size;
    }
  }
  return lines;
}
