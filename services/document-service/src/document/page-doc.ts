/**
 * The page-document model: the one HTML shape this service produces, consumes
 * and renders. Both input paths end here — the template path builds a DocSpec
 * from content, the free path builds one from model-written markup — and
 * `buildDocument` is the single place that turns it into HTML.
 */
import { brandAttr, type Brand } from '../design/brand.js';
import { LAYOUTS, type PageKind, type DensityId, type FontStackId, type LayoutId, type Orientation, type ThemeId } from '../design/constants.js';
import { designSystemCss } from '../design/css.js';

export interface PageSpec {
  layout: LayoutId;
  /** A cover page: full-bleed, no running header or footer. */
  cover: boolean;
  /** Per-page theme override, null = document theme. */
  theme: ThemeId | null;
  /** Plain-text page title, carried in data-title for manifests and tables of contents. */
  title: string;
  /** Inner HTML of the running header; null = no header. */
  header: string | null;
  /** Inner HTML of the page body. */
  body: string;
  /** Inner HTML of the running footer; null = no footer. */
  footer: string | null;
}

export interface DocSpec {
  kind: PageKind;
  theme: ThemeId;
  density: DensityId;
  fonts: FontStackId;
  /** Document title: deck title on covers and running headers. */
  title: string;
  /** Document kind only: true once the body has been cut into real A4 pages. */
  paginated: boolean;
  /** Document kind only: the page turned to A4 landscape. Absent, the pages are portrait. */
  orientation?: Orientation;
  /** Brand colours in place of the theme's accents, when the document was given any. */
  brand?: Brand;
  pages: PageSpec[];
}

export const escapeText = (value: string): string =>
  value.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

export const escapeAttr = (value: string): string => escapeText(value).replace(/"/g, '&quot;');

/** A value as text: text as itself, a number or flag as written, anything else as JSON. */
const textForm = (value: unknown): string => {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean' || typeof value === 'bigint') return String(value);
  return value === null || value === undefined ? '' : (JSON.stringify(value) ?? '');
};

/** Text that goes between markup: whitespace collapsed, control characters dropped. */
export const plainText = (value: unknown): string =>
  textForm(value)
    // eslint-disable-next-line no-control-regex -- dropping control characters is what this does
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/g, '')
    .replace(/\s+/g, ' ')
    .trim();

export const isLayout = (value: string): value is LayoutId => (LAYOUTS as readonly string[]).includes(value);

const headerHtml = (title: string): string =>
  title ? `<header class="page-head"><span class="page-head-title">${escapeText(title)}</span></header>` : '';

const footerHtml = (kind: PageKind, page: number, total: number): string =>
  kind === 'document'
    ? `<footer class="page-foot"><span class="page-num">第 ${page} 页 · 共 ${total} 页</span></footer>`
    : `<footer class="page-foot"><span class="page-num">${page} / ${total}</span></footer>`;

/** Running header for a content page: the document title, or nothing. */
export const makeHeader = (title: string): string | null => (title ? headerHtml(title) : null);

/** Running footer for a content page: the page number. */
export const makeFooter = (kind: PageKind, page: number, total: number): string => footerHtml(kind, page, total);

function buildPage(page: PageSpec, index: number): string {
  const classes = page.cover ? 'page cover' : 'page';
  const attrs = [
    `class="${classes}"`,
    `data-page="${index}"`,
    `data-layout="${page.layout}"`,
    `data-title="${escapeAttr(page.title)}"`,
  ];
  if (page.theme) attrs.push(`data-theme="${page.theme}"`);
  const parts = [page.header ?? '', `<div class="page-body">${page.body}</div>`, page.footer ?? ''];
  return `<section ${attrs.join(' ')}>${parts.join('')}</section>`;
}

/** The canonical HTML for a page document. Deterministic for a given spec. */
export function buildDocument(spec: DocSpec): string {
  const css = designSystemCss(spec.kind, true, spec.brand, spec.orientation);
  if (/<\/style/i.test(css)) throw new Error('design system stylesheet must not contain a closing style tag');
  const attrs = [
    'lang="zh-CN"',
    `data-kind="${spec.kind}"`,
    `data-theme="${spec.theme}"`,
    `data-density="${spec.density}"`,
    `data-fonts="${spec.fonts}"`,
  ];
  if (spec.paginated) attrs.push('data-paginated="true"');
  if (spec.orientation === 'landscape') attrs.push('data-orientation="landscape"');
  // The brand is written on the document too, so that sanitising it again keeps it.
  if (spec.brand) attrs.push(`data-brand="${brandAttr(spec.brand)}"`);
  const pages = spec.pages.map((page, i) => buildPage(page, i + 1)).join('\n');
  return [
    '<!doctype html>',
    `<html ${attrs.join(' ')}>`,
    '<head>',
    '<meta charset="utf-8">',
    `<title>${escapeText(spec.title)}</title>`,
    `<style id="ds-style">${css}</style>`,
    '</head>',
    '<body>',
    pages,
    '</body>',
    '</html>',
    '',
  ].join('\n');
}
