/**
 * The text estimates compose lays out with (it has no browser to measure in):
 * character widths from a fixed table, and line breaking done the way a browser
 * does it. The figures below were read off the real layout in Edge 158 with
 * Microsoft YaHei; the template matrix in templates.test.ts checks the result.
 */
import { describe, expect, it } from 'vitest';
import { emWidth, lineCount, visibleText } from '../src/document/estimate.js';

describe('estimate: how wide a text is', () => {
  it('a CJK glyph is one em; a digit or letter about 0.62; a percent sign about 0.93; an arrow is a full em', () => {
    expect(emWidth('中文')).toBe(2);
    expect(emWidth('1,286')).toBeCloseTo(4 * 0.62 + 0.4, 5);
    expect(emWidth('85%')).toBeCloseTo(2 * 0.62 + 0.93, 5);
    expect(emWidth('40分→8分')).toBeCloseTo(3 * 0.62 + 3, 5);
  });

  it('is never narrower than what the fonts need: measured and estimated widths of a card value', () => {
    // "40分→8分" at 44px was 213px wide in the browser; "1,286" at 60px was 165px.
    expect(emWidth('40分→8分') * 44).toBeGreaterThanOrEqual(213);
    expect(emWidth('1,286') * 60).toBeGreaterThanOrEqual(165);
    expect(emWidth('85%') * 60).toBeGreaterThanOrEqual(130);
  });

  it('the markup conventions compose understands leave no width behind', () => {
    expect(visibleText('**重点**说明')).toBe('重点说明');
    expect(visibleText('见[标题](http://example.invalid/x)')).toBe('见标题');
    expect(visibleText('`code` 文本')).toBe('code 文本');
  });
});

describe('estimate: how many lines a text takes', () => {
  const point = '第0条要点说明文字内容一共三十个字符左右的情况';

  it('breaks greedily like a browser: four lines where dividing would say three', () => {
    // Measured: three lines in a 4-column layout at normal density, four at comfortable.
    expect(lineCount(point, 7.83)).toBe(4);
    expect(lineCount(point, 11.29)).toBe(3);
    expect(lineCount(point, 23)).toBe(1);
    expect(lineCount(point, 22)).toBe(2);
  });

  it('never splits a Latin word, and a space at the end of a line costs nothing', () => {
    expect(lineCount('knowledge platform', 8)).toBe(2);
    expect(lineCount('knowledge platform', 11)).toBe(1);
    expect(lineCount('知识 knowledge 管理', 8)).toBe(2);
    expect(lineCount('知识 knowledge 管理', 10.5)).toBe(1);
  });

  it('empty text is one line', () => {
    expect(lineCount('', 10)).toBe(1);
    expect(lineCount('   ', 10)).toBe(1);
  });
});
