/**
 * The render contract: request parsing and the manifest schema. Field names are
 * snake_case because the manifest is read by other services.
 */
import { badRequest } from '../errors.js';

export const RENDER_FORMATS = ['pptx', 'pptx-images', 'docx', 'pdf'] as const;
export type RenderFormat = (typeof RENDER_FORMATS)[number];

export const DEFAULT_DPI = 96;
export const MIN_DPI = 48;
export const MAX_DPI = 300;
/** More pages than this in one job is refused before anything reaches the browser. */
export const MAX_PAGES = 200;

export interface RenderRequest {
  html: unknown;
  formats?: unknown;
  dpi?: unknown;
  screenshot?: unknown;
  fit_pages?: unknown;
  /** True has a deck of slides re-laid where it reads as one list after another, without a model; see the manifest's `relaid`. */
  vary?: unknown;
}

export interface ParsedRenderRequest {
  html: string;
  /** Requested formats, deduplicated, in request order. */
  formats: RenderFormat[];
  dpi: number;
  screenshot: boolean;
  /** The number of pages a document is to be printed as exactly; null when it prints as it comes. */
  fitPages: number | null;
  /** Whether a deck that reads as one list after another is laid out differently where its content allows. */
  vary: boolean;
}

/** A page the service laid out differently, without asking a model, because the deck read as one list after another. Its words are the same. */
export interface Relaid {
  /** 1-based page number, the same as everywhere in the service. */
  page: number;
  from: string;
  to: string;
  /** What was done and why, in Chinese. */
  why: string;
}

/** A page-shaped file as it reads back after it was built: the box of its pages, in CSS px. */
export interface Printed {
  format: 'pdf' | 'docx';
  /** How many pages the file has; a Word file is paginated by Word itself and names none. */
  pages?: number;
  width: number;
  height: number;
}

export interface ManifestPage {
  /** 1-based. */
  index: number;
  layout: string;
  title: string;
  cover: boolean;
  /** `pages/NNN.png`, or null when screenshots were not requested. */
  file: string | null;
  /** Page box in CSS px. */
  width: number;
  height: number;
  /** Visible characters outside the running header and footer. */
  chars: number;
  /** `chars` divided by the density limit of the page kind: 1 means at the limit. */
  density: number;
  overflows: Array<{ selector: string; text: string; by: number; kind: string }>;
  overlaps: Array<{ a: string; b: string; aText: string; bText: string; w: number; h: number; kind: string }>;
  has: { image: boolean; table: boolean; chart: boolean; cards: boolean };
  empty: boolean;
  /** True when a text slot on the page shows a raw JSON/JS object; the excerpt is in the matching health issue. */
  raw_json: boolean;
  /** Set when this page could not be measured or captured. The page is still exported. */
  error: string | null;
}

export type IssueCode =
  | 'OVERFLOW'
  | 'OVERLAP'
  | 'TOO_DENSE'
  | 'EMPTY_PAGE'
  | 'RAW_JSON'
  | 'TINY_TEXT'
  | 'TEXT_ONLY'
  | 'PAGE_FAILED'
  | 'CAPTURE_FAILED'
  | 'PAGE_TOO_TALL'
  | 'UNPLACED_CONTENT'
  | 'NETWORK_BLOCKED'
  | 'SANITIZER_REMOVED'
  | 'SANITIZER_REPAIRED'
  | 'PAGINATED'
  | 'PDF_PAGE_COUNT'
  | 'MONOTONOUS'
  | 'FILE_INVALID'
  | 'PAGE_FIT'
  | 'PAGE_COUNT'
  | 'PDF_PAGE_SIZE'
  | 'SAME_TITLE';

export type Severity = 'error' | 'warning' | 'info';

export interface HealthIssue {
  /** 1-based page number; 0 = the whole document. */
  page: number;
  code: IssueCode;
  detail: string;
  severity: Severity;
  /** The pages a remark on the whole deck is read off, 1-based, where it has them: `SAME_TITLE` names the pages that share a title. */
  pages?: number[];
}

