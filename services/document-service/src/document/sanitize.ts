/**
 * Sanitizer and repairer for model-written pages (the free path).
 *
 * The input is untrusted markup in which every page is either a
 * `<section class="page">` or a chunk separated by a `--page--` line. The output
 * is the canonical page document (see page-doc.ts): only design-system elements,
 * classes and attributes survive; only embedded raster images are kept; every
 * external URL, script, style block and event handler is dropped and reported.
 *
 * Malformed markup is repaired the way a browser would repair it (unclosed tags
 * are closed, stray end tags dropped) and each repair is reported. Output that
 * cannot be trusted — cut off, pages nested inside pages, or a page count that
 * changed — is refused with 422 so the caller can have the model redo it.
 */
import { ErrorCodes, parse, parseFragment, Tokenizer, TokenizerMode } from 'parse5';
import type { DefaultTreeAdapterTypes as PTree, TokenHandler } from 'parse5';
import { badRequest, unprocessable } from '../errors.js';
import { brandOf, type Brand } from '../design/brand.js';
import {
  DESIGN_CLASS_SET,
  normalizeDensity,
  normalizeFontStack,
  normalizeLayout,
  normalizeTheme,
  PAGE_MARKER,
  type DensityId,
  type FontStackId,
  type LayoutId,
  type Orientation,
  type PageKind,
  type ThemeId,
} from '../design/constants.js';
import { buildDocument, escapeText, plainText, type DocSpec, type PageSpec } from './page-doc.js';
import { DATA_IMAGE_PATTERN } from './images.js';

type PNode = PTree.Node;
type PElement = PTree.Element;
type Attr = { name: string; value: string };

/** Nodes after sanitising: plain data, serialised by this module only. */
export type SNode = { kind: 'el'; tag: string; attrs: Attr[]; children: SNode[] } | { kind: 'text'; text: string };

export interface Removal {
  /** 1-based page number; 0 = document level (outside every page). */
  page: number;
  /** Stable code, see README: `tag:<name>`, `unwrap:<name>`, `attr:<name>`, `url:<attr>`, `class:<name>`, ... */
  what: string;
  /** How many times it happened on that page. */
  count: number;
}

export interface SanitizedDoc {
  /** The canonical HTML: the same document `spec` describes. */
  html: string;
  spec: DocSpec;
  /** Everything that was dropped. */
  removed: Removal[];
  /** Everything that was repaired rather than dropped. */
  repaired: Removal[];
  /** Number of pages, identical to `spec.pages.length`. */
  pages: number;
}

const VOID_TAGS = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'param', 'source', 'track', 'wbr']);
const RAW_TEXT_TAGS = new Set(['script', 'style', 'textarea', 'title', 'xmp', 'iframe', 'noembed', 'noframes']);
const DOCUMENT_STRUCTURE_TAGS = new Set(['html', 'head', 'body']);
const FOREIGN_ROOTS = new Set(['svg', 'math']);
const DOCUMENT_TAGS = new Set(['html', 'body']);

/** Removed together with everything inside them. */
const REMOVE_TAGS = new Set([
  'script', 'style', 'noscript', 'noembed', 'noframes', 'template', 'title', 'head',
  'iframe', 'frame', 'frameset', 'object', 'embed', 'applet', 'param', 'portal',
  'svg', 'math', 'canvas', 'video', 'audio', 'source', 'track',
  'link', 'meta', 'base',
  'form', 'input', 'button', 'select', 'datalist', 'option', 'optgroup', 'textarea', 'output', 'keygen',
]);

/** Structural containers the design system has no element for: kept as a plain box. */
const CONTAINER_ALIAS: Readonly<Record<string, string>> = {
  section: 'div',
  article: 'div',
  main: 'div',
  aside: 'div',
  nav: 'div',
  center: 'div',
};

/** Elements the design system understands. */
const KEEP_TAGS = new Set([
  'header', 'footer', 'div', 'span', 'p', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
  'ul', 'ol', 'li', 'table', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td', 'caption',
  'img', 'figure', 'figcaption', 'br', 'hr', 'strong', 'b', 'em', 'i', 'u', 's', 'small', 'sup', 'sub', 'code',
  'blockquote', 'a', 'dl', 'dt', 'dd',
]);

/** Stray end tags worth telling the caller about; the rest is parser noise. */
const STRAY_REPORT_TAGS = new Set([
  'div', 'ul', 'ol', 'li', 'table', 'thead', 'tbody', 'tr', 'td', 'th', 'span', 'b', 'i', 'p', 'header', 'footer', 'figure',
  'h1', 'h2', 'h3', 'h4', 'h5', 'h6',
]);

