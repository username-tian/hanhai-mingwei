/**
 * Shared test helpers: one browser for every test file that needs one, small
 * readers for ZIP / OOXML / PNG output, fixture loading and log capture.
 *
 * No test installs a browser. When none is found on the machine, the browser
 * tests fail with the reason instead of being skipped, so a green run always
 * means the real thing ran.
 */
import { execFile } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { promisify } from 'node:util';
import { strFromU8, unzipSync } from 'fflate';
import { BrowserManager } from '../src/browser/manager.js';
import { readProcessRows } from '../src/browser/memory.js';
import { pickBrowserPath } from '../src/config.js';
import { describeError } from '../src/errors.js';

const execFileP = promisify(execFile);

let shared: BrowserManager | null = null;

/** The headless browser the tests share. Created on first use, stopped by `stopTestBrowser`. */
export function testBrowser(): BrowserManager {
  if (!shared) {
    let path: string;
    try {
      path = pickBrowserPath(null);
    } catch (err) {
      throw new Error(`a browser test needs a local Chromium-based browser and none was found; tests install nothing: ${describeError(err)}`, { cause: err });
    }
    shared = new BrowserManager({ browserPath: path, noSandbox: false, idleStopSeconds: 0, maxJobs: 0 });
  }
  return shared;
}

export async function stopTestBrowser(): Promise<void> {
  const browser = shared;
  shared = null;
  if (browser) await browser.shutdown();
}

export type ZipEntries = Record<string, Uint8Array>;

export const readZip = (bytes: Uint8Array): ZipEntries => unzipSync(bytes);

export const xmlText = (bytes: Uint8Array): string => strFromU8(bytes);

export const decodeXml = (text: string): string =>
  text.replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&apos;/g, "'").replace(/&amp;/g, '&');

const byNumber = (name: string): number => Number(/\d+(?=\.xml$)/.exec(name)?.[0] ?? 0);

/** `ppt/slides/slideN.xml` in presentation order. */
export const slideFiles = (zip: ZipEntries): string[] => Object.keys(zip).filter((name) => /^ppt\/slides\/slide\d+\.xml$/.test(name)).sort((a, b) => byNumber(a) - byNumber(b));

/** Text of every run on a slide, in document order. */
export const slideTexts = (slideXml: string): string[] => [...slideXml.matchAll(/<a:t>([^<]*)<\/a:t>/g)].map((match) => decodeXml(match[1] ?? ''));

export interface Box {
  x: number;
  y: number;
  cx: number;
  cy: number;
  text: string;
}

/** Every shape on a slide that carries text, with its box in EMU and its text. */
export function textBoxes(slideXml: string): Box[] {
  const boxes: Box[] = [];
  for (const shape of slideXml.matchAll(/<p:sp>[\s\S]*?<\/p:sp>/g)) {
    const body = shape[0] ?? '';
    const offset = /<a:off x="(-?\d+)" y="(-?\d+)"\/>\s*<a:ext cx="(\d+)" cy="(\d+)"\/>/.exec(body);
    const text = slideTexts(body).join('');
    if (!offset || !text) continue;
    boxes.push({ x: Number(offset[1]), y: Number(offset[2]), cx: Number(offset[3]), cy: Number(offset[4]), text });
  }
  return boxes;
}

/** Slide size of a PPTX in EMU. */
export const slideSize = (zip: ZipEntries): { cx: number; cy: number } => {
  const match = /<p:sldSz cx="(\d+)" cy="(\d+)"/.exec(xmlText(zip['ppt/presentation.xml'] ?? new Uint8Array()));
  return { cx: Number(match?.[1] ?? 0), cy: Number(match?.[2] ?? 0) };
};

/** Text of every paragraph in a DOCX, in document order. Empty paragraphs are skipped. */
export function docxParagraphs(zip: ZipEntries): string[] {
  const document = xmlText(zip['word/document.xml'] ?? new Uint8Array());
  return [...document.matchAll(/<w:p[ >][\s\S]*?<\/w:p>/g)]
    .map((paragraph) => [...(paragraph[0] ?? '').matchAll(/<w:t(?: [^>]*)?>([^<]*)<\/w:t>/g)].map((run) => decodeXml(run[1] ?? '')).join(''))
    .filter((text) => text.trim().length > 0);
}

export interface PngSize {
  width: number;
  height: number;
}

/** Pixel size read from a PNG header. */
export function pngSize(bytes: Uint8Array): PngSize {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  return { width: view.getUint32(16), height: view.getUint32(20) };
}

export const fixture = (name: string): string => readFileSync(new URL(`./fixtures/${name}`, import.meta.url), 'utf8');

/** True when a strict JSON parser accepts the text as it is. */
export const isStrictJson = (text: string): boolean => {
  try {
    void JSON.parse(text);
    return true;
  } catch {
    return false;
  }
};

/** Captures what the service logs while active, on stdout and stderr. */
export function captureLogs(): { lines: string[]; stop(): void } {
  const lines: string[] = [];
  const stdout = process.stdout.write.bind(process.stdout);
  const stderr = process.stderr.write.bind(process.stderr);
  const sink = (chunk: string | Uint8Array): boolean => {
    lines.push(typeof chunk === 'string' ? chunk : Buffer.from(chunk).toString('utf8'));
    return true;
  };
  process.stdout.write = sink;
  process.stderr.write = sink;
  return {
    lines,
    stop: () => {
      process.stdout.write = stdout;
      process.stderr.write = stderr;
    },
  };
}

/** Job log lines, parsed, that mention `job`. */
export function jobLogs(lines: string[], job: string): Array<Record<string, unknown>> {
  return lines.flatMap((line) => line.split('\n'))
    .filter((line) => line.startsWith('{'))
    .map((line) => JSON.parse(line) as Record<string, unknown>)
    .filter((entry) => entry.event === 'job' && entry.job === job);
}

export const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * Command lines of every process of a tree, the root included, read from the
 * process table. Null where the table cannot be read or the root has ended.
 */
export async function treeCommands(rootPid: number): Promise<string[] | null> {
  const rows = await readProcessRows();
  if (!rows || !rows.some((row) => row.pid === rootPid)) return null;
  const pids = new Set([rootPid]);
  for (let grew = true; grew; ) {
    grew = false;
    for (const row of rows) {
      if (pids.has(row.ppid) && !pids.has(row.pid)) {
        pids.add(row.pid);
        grew = true;
      }
    }
  }
  if (process.platform === 'win32') {
    const { stdout } = await execFileP(
      'powershell',
      ['-NoProfile', '-NonInteractive', '-Command', 'Get-CimInstance Win32_Process | Select-Object ProcessId,CommandLine | ConvertTo-Json -Compress'],
      { maxBuffer: 64 * 1024 * 1024, windowsHide: true, timeout: 20_000 },
    );
    const table = JSON.parse(stdout.length ? stdout : '[]') as Array<{ ProcessId?: number; CommandLine?: string | null }>;
    return table.filter((row) => pids.has(Number(row.ProcessId))).map((row) => row.CommandLine ?? '');
  }
  const commands: string[] = [];
  for (const pid of pids) {
    try {
      commands.push(readFileSync(`/proc/${pid}/cmdline`, 'utf8'));
    } catch {
      // It ended between the snapshot and this read.
    }
  }
  return commands;
}
