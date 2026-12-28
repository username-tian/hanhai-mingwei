/**
 * The model prompt sets the service hands out: well-formed, and true to the
 * service. Whatever an example in a prompt shows must survive the sanitizer and
 * lay out cleanly, or the prompt teaches the model to write pages this service
 * then rejects.
 */
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { composeDocument } from '../src/document/compose.js';
import { promptSets, type PromptSetName, type PromptSets } from '../src/document/prompts.js';
import { sanitizeDocument } from '../src/document/sanitize.js';
import { PAGE_MARKER } from '../src/design/constants.js';
import { designSystemCss } from '../src/design/css.js';
import { Renderer } from '../src/render/render.js';
import { stopTestBrowser, testBrowser } from './helpers.js';

const PNG = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==';
const SETS: PromptSetName[] = ['template-slides', 'template-document', 'free-slides', 'free-document'];
/** The stand-in for an embedded image the prompts print, which is not a real image. */
const IMAGE_PLACEHOLDER = 'data:image/png;base64,……';

/** The worked examples of a free-path system prompt: `{ name: html }`, in the order printed. */
const examples = (system: string): Array<[string, string]> => {
  const section = system.slice(system.indexOf('常用写法：'), system.indexOf('约束：'));
  expect(section).not.toBe('');
  return section
    .split('\n')
    .slice(1)
    .filter((line) => line.trim())
    .map((line) => {
      const at = line.indexOf('：');
      expect(at, `example line "${line}"`).toBeGreaterThan(0);
      return [line.slice(0, at), line.slice(at + 1)];
    });
};

let sets: PromptSets;

beforeAll(() => {
  sets = promptSets();
});
afterAll(stopTestBrowser);

describe('prompts: shape', () => {
  it('four sets, one per input path and page kind, each stable across calls', () => {
    expect(Object.keys(sets.sets).sort()).toEqual([...SETS].sort());
    expect(promptSets()).toEqual(sets);
    expect(sets.service_version).toBe(promptSets().service_version);
    expect(sets.page_marker).toBe(PAGE_MARKER);
  });

  it('each set says where its answer goes and which placeholders the caller fills', () => {
    const expected: Record<PromptSetName, [string, string, string[]]> = {
      'template-slides': ['json', '/v1/compose', ['topic', 'audience', 'pages', 'requirements']],
      'template-document': ['json', '/v1/compose', ['topic', 'audience', 'words', 'chapters', 'requirements']],
      'free-slides': ['html', '/v1/sanitize', ['topic', 'audience', 'pages', 'requirements']],
      'free-document': ['html', '/v1/sanitize', ['topic', 'audience', 'words', 'chapters', 'requirements']],
    };
    for (const name of SETS) {
      const set = sets.sets[name];
      expect([set.output, set.endpoint, set.placeholders], name).toEqual(expected[name]);
      expect(set.field, name).toBe(set.output === 'json' ? 'content' : 'html');
      expect(set.messages.map((message) => message.role), name).toEqual(['system', 'user']);
      // Every placeholder that is listed appears in the user message, and the user message lists no other.
      const used = [...set.messages[1]!.content.matchAll(/\{\{(\w+)\}\}/g)].map((match) => match[1]).sort();
      expect(used, name).toEqual([...set.placeholders].sort());
      expect(set.messages[0]!.content.length, name).toBeGreaterThan(500);
    }
  });

  it('a free-path system prompt ends by telling the model to close every tag', () => {
    for (const name of ['free-slides', 'free-document'] as const) expect(sets.sets[name].messages[0]!.content).toMatch(/必须完整闭合每个标签/);
  });
});