const EOF_ERRORS = new Set<string>([
  ErrorCodes.eofBeforeTagName,
  ErrorCodes.eofInTag,
  ErrorCodes.eofInComment,
  ErrorCodes.eofInCdata,
  ErrorCodes.eofInDoctype,
  ErrorCodes.eofInScriptHtmlCommentLikeText,
  ErrorCodes.eofInElementThatCanContainOnlyText,
]);

const ID_PATTERN = /^[A-Za-z][A-Za-z0-9_-]{0,63}$/;
const PAGE_MARKER_LINE = /^[ \t]*--page--[ \t]*\r?$/m;
const ANCHOR_PATTERN = /^#[A-Za-z][A-Za-z0-9_-]{0,63}$/;
const BAR_HEIGHT_PATTERN = /^\s*height\s*:\s*(\d{1,3}(?:\.\d+)?)\s*%\s*$/i;
/** Deeper than this the tree is flattened to text rather than descended into. */
const MAX_DEPTH = 40;

function truncated(page: number, reason: string, extra: Record<string, unknown> = {}): never {
  throw unprocessable('TRUNCATED', 'the markup ends before it is complete; ask the model to output the whole document again', {
    page,
    reason,
    ...extra,
  });
}

class Reporter {
  readonly removed: Removal[] = [];
  readonly repaired: Removal[] = [];

  private add(list: Removal[], page: number, what: string, count: number): void {
    const hit = list.find((r) => r.page === page && r.what === what);
    if (hit) hit.count += count;
    else list.push({ page, what, count });
  }

  dropped(page: number, what: string, count = 1): void {
    this.add(this.removed, page, what, count);
  }

  fixed(page: number, what: string, count = 1): void {
    this.add(this.repaired, page, what, count);
  }
}

// ---- token scan -------------------------------------------------------------------

interface BalanceEvent {
  type: 'closed' | 'stray';
  tag: string;
  offset: number;
}

interface MarkupScan {
  /** Offsets of `<section class="... page ...">` start tags, in document order. */
  pageStarts: number[];
  events: BalanceEvent[];
  /** Tags still open at the end of the input. */
  open: string[];
  /** The first end-of-input parse error, i.e. the input stops inside markup. */
  eofError: string | null;
  /** Attributes of the first `<html>` and first `<body>` start tag. */
  documentAttrs: Attr[];
}

const isPageClass = (value: string): boolean => value.split(/\s+/).some((c) => c.toLowerCase() === 'page');

/**
 * Tokenises markup without building a tree and reports, in document order, every
 * tag that was implicitly closed and every end tag that had nothing to close.
 * Uses the spec tokenizer, so what it sees is what a browser sees.
 */
function scanMarkup(source: string): MarkupScan {
  const stack: string[] = [];
  const pageStarts: number[] = [];
  const events: BalanceEvent[] = [];
  const documentAttrs: Attr[] = [];
  const seenDocumentTags = new Set<string>();
  let foreignDepth = 0;
  let eofError: string | null = null;
  let tokenizer: Tokenizer | null = null;
  const offsetOf = (location: { startOffset: number } | null | undefined): number => location?.startOffset ?? 0;

  const handler: TokenHandler = {
    onComment(): void {},
    onDoctype(): void {},
    onCharacter(): void {},
    onNullCharacter(): void {},
    onWhitespaceCharacter(): void {},
    onEof(): void {},
    onParseError(error): void {
      if (!eofError && EOF_ERRORS.has(error.code)) eofError = error.code;
    },
    onStartTag(token): void {
      const tag = token.tagName;
      if (RAW_TEXT_TAGS.has(tag) && tokenizer) tokenizer.state = TokenizerMode.RAWTEXT;
      if (tag === 'section' && token.attrs.some((a) => a.name === 'class' && isPageClass(a.value))) {
        pageStarts.push(offsetOf(token.location));
      }
      if (DOCUMENT_TAGS.has(tag) && !seenDocumentTags.has(tag)) {
        seenDocumentTags.add(tag);
        documentAttrs.push(...token.attrs);
      }
      if (FOREIGN_ROOTS.has(tag) && !token.selfClosing) foreignDepth++;
      // Void elements never take a closing tag; in foreign content a trailing slash closes the element.
      if (VOID_TAGS.has(tag)) return;
      if (token.selfClosing && foreignDepth > 0) return;
      stack.push(tag);
    },
    onEndTag(token): void {
      const tag = token.tagName;
      if (RAW_TEXT_TAGS.has(tag) && tokenizer) tokenizer.state = TokenizerMode.DATA;
      const offset = offsetOf(token.location);
      let at = -1;
      for (let i = stack.length - 1; i >= 0; i--) {
        if (stack[i] === tag) {
          at = i;
          break;
        }
      }
      if (at < 0) {
        events.push({ type: 'stray', tag, offset });
        return;
      }
      for (let i = stack.length - 1; i > at; i--) events.push({ type: 'closed', tag: stack[i] ?? '', offset });
      stack.length = at;
      if (FOREIGN_ROOTS.has(tag)) foreignDepth = Math.max(0, foreignDepth - 1);
    },
  };
  tokenizer = new Tokenizer({ sourceCodeLocationInfo: true }, handler);
  tokenizer.write(source, true);
  return { pageStarts, events, open: stack, eofError, documentAttrs };
}