export interface Manifest {
  kind: 'slides' | 'document';
  /** The page box as the browser measured it on the first page, in CSS px, rounded. */
  page_size: { width: number; height: number };
  pages: ManifestPage[];
  health: { ok: boolean; issues: HealthIssue[] };
  /** Only formats with a page count verified in the exported bytes report pages. */
  files: Array<{ format: string; path: string; bytes: number; pages?: number }>;
  /** What was laid out differently without a model, only where something was (rendered with `vary`). */
  relaid?: Relaid[];
  /** The PDF and the Word file as they read back: the box of their pages in CSS px, and how many the PDF has. */
  printed?: Printed[];
  /** What sanitising dropped: `{ page, what, count }`, page 0 = document level. */
  removed: Array<{ page: number; what: string; count: number }>;
  /** What sanitising repaired rather than dropped. */
  repaired: Array<{ page: number; what: string; count: number }>;
  /** Requests the browser refused while loading (should be empty after sanitising). */
  blocked: string[];
  /** What was done to print a document as exactly `fit_pages` pages; absent when no count was asked for. */
  fit?: { pages: number; scale: number; fitted: boolean } | null;
  thresholds: { char_limit: number; min_font_px: number; empty_page_chars: number };
  timings_ms: Record<string, number>;
  service_version: string;
}

export const pageFile = (index: number): string => `pages/${String(index).padStart(3, '0')}.png`;

/** Validates a render request. Every violation is a 400 with a stable code. */
export function parseRenderRequest(request: RenderRequest): ParsedRenderRequest {
  if (typeof request.html !== 'string' || !request.html.trim()) throw badRequest('INVALID_HTML', 'html must be a non-empty string');
  const formats: RenderFormat[] = [];
  if (request.formats !== undefined) {
    if (!Array.isArray(request.formats)) throw badRequest('INVALID_FORMATS', 'formats must be an array');
    for (const format of request.formats) {
      if (typeof format !== 'string' || !(RENDER_FORMATS as readonly string[]).includes(format)) {
        throw badRequest('INVALID_FORMATS', `unknown format ${JSON.stringify(format) ?? ''}`, { allowed: RENDER_FORMATS });
      }
      if (!formats.includes(format as RenderFormat)) formats.push(format as RenderFormat);
    }
  }
  if (!formats.length) throw badRequest('INVALID_FORMATS', 'at least one format is required', { allowed: RENDER_FORMATS });

  let dpi = DEFAULT_DPI;
  if (request.dpi !== undefined && request.dpi !== null) {
    if (typeof request.dpi !== 'number' || !Number.isInteger(request.dpi) || request.dpi < MIN_DPI || request.dpi > MAX_DPI) {
      throw badRequest('INVALID_DPI', `dpi must be an integer from ${MIN_DPI} to ${MAX_DPI}`);
    }
    dpi = request.dpi;
  }
  let screenshot = true;
  if (request.screenshot !== undefined && request.screenshot !== null) {
    if (typeof request.screenshot !== 'boolean') throw badRequest('INVALID_SCREENSHOT', 'screenshot must be a boolean');
    screenshot = request.screenshot;
  }
  let fitPages: number | null = null;
  if (request.fit_pages !== undefined && request.fit_pages !== null) {
    if (typeof request.fit_pages !== 'number' || !Number.isInteger(request.fit_pages) || request.fit_pages < 1 || request.fit_pages > MAX_PAGES) {
      throw badRequest('INVALID_FIT_PAGES', `fit_pages must be an integer from 1 to ${MAX_PAGES}`);
    }
    fitPages = request.fit_pages;
  }
  let vary = false;
  if (request.vary !== undefined && request.vary !== null) {
    if (typeof request.vary !== 'boolean') throw badRequest('INVALID_VARY', 'vary must be a boolean');
    vary = request.vary;
  }
  return { html: request.html, formats, dpi, screenshot, fitPages, vary };
}