describe('prompts: template path', () => {
  it('asks for content only, as one JSON object, with the unit rule the prototype learned', () => {
    for (const name of ['template-slides', 'template-document'] as const) {
      const system = sets.sets[name].messages[0]!.content;
      expect(system).toContain('你只负责内容，版面由系统排版');
      expect(system).toContain('只输出一个 JSON 对象，不要任何解释，不要代码块标记');
      expect(system).toContain('不要写 HTML 标签或 Markdown');
      expect(system).not.toContain(PAGE_MARKER);
    }
    const slides = sets.sets['template-slides'].messages[0]!.content;
    expect(slides).toContain('chart 只用于同一单位');
    expect(slides).toContain('不要放进同一张柱状图');
    expect(slides).toContain('不要写目录');
    const document = sets.sets['template-document'].messages[0]!.content;
    expect(document).toContain('不要重复文档标题作为正文的第一行');
    expect(document).toContain('分页为 A4');
  });

  it('every layout and field the template prompt shows is accepted by compose', () => {
    // The structure block of the prompt, line by line, as the model would fill it in.
    const system = sets.sets['template-slides'].messages[0]!.content;
    const block = system.slice(system.indexOf('{"theme"'), system.indexOf('规则：'));
    const filled = block
      .replace('"navy|dark|fresh 之一"', '"navy"')
      .replace('data:image/png;base64,……', PNG);
    expect(block).toContain('"layout":"cover"');
    // The pages whose look cannot be told from their content name their layout; the others are recognised by what they hold.
    for (const layout of ['process', 'timeline', 'architecture', 'compare']) expect(block).toContain(`"layout":"${layout}"`);
    expect(block).toContain('"icon":"');
    for (const field of ['"bullets":[', '"columns":[', '"table":{', '"chart":{', '"stats":[', '"image":"']) expect(block).toContain(field);
    expect(() => composeDocument({ content: filled })).not.toThrow();
    const result = composeDocument({ content: filled });
    expect(result.pages.map((page) => page.layout)).toContain('cover');
    expect(result.warnings.filter((warning) => /版式/.test(warning))).toEqual([]);
  });
});