const reportable = (event: BalanceEvent): boolean => event.type === 'closed' || STRAY_REPORT_TAGS.has(event.tag);
const repairCode = (event: BalanceEvent): string => (event.type === 'stray' ? `stray-end:${event.tag}` : `closed:${event.tag}`);

// ---- element-level sanitising ---------------------------------------------------

interface ParentInfo {
  tag: string;
  classes: ReadonlySet<string>;
}

interface WalkContext {
  page: number;
  reporter: Reporter;
  unwrapped: Map<string, number>;
}

const matching = (value: string | null | undefined, pattern: RegExp): string | null => {
  const text = (value ?? '').trim();
  return pattern.test(text) ? text : null;
};

/** The attributes of a kept element that may stay, everything else is dropped and reported. */
function sanitizeAttributes(attrs: Attr[], tag: string, parent: ParentInfo, ctx: WalkContext): Attr[] {
  const out: Attr[] = [];
  const classes: string[] = [];
  const seen = new Set<string>();
  for (const attr of attrs) {
    const name = attr.name.toLowerCase();
    if (seen.has(name)) continue;
    seen.add(name);
    const value = attr.value;
    let keep: string | null = null;
    if (name === 'class') {
      for (const cls of value.split(/\s+/).filter(Boolean)) {
        if (DESIGN_CLASS_SET.has(cls)) classes.push(cls);
        else ctx.reporter.dropped(ctx.page, `class:${cls.slice(0, 40)}`);
      }
      continue;
    } else if (name === 'id' || name === 'data-toc-ref') {
      keep = matching(value, ID_PATTERN);
    } else if (name === 'data-theme') {
      keep = normalizeTheme(value);
    } else if (name === 'data-layout') {
      keep = normalizeLayout(value);
    } else if (name === 'data-page') {
      keep = matching(value, /^\d{1,6}$/);
    } else if (name === 'data-title') {
      keep = plainText(value).slice(0, 200) || null;
    } else if (tag === 'img' && name === 'src') {
      const match = DATA_IMAGE_PATTERN.exec(value.replace(/\s+/g, ''));
      if (match) {
        const type = (match[1] ?? 'png').toLowerCase();
        keep = `data:image/${type === 'jpg' ? 'jpeg' : type};base64,${match[2] ?? ''}`;
      } else {
        ctx.reporter.dropped(ctx.page, 'url:src');
      }
    } else if (tag === 'img' && name === 'alt') {
      keep = plainText(value).slice(0, 300);
    } else if (tag === 'img' && (name === 'width' || name === 'height')) {
      keep = matching(value, /^\d{1,5}$/);
    } else if (tag === 'a' && name === 'href') {
      keep = matching(value, ANCHOR_PATTERN);
      if (!keep) ctx.reporter.dropped(ctx.page, 'url:href');
    } else if ((tag === 'td' || tag === 'th') && (name === 'colspan' || name === 'rowspan')) {
      keep = matching(value, /^([1-9]|[1-4]\d|50)$/);
    } else if ((tag === 'ol' && name === 'start') || (tag === 'li' && name === 'value')) {
      keep = matching(value, /^-?\d{1,7}$/);
    } else if (name === 'style') {
      // The one inline style the design system uses: the height of a chart bar.
      const match = BAR_HEIGHT_PATTERN.exec(value);
      if (tag === 'i' && parent.tag === 'div' && parent.classes.has('bar') && match && Number(match[1]) <= 100) {
        keep = `height:${match[1]}%`;
      } else {
        ctx.reporter.dropped(ctx.page, 'attr:style');
      }
    } else {
      ctx.reporter.dropped(ctx.page, `attr:${name.replace(/[^a-zA-Z0-9_:.-]/g, '').slice(0, 40)}`);
    }
    if (keep !== null) out.push({ name, value: keep });
  }
  if (classes.length) out.unshift({ name: 'class', value: [...new Set(classes)].join(' ') });
  return out;
}

/** Children of anything that can hold nodes: elements, the document and fragments. */
const childNodesOf = (node: PNode): PNode[] => ('childNodes' in node ? (node.childNodes) : []);
const isElement = (node: PNode): node is PElement => 'tagName' in node && node.nodeName === node.tagName;
/** Parent node or null; the document itself has none. */
const parentOf = (node: PNode): PNode | null => ('parentNode' in node ? ((node.parentNode ?? null)) : null);
const childrenOf = (node: PNode): PNode[] => childNodesOf(node);

function sanitizeChildren(nodes: PNode[], parent: ParentInfo, ctx: WalkContext, depth: number): SNode[] {
  const out: SNode[] = [];
  for (const node of nodes) {
    if (node.nodeName === '#text') {
      const value = (node as PTree.TextNode).value;
      if (value) out.push({ kind: 'text', text: value });
      continue;
    }
    if (node.nodeName === '#comment') {
      ctx.reporter.dropped(ctx.page, 'comment');
      continue;
    }
    if (!isElement(node)) {
      ctx.reporter.dropped(ctx.page, 'doctype');
      continue;
    }
    const tag = node.tagName.toLowerCase();
    const children = childrenOf(node);
    // The service's own stylesheet is replaced, not reported as model-written content.
    if (tag === 'style' && node.attrs.some((a) => a.name === 'id' && a.value === 'ds-style')) continue;
    if (REMOVE_TAGS.has(tag)) {
      ctx.reporter.dropped(ctx.page, `tag:${tag}`);
      continue;
    }
    const keptTag = KEEP_TAGS.has(tag) ? tag : (CONTAINER_ALIAS[tag] ?? null);
    if (!keptTag) {
      // Not part of the design system: the box goes, its content stays.
      ctx.unwrapped.set(tag, (ctx.unwrapped.get(tag) ?? 0) + 1);
      out.push(...sanitizeChildren(children, parent, ctx, depth));
      continue;
    }
    if (depth >= MAX_DEPTH) {
      // Pathological nesting: keep the words, drop the boxes.
      const text = plainText(textOfPNodes([node]));
      if (text) out.push({ kind: 'text', text });
      continue;
    }
    const attrs = sanitizeAttributes(node.attrs, keptTag, parent, ctx);
    // An image whose source was not an embedded one has nothing left to show.
    if (keptTag === 'img' && !attrs.some((a) => a.name === 'src')) continue;
    const classes = new Set((attrs.find((a) => a.name === 'class')?.value ?? '').split(' ').filter(Boolean));
    out.push({
      kind: 'el',
      tag: keptTag,
      attrs,
      children: sanitizeChildren(children, { tag: keptTag, classes }, ctx, depth + 1),
    });
  }
  return out;
}

function textOfPNodes(nodes: PNode[]): string {
  let text = '';
  for (const node of nodes) {
    if (node.nodeName === '#text') text += (node as PTree.TextNode).value;
    else text += textOfPNodes(childrenOf(node));
  }
  return text;
}

function serializeNodes(nodes: SNode[]): string {
  let html = '';
  for (const node of nodes) {
    if (node.kind === 'text') {
      html += escapeText(node.text);
      continue;
    }
    html += `<${node.tag}`;
    for (const attr of node.attrs) html += ` ${attr.name}="${escapeText(attr.value).replace(/"/g, '&quot;')}"`;
    html += '>';
    if (VOID_TAGS.has(node.tag)) continue;
    html += serializeNodes(node.children);
    html += `</${node.tag}>`;
  }
  return html;
}

type SElement = Extract<SNode, { kind: 'el' }>;

function findElement(nodes: SNode[], test: (el: SElement) => boolean): SElement | null {
  for (const node of nodes) {
    if (node.kind !== 'el') continue;
    if (test(node)) return node;
    const hit = findElement(node.children, test);
    if (hit) return hit;
  }
  return null;
}

const classOf = (el: SElement): string[] => (el.attrs.find((a) => a.name === 'class')?.value ?? '').split(' ').filter(Boolean);
const hasClass = (nodes: SNode[], name: string): boolean => findElement(nodes, (el) => classOf(el).includes(name)) !== null;
const hasTag = (nodes: SNode[], tag: string): boolean => findElement(nodes, (el) => el.tag === tag) !== null;

function textOfSNodes(nodes: SNode[]): string {
  return nodes
    .map((node) => (node.kind === 'text' ? node.text : node.tag === 'br' ? ' ' : textOfSNodes(node.children)))
    .join('');
}

/** Page title for manifests: the first heading, else nothing. */
function headingOf(nodes: SNode[]): string {
  for (const level of ['h1', 'h2', 'h3']) {
    const heading = findElement(nodes, (el) => el.tag === level);
    if (heading) return plainText(textOfSNodes([heading])).slice(0, 120);
  }
  return '';
}

/** Layout the page's own content implies, when nobody named one. */
function inferLayout(nodes: SNode[], kind: PageKind): LayoutId {
  if (kind === 'document') return hasClass(nodes, 'toc') ? 'toc' : 'flow';
  if (hasClass(nodes, 'toc')) return 'toc';
  if (hasClass(nodes, 'stats')) return 'stats';
  if (hasClass(nodes, 'bars')) return 'chart';
  if (hasClass(nodes, 'arch')) return 'architecture';
  if (hasClass(nodes, 'compare')) return 'compare';
  if (hasClass(nodes, 'steps')) return hasClass(nodes, 'vertical') ? 'timeline' : 'process';
  if (hasTag(nodes, 'table')) return 'table';
  if (hasTag(nodes, 'img')) return 'image-text';
  if (hasClass(nodes, 'cols')) return 'two-column';
  return 'bullets';
}