describe('prompts: free path', () => {
  it('gives the model the stylesheet that is actually in the code, and names the page marker', () => {
    expect(sets.design_system.themes).toEqual(['navy', 'dark', 'fresh']);
    expect(sets.design_system.layouts).toEqual(['cover', 'bullets', 'two-column', 'table', 'chart', 'image-text', 'stats', 'process', 'timeline', 'architecture', 'compare', 'toc', 'flow']);
    expect(sets.design_system.classes.length).toBeGreaterThan(20);
    for (const [name, kind] of [['free-slides', 'slides'], ['free-document', 'document']] as const) {
      const system = sets.sets[name].messages[0]!.content;
      expect(system).toContain(sets.design_system.css[kind]);
      expect(system).toContain(PAGE_MARKER);
      expect(system).toContain('不要引用任何外部图片或网址');
      expect(system).toContain('不要写内联');
      expect(system).not.toContain('{"');
    }
    // The stylesheet the prompt carries is the one pages are rendered with, minus the icon drawings: those
    // are long data URLs a model can do nothing with, and the prompt names their classes instead.
    expect(sets.design_system.css.slides).toBe(designSystemCss('slides', false));
    expect(sets.design_system.css.slides).not.toBe(designSystemCss('slides'));
    expect(sets.design_system.css.slides).not.toContain('data:image/svg+xml');
    expect(sets.design_system.css.slides).toContain('.ico-search');
    for (const name of sets.design_system.classes) expect(`${sets.design_system.css.slides}\n${sets.design_system.css.document}`).toContain(`.${name}`);
  });

  it('every worked example of the slides prompt survives the sanitizer untouched and lays out cleanly', async () => {
    const system = sets.sets['free-slides'].messages[0]!.content;
    const shown = examples(system);
    expect(shown.map(([name]) => name)).toEqual(['封面', '要点页', '双栏', '表格', '图表', '大数字卡片', '图文', '流程', '架构', '对比']);
    const pages = shown.map(([, html]) => `<section class="page">${html.replaceAll(IMAGE_PLACEHOLDER, PNG)}</section>`);
    const joined = pages.join(`\n${PAGE_MARKER}\n`);
    const clean = sanitizeDocument(joined);
    expect(clean.pages).toBe(shown.length);
    expect(clean.removed).toEqual([]);
    expect(clean.repaired).toEqual([]);
    // The one inline style the prompt allows — a bar's height — is kept.
    expect(clean.html).toContain('<i style="height:60%"></i>');
    // Each page as the prompt says to open it: a section carrying its class.
    const opened = `<section class="page cover" data-theme="navy" data-layout="cover" data-title="页标题">${shown[0]![1]}</section>`;
    expect(sanitizeDocument(opened).removed).toEqual([]);
  });

  it('every worked example of the document prompt survives the sanitizer and lays out in A4 pages', async () => {
    const system = sets.sets['free-document'].messages[0]!.content;
    const shown = examples(system);
    expect(shown.map(([name]) => name)).toEqual(['章标题与小节', '段落与列表', '表格', '插图', '提示']);
    const body = shown.map(([, html]) => html.replaceAll(IMAGE_PLACEHOLDER, PNG)).join('\n');
    const chapter = `<html lang="zh-CN" data-kind="document"><body><section class="page" data-theme="navy" data-layout="flow" data-title="示例章节">\n${body}\n</section></body></html>`;
    const clean = sanitizeDocument(chapter);
    expect(clean.pages).toBe(1);
    expect(clean.removed).toEqual([]);
    expect(clean.repaired).toEqual([]);
    const { manifest } = await new Renderer(testBrowser()).render({ html: clean.html, formats: ['pdf'], screenshot: false });
    expect(manifest.kind).toBe('document');
    expect(manifest.health.issues.filter((issue) => ['OVERFLOW', 'OVERLAP', 'RAW_JSON', 'PAGE_FAILED'].includes(issue.code))).toEqual([]);
    expect(manifest.pages.length).toBeGreaterThanOrEqual(1);
  });

  it('the examples of the slides prompt render without overflow or overlap', async () => {
    const shown = examples(sets.sets['free-slides'].messages[0]!.content);
    // The cover carries the cover class, as the prompt says it must.
    const html = shown.map(([, snippet], at) => `<section class="page${at === 0 ? ' cover' : ''}">${snippet.replaceAll(IMAGE_PLACEHOLDER, PNG)}</section>`).join(`\n${PAGE_MARKER}\n`);
    const { manifest } = await new Renderer(testBrowser()).render({ html, formats: ['pptx'], screenshot: false });
    expect(manifest.pages).toHaveLength(shown.length);
    expect(manifest.health.issues.filter((issue) => ['OVERFLOW', 'OVERLAP', 'RAW_JSON', 'PAGE_FAILED'].includes(issue.code))).toEqual([]);
    // The examples are skeletons; what they show is the structure of each layout.
    expect(manifest.pages.map((page) => [page.layout, Object.entries(page.has).filter(([, yes]) => yes).map(([what]) => what).join('+')])).toEqual([
      ['cover', ''],
      ['bullets', ''],
      ['two-column', 'cards'],
      ['table', 'table'],
      ['chart', 'chart'],
      ['stats', 'cards'],
      ['image-text', 'image'],
      ['process', 'cards'],
      ['architecture', 'cards'],
      ['compare', 'cards'],
    ]);
  });

  it('the slides prompt teaches the three diagram structures and the deck title, and never a flow written with arrow characters', () => {
    const template = sets.sets['template-slides'].messages[0]!.content;
    expect(template).toContain('"title":"整份汇报的标题"');
    expect(template).toMatch(/页数包含封面、不包含目录/);
    expect(template).toContain('不要把流程写成用箭头连起来的一行文字，也不要把架构写成表格');
    expect(template).toContain('没有依据的数字不要编造');
    const free = sets.sets['free-slides'].messages[0]!.content;
    for (const structure of ['<div class="cover-art">', 'class="steps"', 'class="arch"', 'class="compare"', 'class="col-bar"']) {
      expect(free, structure).toContain(structure);
    }
  });
});