// ---- document-level settings ------------------------------------------------------

interface DocumentMeta {
  kind: PageKind;
  theme: ThemeId;
  density: DensityId;
  fonts: FontStackId;
  paginated: boolean;
  title: string;
  /** Brand colours in place of the theme's accents; only what reads as two `#RRGGBB` colours is taken. */
  brand?: Brand;
  /** Set where the document asks for its pages turned to A4 landscape. */
  orientation?: Orientation;
}

const DEFAULT_META: DocumentMeta = { kind: 'slides', theme: 'navy', density: 'normal', fonts: 'sans', paginated: false, title: '' };

function readDocumentAttrs(attrs: Attr[], base: DocumentMeta): DocumentMeta {
  const meta: DocumentMeta = { ...base };
  for (const attr of attrs) {
    if (attr.name === 'data-kind' && (attr.value === 'slides' || attr.value === 'document')) meta.kind = attr.value;
    else if (attr.name === 'data-theme') meta.theme = normalizeTheme(attr.value) ?? meta.theme;
    else if (attr.name === 'data-density') meta.density = normalizeDensity(attr.value) ?? meta.density;
    else if (attr.name === 'data-fonts') meta.fonts = normalizeFontStack(attr.value) ?? meta.fonts;
    else if (attr.name === 'data-paginated') meta.paginated = meta.paginated || attr.value === 'true';
    else if (attr.name === 'data-title') meta.title = plainText(attr.value).slice(0, 200);
    else if (attr.name === 'data-brand') meta.brand = brandOf(attr.value) ?? meta.brand;
    else if (attr.name === 'data-orientation' && attr.value === 'landscape') meta.orientation = 'landscape';
  }
  return meta;
}

// ---- pages ------------------------------------------------------------------------

interface PageDraft {
  spec: PageSpec;
  /** Header and footer content the model wrote itself, already sanitised. */
  ownHeader: SNode[];
  ownFooter: SNode[];
  /** Text of a `<title>` element found on this page. */
  titleTag: string;
}

function draftPage(nodes: PNode[], sectionAttrs: Attr[], pageNumber: number, kind: PageKind, reporter: Reporter): PageDraft {
  const ctx: WalkContext = { page: pageNumber, reporter, unwrapped: new Map() };
  const classAttr = sectionAttrs.find((a) => a.name === 'class')?.value ?? '';
  const declaredLayout = normalizeLayout(sectionAttrs.find((a) => a.name === 'data-layout')?.value);

  // Only `page` and `cover` mean anything on a page; other classes are dropped like anywhere else.
  const cover = declaredLayout === 'cover' || classAttr.split(/\s+/).some((c) => c.toLowerCase() === 'cover');
  for (const cls of classAttr.split(/\s+/).filter((c) => c && !['page', 'cover'].includes(c.toLowerCase()))) {
    reporter.dropped(pageNumber, `class:${cls.slice(0, 40)}`);
  }

  const headerNodes: PNode[] = [];
  const footerNodes: PNode[] = [];
  const bodyNodes: PNode[] = [];
  let titleTag = '';
  for (const node of nodes) {
    const element = isElement(node) ? node : null;
    const tag = element ? element.tagName : '';
    // The page-body wrapper is written by this service itself; its children are the content.
    const isBodyWrapper = tag === 'div' && !!element && element.attrs.some((a) => a.name === 'class' && a.value.split(/\s+/).includes('page-body'));
    if (tag === 'title') {
      if (!titleTag) titleTag = plainText(textOfPNodes(childrenOf(node))).slice(0, 200);
    } else if (tag === 'header') headerNodes.push(...childrenOf(node));
    else if (tag === 'footer') footerNodes.push(...childrenOf(node));
    else if (isBodyWrapper) bodyNodes.push(...childrenOf(node));
    else bodyNodes.push(node);
  }

  const body = sanitizeChildren(bodyNodes, { tag: 'div', classes: new Set(['page-body']) }, ctx, 0);
  const keptSectionAttrs = sanitizeAttributes(
    sectionAttrs.filter((a) => a.name !== 'class' && a.name !== 'data-page'),
    'section',
    { tag: 'body', classes: new Set() },
    ctx,
  );
  const theme = normalizeTheme(keptSectionAttrs.find((a) => a.name === 'data-theme')?.value);
  const layout: LayoutId = cover
    ? 'cover'
    : (declaredLayout ?? inferLayout(body, kind));
  const title = plainText(keptSectionAttrs.find((a) => a.name === 'data-title')?.value ?? '').slice(0, 200) || headingOf(body);

  for (const [tag, count] of ctx.unwrapped) reporter.dropped(pageNumber, `unwrap:${tag}`, count);

  return {
    spec: { layout, cover, theme, title, header: null, body: serializeNodes(body), footer: null },
    ownHeader: cover ? [] : sanitizeChildren(headerNodes, { tag: 'header', classes: new Set(['page-head']) }, ctx, 0),
    ownFooter: cover ? [] : sanitizeChildren(footerNodes, { tag: 'footer', classes: new Set(['page-foot']) }, ctx, 0),
    titleTag,
  };
}

/** A chunk has no `<section>` wrapper: its first element may still say it is a cover. */
function chunkIsCover(nodes: PNode[]): boolean {
  const first = nodes.find(isElement);
  return !!first && (first.tagName.toLowerCase() === 'section' || first.tagName === 'div') &&
    (first.attrs.some((a) => a.name === 'class' && a.value.split(/\s+/).includes('cover')) ||
      normalizeLayout(first.attrs.find((a) => a.name === 'data-layout')?.value) === 'cover');
}

/** Adds the running header and footer the model did not write itself. */
function addChrome(drafts: PageDraft[], meta: DocumentMeta): void {
  const total = drafts.length;
  drafts.forEach((draft, i) => {
    const { spec } = draft;
    if (spec.cover) return;
    // An unpaginated document has no physical pages yet: the paginator adds header and footer.
    if (meta.kind === 'document' && !meta.paginated) return;
    spec.header = draft.ownHeader.length
      ? `<header class="page-head">${serializeNodes(draft.ownHeader)}</header>`
      : meta.title
        ? `<header class="page-head"><span class="page-head-title">${escapeText(meta.title)}</span></header>`
        : null;
    spec.footer = draft.ownFooter.length
      ? `<footer class="page-foot">${serializeNodes(draft.ownFooter)}</footer>`
      : meta.kind === 'document'
        ? `<footer class="page-foot"><span class="page-num">第 ${i + 1} 页 · 共 ${total} 页</span></footer>`
        : `<footer class="page-foot"><span class="page-num">${i + 1} / ${total}</span></footer>`;
  });
}

/**
 * Document title: the name declared for the whole page set (`data-title` on the
 * html element, which a caller sends when its own `<title>` would only repeat a
 * page's), else an explicit `<title>`, else the cover's heading. A page of the
 * content never names the document: the title runs above every page, and the
 * heading of the first one is wrong on all the others.
 */
function resolveTitle(declared: string, named: string, drafts: PageDraft[]): string {
  const cover = drafts.find((draft) => draft.spec.cover);
  return (named || declared || cover?.spec.title || '').slice(0, 200);
}

const isPageSection = (el: PElement): boolean => el.tagName === 'section' && el.attrs.some((a) => a.name === 'class' && isPageClass(a.value));

/** Re-parses the output and refuses it unless the page count is what went in. */
function assertPageCount(html: string, expected: number): void {
  const count = countPages(html);
  if (count !== expected) {
    throw unprocessable('PAGE_COUNT_MISMATCH', 'the repaired markup does not have the same number of pages as the input', {
      expected,
      actual: count,
    });
  }
}

function finish(drafts: PageDraft[], meta: DocumentMeta, reporter: Reporter, declaredTitle: string): SanitizedDoc {
  meta.title = resolveTitle(declaredTitle, meta.title, drafts);
  addChrome(drafts, meta);
  const spec: DocSpec = {
    kind: meta.kind,
    theme: meta.theme,
    density: meta.density,
    fonts: meta.fonts,
    title: meta.title,
    paginated: meta.paginated,
    ...(meta.brand ? { brand: meta.brand } : {}),
    ...(meta.orientation ? { orientation: meta.orientation } : {}),
    pages: drafts.map((draft) => draft.spec),
  };
  const html = buildDocument(spec);
  assertPageCount(html, drafts.length);
  return { html, spec, removed: reporter.removed, repaired: reporter.repaired, pages: drafts.length };
}

// ---- input shapes -----------------------------------------------------------------

/** Every page is a `<section class="page">`. */
function fromSections(html: string, scan: MarkupScan): SanitizedDoc {
  if (scan.eofError) truncated(0, `output stops inside markup (${scan.eofError})`);
  const reporter = new Reporter();
  const document = parse(html, { sourceCodeLocationInfo: true });
  const htmlElement = (document.childNodes as PNode[]).find((node) => node.nodeName === 'html') as PElement | undefined;
  const bodyElement = (htmlElement?.childNodes as PNode[] | undefined)?.find((node) => node.nodeName === 'body') as PElement | undefined;
  let meta = readDocumentAttrs(htmlElement?.attrs ?? [], DEFAULT_META);
  if (bodyElement) meta = readDocumentAttrs(bodyElement.attrs, meta);
  let declaredTitle = '';
  const found: PElement[] = [];
  const ancestorsOfPages = new Set<PElement>();

  const collect = (node: PNode): number => {
    // Returns how many page sections were found at or below this node. Pages are
    // descended into as well so that a page nested inside another is still seen.
    const tag = isElement(node) ? node.tagName.toLowerCase() : '';
    let pages = 0;
    if (isElement(node) && isPageSection(node)) {
      found.push(node);
      pages = 1;
    }
    for (const child of childNodesOf(node)) pages += collect(child);
    if (isElement(node) && pages > 0) ancestorsOfPages.add(node);
    if (tag === 'head') {
      for (const child of childNodesOf(node)) {
        if (!isElement(child)) continue;
        const childTag = child.tagName.toLowerCase();
        // The charset declaration is harmless and is written by this service itself.
        const isCharset = childTag === 'meta' && child.attrs.some((a) => a.name === 'charset' || (a.name === 'http-equiv' && /^content-type$/i.test(a.value.trim())));
        if (childTag === 'title' || isCharset || (childTag === 'style' && child.attrs.some((a) => a.name === 'id' && a.value === 'ds-style'))) {
          if (childTag === 'title') declaredTitle ||= plainText(textOfPNodes(childrenOf(child))).slice(0, 200);
          continue;
        }
        reporter.dropped(0, `tag:${childTag}`);
      }
    }
    return pages;
  };
  collect(document);

  if (found.length === 0) throw unprocessable('EMPTY', 'the markup contains no pages');
  for (const page of found) {
    let inside: PElement | null = null;
    for (let node = parentOf(page); node; node = parentOf(node)) {
      if (isElement(node) && isPageSection(node)) inside = node;
    }
    if (inside) {
      throw unprocessable('NESTED_PAGES', 'a page is opened inside another page; every page must be closed before the next starts', {
        page: found.indexOf(inside) + 1,
      });
    }
  }

  // Anything outside the pages (the model's prose around them) is dropped, never rendered.
  // Page marker lines between page sections are separators, not content.
  let outside = 0;
  const countOutside = (node: PNode): void => {
    if (!isElement(node)) {
      if (node.nodeName === '#text') {
        const value = (node).value;
        if (/\S/.test(value) && value.trim() !== PAGE_MARKER) outside++;
      }
      for (const child of childNodesOf(node)) countOutside(child);
      return;
    }
    if (isPageSection(node)) return;
    const tag = node.tagName.toLowerCase();
    if (ancestorsOfPages.has(node) || tag === 'html' || tag === 'body') {
      for (const child of node.childNodes as PNode[]) countOutside(child);
      return;
    }
    if (tag !== 'head' && /\S/.test(textOfPNodes(childrenOf(node)))) outside++;
  };
  countOutside(document);
  if (outside) reporter.dropped(0, 'content-outside-pages', outside);

  const drafts = found.map((page, i) => {
    if (i === found.length - 1 && !page.sourceCodeLocation?.endTag) truncated(i + 1, 'the last page is never closed');
    const draft = draftPage(childrenOf(page), page.attrs, i + 1, meta.kind, reporter);
    if (!declaredTitle) declaredTitle = draft.titleTag;
    return draft;
  });

  // Repairs are attributed to the page whose source range (closing tag included) contains them.
  const rangeOf = (i: number): [number, number] => {
    const location = found[i]?.sourceCodeLocation;
    const start = location?.startTag?.endOffset ?? 0;
    const end = location?.endTag ? location.endTag.endOffset : html.length;
    return [start, end];
  };
  for (const event of scan.events) {
    if (!reportable(event)) continue;
    const page = found.findIndex((_, i) => {
      const [start, end] = rangeOf(i);
      return event.offset >= start && event.offset < end;
    });
    if (page >= 0) reporter.fixed(page + 1, repairCode(event));
  }
  return finish(drafts, meta, reporter, declaredTitle);
}

/** Pages separated by `--page--` lines, or a single chunk when there is no marker. */
function fromChunks(html: string, scan: MarkupScan): SanitizedDoc {
  const reporter = new Reporter();
  const meta = readDocumentAttrs(scan.documentAttrs, DEFAULT_META);
  const drafts: PageDraft[] = [];
  // Fragments are parsed as the children of a <div>, i.e. as page content rather than as a document.
  const context = findFirstElement(parse('<div></div>'), 'div');
  const chunks = html.split(PAGE_MARKER_LINE);

  chunks.forEach((chunk, i) => {
    const last = i === chunks.length - 1;
    if (!chunk.trim()) {
      reporter.dropped(i + 1, 'blank-page');
      return;
    }
    const pageNumber = drafts.length + 1;
    const balance = scanMarkup(chunk);
    if (balance.eofError && last) truncated(pageNumber, `output stops inside markup (${balance.eofError})`);
    const open = balance.open.filter((tag) => !DOCUMENT_STRUCTURE_TAGS.has(tag));
    if (last && open.length) {
      truncated(pageNumber, 'output ends with tags still open', { unclosed: [...new Set(open)].slice(0, 12) });
    }
    const fragment = context ? parseFragment(context, chunk, {}) : parseFragment(chunk);
    let nodes = fragment.childNodes as PNode[];
    if (balance.eofError && !last) {
      // A tag cut in half in the middle of the document would otherwise show up as text.
      nodes = cutBrokenTail(nodes);
      reporter.fixed(pageNumber, 'broken-tag');
    }
    for (const event of balance.events) if (reportable(event)) reporter.fixed(pageNumber, repairCode(event));

    const draft = draftPage(nodes, [], pageNumber, meta.kind, reporter);
    if (chunkIsCover(nodes)) {
      draft.spec.cover = true;
      draft.spec.layout = 'cover';
      draft.ownHeader = [];
      draft.ownFooter = [];
    }
    drafts.push(draft);
  });

  if (drafts.length === 0) throw unprocessable('EMPTY', 'the markup contains no pages with content');
  const declaredTitle = drafts.map((draft) => draft.titleTag).find(Boolean) ?? '';
  return finish(drafts, meta, reporter, declaredTitle);
}

/** Drops the half-written tag a page ends with. */
function cutBrokenTail(nodes: PNode[]): PNode[] {
  const last = nodes.at(-1);
  if (!last || last.nodeName !== '#text') return nodes;
  const value = (last as PTree.TextNode).value;
  const at = value.lastIndexOf('<');
  if (at < 0) return nodes;
  const text: PTree.TextNode = { nodeName: '#text', value: value.slice(0, at), parentNode: null };
  return [...nodes.slice(0, -1), text];
}

/**
 * Pages written as HTML but wrapped in JSON, the way models often answer even when
 * asked for plain markup: `{ "theme": "navy", "slides": [{ "cls": "cover", "html":
 * "<h1>…</h1>" }, …] }`. Returns the same pages as markup, or null when the text is
 * not that shape. Every slide has to be an object whose HTML holds at least one
 * tag: a deck of bare sentences or of template-content slides is something else.
 */
export function htmlJsonToMarkup(source: string): string | null {
  const text = source.trim();
  if (!text.startsWith('{')) return null;
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }
  if (!isPlainRecord(value) || !Array.isArray(value.slides)) return null;
  const pages: string[] = [];
  for (const slide of value.slides) {
    if (!isPlainRecord(slide) || typeof slide.html !== 'string') return null;
    // A page with nothing in it has nothing to show.
    if (!slide.html.trim()) continue;
    if (!/<[a-z][^>]*>/i.test(slide.html)) return null;
    pages.push(`<section class="page${typeof slide.cls === 'string' && /cover/i.test(slide.cls) ? ' cover' : ''}">${slide.html}</section>`);
  }
  if (!pages.length) return null;
  const theme = normalizeTheme(value.theme);
  return (theme ? `<html data-theme="${theme}"><body>\n` : '<html><body>\n') + pages.join('\n') + '\n</body></html>';
}

const isPlainRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value);

/**
 * Sanitises and repairs model-written pages. Throws ServiceError 400/422.
 * Loads nothing: pure string in, string out.
 */
export function sanitizeDocument(html: unknown): SanitizedDoc {
  if (typeof html !== 'string') throw badRequest('INVALID_HTML', 'html must be a string');
  if (!html.trim()) throw unprocessable('EMPTY', 'html is empty');
  const raw = html.charCodeAt(0) === 0xfeff ? html.slice(1) : html;
  const source = htmlJsonToMarkup(raw) ?? raw;
  const scan = scanMarkup(source);
  if (scan.pageStarts.length > 0) return fromSections(source, scan);
  return fromChunks(source, scan);
}

/** Number of pages in a page document, without validating it. */
export function countPages(html: string): number {
  let count = 0;
  const visit = (node: PNode): void => {
    if (isElement(node) && isPageSection(node)) {
      count++;
      return;
    }
    for (const child of childNodesOf(node)) visit(child);
  };
  visit(parse(html));
  return count;
}

function findFirstElement(node: PNode, tagName: string): PElement | null {
  if (isElement(node) && node.tagName === tagName) return node;
  for (const child of childNodesOf(node)) {
    const hit = findFirstElement(child, tagName);
    if (hit) return hit;
  }
  return null;
}

/** Exposed for tests: the scan and the element walk are where the security guarantees live. */
export const sanitizeInternals = { scanMarkup, sanitizeChildren, serializeNodes, DATA_IMAGE_PATTERN };
