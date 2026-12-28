/**
 * The offline guarantees, checked in the real browser: a page cannot run script and
 * cannot reach anything outside it, and the service process itself opens no
 * connection that leaves the machine.
 *
 * "Outside" is a listener on this machine that also serves the hostile page. With
 * the guards on it never hears of a page that asks for it by address and by name;
 * the same page in a plain browser launched from the same binary does reach it and
 * does run its script, which is what shows these tests can tell the difference.
 */
import { chmodSync, copyFileSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import net from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium, type Browser, type Page } from 'playwright-core';
import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { BrowserManager, withCsp, type GuardSwitches } from '../src/browser/manager.js';
import { composeDocument } from '../src/document/compose.js';
import { pickBrowserPath } from '../src/config.js';
import { buildDocxFromMessages } from '../src/export/docx.js';
import { Renderer } from '../src/render/render.js';
import { sleep, stopTestBrowser, testBrowser, treeCommands } from './helpers.js';

const VIEWPORT = { width: 1280, height: 720 };
/** What the hostile page asks for by the listener's numeric address. */
const BY_ADDRESS = ['style.css', 'import.css', 'bg.png', 'img.png'];
/** An embedded document; the policy reports it by its address alone. */
const FRAME = 'frame.html';
/** Asked for by a name that resolves on every machine. */
const BY_NAME = 'localhost.png';
/** Fetched only by a browser that runs script at all. */
const SCRIPT = 'lib.js';

const hostile = (port: number): string => `<html><head><title>外联检查</title>
<link rel="stylesheet" href="http://127.0.0.1:${port}/style.css">
<style>@import url("http://127.0.0.1:${port}/import.css"); body{background-image:url("http://127.0.0.1:${port}/bg.png")}</style>
<script src="http://127.0.0.1:${port}/${SCRIPT}"></script>
</head><body data-marker="here">
<img src="http://127.0.0.1:${port}/img.png" onerror="document.body.dataset.onerror = 'yes'">
<iframe src="http://127.0.0.1:${port}/${FRAME}"></iframe>
<img src="http://localhost:${port}/${BY_NAME}">
<p>页面上的一段正文。</p>
<script>document.body.dataset.ran = 'yes';</script>
</body></html>`;

interface Outside {
  port: number;
  url: string;
  /** Paths requested apart from the page itself, in order. */
  hits: string[];
  close(): Promise<void>;
}

/** A listener that stands in for the outside world: it serves the hostile page and answers 404 to everything else, remembering what asked. */
const startOutside = async (): Promise<Outside> => {
  const hits: string[] = [];
  let port = 0;
  const server: Server = createServer((req, res) => {
    if (req.url === '/page.html') {
      res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
      res.end(hostile(port));
      return;
    }
    hits.push(req.url ?? '');
    res.writeHead(404, { 'Content-Type': 'text/plain' });
    res.end('outside');
  });
  port = await new Promise<number>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      resolve(typeof address === 'object' && address ? address.port : 0);
    });
  });
  return { port, url: `http://127.0.0.1:${port}/page.html`, hits, close: () => new Promise<void>((resolve) => server.close(() => resolve())) };
};

/** Every address the hostile page asks for, as a URL. */
const askedFor = (outside: Outside): string[] => [
  ...[...BY_ADDRESS, FRAME].map((name) => `http://127.0.0.1:${outside.port}/${name}`),
  `http://localhost:${outside.port}/${BY_NAME}`,
];

interface Loaded {
  /** What the guards refused, as the manager reports it. */
  blocked: string[];
  /** Requests that failed: the address and the browser's reason. */
  failed: string[];
  state: Record<string, string | null>;
}

const collectFailures = (page: Page): string[] => {
  const failed: string[] = [];
  page.on('requestfailed', (request) => failed.push(`${request.url()} ${request.failure()?.errorText ?? ''}`));
  return failed;
};

const readState = (page: Page): Promise<Record<string, string | null>> =>
  page.evaluate(() => ({
    marker: document.body.dataset.marker ?? null,
    ran: document.body.dataset.ran ?? null,
    onerror: document.body.dataset.onerror ?? null,
    title: document.title,
  }));

/** Lets late refusals arrive: waits until two counts have stopped growing. */
const settle = async (...counts: Array<() => number>): Promise<void> => {
  for (let i = 0; i < 40; i++) {
    const before = counts.map((count) => count());
    await sleep(100);
    if (counts.every((count, at) => count() === before[at]) && i > 5) return;
  }
};

/** Writes the hostile page into a document opened by the given manager, the way the renderer loads a page. */
const loadHostile = async (manager: BrowserManager, outside: Outside, guards: GuardSwitches = {}): Promise<Loaded> => {
  const opened = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1, guards });
  const failed = collectFailures(opened.page);
  try {
    // The policy reaches the page as a meta tag the service puts first in the head.
    await opened.page.setContent(guards.csp === false ? hostile(outside.port) : withCsp(hostile(outside.port)), { waitUntil: 'load' });
    await settle(() => opened.blocked.length, () => failed.length);
    return { blocked: [...opened.blocked], failed: [...failed], state: await readState(opened.page) };
  } finally {
    await opened.close();
  }
};

const managerWith = (extra: { idleStopSeconds?: number; maxJobs?: number } = {}): BrowserManager =>
  new BrowserManager({ browserPath: pickBrowserPath(null), noSandbox: false, idleStopSeconds: 0, maxJobs: 0, ...extra });

/**
 * A stand-in for a browser that dies while starting. On POSIX it is a script that writes the
 * line Chromium writes when it cannot get its sandbox, and aborts itself: killed by a signal.
 * Windows runs only real programs under the browser's name, so there the service's own Node
 * stands in, copied under that name: it refuses the browser's first switch and exits with a code.
 */
const brokenBrowser = (): string => {
  const dir = mkdtempSync(join(tmpdir(), 'docsvc-broken-'));
  if (process.platform === 'win32') {
    const path = join(dir, 'chrome.exe');
    copyFileSync(process.execPath, path);
    return path;
  }
  const path = join(dir, 'chrome');
  writeFileSync(path, [
    '#!/bin/sh',
    'echo "[1:1:1213/045645.306164:FATAL:content/browser/zygote_host/zygote_host_impl_linux.cc:145] No usable sandbox!" >&2',
    'echo "Aborted" >&2',
    'kill -ABRT $$',
    '',
  ].join('\n'));
  chmodSync(path, 0o755);
  return path;
};

let outside: Outside;
let browserPath: string;

beforeAll(async () => {
  browserPath = pickBrowserPath(null);
  outside = await startOutside();
});
beforeEach(() => {
  outside.hits.length = 0;
});
afterAll(async () => {
  await outside?.close();
  await stopTestBrowser();
});

describe('offline: a page cannot run its own script', () => {
  it('script and event handlers in the page never execute; the service still drives the page from outside', async () => {
    const loaded = await loadHostile(testBrowser(), outside);
    expect(loaded.state).toMatchObject({ marker: 'here', ran: null, onerror: null, title: '外联检查' });
    // What the service uses to read the layout works: evaluation comes in over the DevTools protocol.
    const opened = await testBrowser().openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
    try {
      await opened.page.setContent(withCsp('<html><body><p id="text">正文</p><script>document.getElementById("text").textContent = "改写了"</script></body></html>'), {
        waitUntil: 'load',
      });
      expect(await opened.page.evaluate(() => document.getElementById('text')?.textContent)).toBe('正文');
      expect(await opened.page.evaluate(() => 6 * 7)).toBe(42);
    } finally {
      await opened.close();
    }
  });
});

describe('offline: a page cannot reach anything outside it', () => {
  it('with every guard on, each outside reference is refused and reported, and the outside hears nothing', async () => {
    const loaded = await loadHostile(testBrowser(), outside);
    expect(outside.hits).toEqual([]);
    const report = loaded.blocked.join('\n');
    for (const name of [...BY_ADDRESS, BY_NAME]) expect(report).toContain(name);
    expect(report).toContain(`Framing 'http://127.0.0.1:${outside.port}/'`);
    // The policy is in the document, so the browser refuses before making a request, and reports each refusal.
    expect(loaded.blocked.length).toBeGreaterThanOrEqual(BY_ADDRESS.length + 2);
    expect(loaded.blocked.every((entry) => entry.startsWith('csp: '))).toBe(true);
    // A script is not so much as requested when the page cannot run one.
    expect(report).not.toContain(SCRIPT);
    expect(loaded.failed.some((entry) => entry.includes(SCRIPT))).toBe(false);
  });

  it('the request guard alone stops every reference, listing each as its address', async () => {
    const manager = managerWith();
    try {
      const loaded = await loadHostile(manager, outside, { csp: false });
      expect(outside.hits).toEqual([]);
      expect(loaded.blocked.every((entry) => !entry.startsWith('csp: '))).toBe(true);
      for (const url of askedFor(outside)) expect(loaded.blocked).toContain(url);
      // Without the policy the browser started each request, and each was aborted.
      const aborted = loaded.failed.filter((entry) => entry.includes('net::ERR_BLOCKED_BY_CLIENT'));
      expect(aborted.length).toBeGreaterThanOrEqual(BY_ADDRESS.length + 2);
      expect(loaded.blocked.length).toBe(aborted.length);
    } finally {
      await manager.shutdown();
    }
  });

  it('the resolver guard alone: with the other two off, every request still fails, numeric addresses included', async () => {
    const manager = managerWith();
    try {
      const loaded = await loadHostile(manager, outside, { csp: false, intercept: false });
      expect(loaded.state).toMatchObject({ marker: 'here', ran: null });
      expect(loaded.blocked).toEqual([]);
      expect(outside.hits).toEqual([]);
      // The listener is on this machine; the page asks for it by its numeric address as well as by name.
      for (const url of askedFor(outside)) expect(loaded.failed).toContain(`${url} net::ERR_NAME_NOT_RESOLVED`);
      expect(loaded.failed.every((entry) => entry.endsWith('net::ERR_NAME_NOT_RESOLVED'))).toBe(true);
    } finally {
      await manager.shutdown();
    }
  });

  it('control: the same page in a plain browser of the same binary runs its script and reaches the outside', async () => {
    const plain: Browser = await chromium.launch({ executablePath: browserPath, headless: true });
    try {
      const page: Page = await plain.newPage();
      const failed = collectFailures(page);
      await page.goto(outside.url, { waitUntil: 'load' });
      await settle(() => failed.length);
      expect((await readState(page)).ran).toBe('yes');
      const reached = outside.hits.map((hit) => hit.slice(1));
      for (const name of [...BY_ADDRESS, FRAME, BY_NAME, SCRIPT]) expect(reached).toContain(name);
    } finally {
      await plain.close();
    }
  });

  it('through the product path the sanitizer strips the reference before the browser sees it, and says so', async () => {
    const html = `<section class="page" data-layout="bullets" data-title="外联"><h2>带外链图片的页面</h2><img src="http://127.0.0.1:${outside.port}/product.png" alt="外链"><p>这一页引用了外面的一张图片，离线环境取不到，应当被去掉并说明情况。</p></section>`;
    const { manifest } = await new Renderer(testBrowser()).render({ html, formats: ['pptx'], screenshot: false });
    expect(outside.hits).toEqual([]);
    expect(manifest.removed).toEqual([{ page: 1, what: 'url:src', count: 1 }]);
    expect(manifest.blocked).toEqual([]);
    expect(manifest.health.issues.find((issue) => issue.code === 'SANITIZER_REMOVED')).toMatchObject({ page: 0, severity: 'warning' });
    // The page itself is still rendered, with its text.
    expect(manifest.pages[0]?.has.image).toBe(false);
    expect(manifest.pages[0]?.chars).toBeGreaterThan(20);
  });
});

describe('offline: the service process', () => {
  it('opens only loopback connections while a deck is rendered in every format and a conversation is exported', async () => {
    const manager = managerWith();
    const peers: string[] = [];
    const sockets = net.Socket.prototype as unknown as { connect: (...args: unknown[]) => unknown };
    const original = sockets.connect;
    sockets.connect = function (this: unknown, ...args: unknown[]): unknown {
      const list: unknown[] = Array.isArray(args[0]) ? (args[0] as unknown[]) : args;
      const first = list[0];
      if (typeof first === 'object' && first !== null) peers.push(String((first as { host?: string }).host ?? 'localhost'));
      else if (typeof first === 'number') peers.push(typeof list[1] === 'string' ? list[1] : 'localhost');
      else peers.push('not-tcp');
      return original.apply(this, args);
    };
    try {
      const deck = composeDocument({
        content: {
          slides: Array.from({ length: 3 }, (_, i) => ({ title: `第${i + 1}页`, kicker: '0栏', bullets: [`第${i + 1}页的第一条要点说明文字`, `第${i + 1}页的第二条要点说明文字`] })),
        },
      });
      await new Renderer(manager).render({ html: deck.html, formats: ['pptx', 'pptx-images', 'docx', 'pdf'], screenshot: true });
      await buildDocxFromMessages({ title: '对话', messages: [{ role: 'user', content: '问题' }, { role: 'assistant', author: '助手', content: '回答' }] });
    } finally {
      sockets.connect = original;
      await manager.shutdown();
    }
    // The DevTools connection to the browser it launched, and nothing else.
    expect(peers.length).toBeGreaterThan(0);
    expect([...new Set(peers)]).toEqual(['127.0.0.1']);
  });

  it('no module of the service names a way to make a request, or an address other than loopback', () => {
    const root = fileURLToPath(new URL('../src/', import.meta.url));
    const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter((file) => file.endsWith('.ts'));
    expect(files.length).toBeGreaterThan(20);
    const forbidden = /\bfetch\(|\bhttp\.(request|get)\(|\bhttps\b|\bnet\.(connect|createConnection)\(|\bdns\.|\btls\.|\bdgram\b|XMLHttpRequest|\bWebSocket\b/;
    // The one address that is not one: the namespace a standalone SVG declares to be an SVG at all. It names the
    // format and nothing is ever read from it; it is allowed only in the design system's icons, nowhere else.
    const namespace = 'http://www.w3.org/2000/svg';
    for (const file of files) {
      const text = readFileSync(join(root, file), 'utf8');
      expect(text, `${file} names a network client`).not.toMatch(forbidden);
      for (const match of text.matchAll(/https?:\/\/[^\s'"`)]+/g)) {
        const allowed = /^http:\/\/127\.0\.0\.1[:/]/.test(match[0]) || (file.endsWith('icons.ts') && match[0] === namespace);
        expect(allowed, `${file} names a non-loopback address: ${match[0]}`).toBe(true);
      }
    }
  });
});

describe('the shared browser', () => {
  it('starts on first use, is shared by every page, and stops after the idle period', async () => {
    const manager = managerWith({ idleStopSeconds: 1 });
    try {
      expect(manager.stats()).toMatchObject({ up: false, pid: null });
      const first = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
      expect(manager.stats()).toMatchObject({ up: true, jobs: 1, active: 1 });
      expect(manager.stats().version).toMatch(/^\d+\./);
      const pid = manager.stats().pid;
      const second = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
      expect(manager.stats().pid).toBe(pid);
      expect(manager.stats().active).toBe(2);
      await first.close();
      expect(manager.stats()).toMatchObject({ up: true, active: 1, jobs: 2 });
      await second.close();
      expect(manager.stats().active).toBe(0);
      // Closing twice is harmless, and the idle timer is armed only once nothing is open.
      await second.close();
      for (let i = 0; i < 60 && manager.isUp(); i++) await sleep(100);
      expect(manager.stats()).toMatchObject({ up: false, pid: null, version: null, active: 0, jobs: 2 });
      // The next job starts a fresh browser.
      const again = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
      expect(manager.stats().jobs).toBe(1);
      await again.close();
    } finally {
      await manager.shutdown();
    }
  });

  it('runs none of the browser product’s own extensions: nothing it starts carries --extension-process', async () => {
    const manager = managerWith();
    try {
      const opened = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
      const pid = manager.stats().pid;
      expect(pid).not.toBeNull();
      // Without the switch Edge keeps one renderer per built-in extension for as long as it lives: seven idle processes, about 300 MB.
      const commands = await treeCommands(pid as number);
      expect(commands, 'the process table could not be read, so this check would be silent').not.toBeNull();
      expect(commands?.length).toBeGreaterThan(1);
      expect(commands?.filter((command) => command.includes('--extension-process'))).toEqual([]);
      await opened.close();
    } finally {
      await manager.shutdown();
    }
  });

  it('a browser that dies while starting is reported the moment it is gone, with the line it died on', async () => {
    const path = brokenBrowser();
    const windows = process.platform === 'win32';
    const manager = new BrowserManager({ browserPath: path, noSandbox: false, idleStopSeconds: 0, maxJobs: 0 });
    try {
      const started = Date.now();
      await expect(manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 })).rejects.toMatchObject({
        status: 500,
        code: 'BROWSER_START',
        message: windows ? 'the browser exited during startup with code 9' : 'the browser was killed during startup (SIGABRT)',
        detail: { reason: expect.stringContaining(windows ? 'bad option' : 'No usable sandbox') },
      });
      // Not after a timeout: as soon as the process is gone. /stats keeps the same account of it.
      expect(Date.now() - started).toBeLessThan(10_000);
      expect(manager.stats()).toMatchObject({
        up: false,
        pid: null,
        lastError: windows ? 'the browser exited during startup with code 9' : 'the browser was killed during startup (SIGABRT)',
      });
    } finally {
      await manager.shutdown();
      rmSync(dirname(path), { recursive: true, force: true });
    }
  });

  it('is recycled after the job limit, so a slow leak cannot accumulate', async () => {
    const manager = managerWith({ maxJobs: 2 });
    try {
      const pids: Array<number | null> = [];
      for (let i = 0; i < 3; i++) {
        const opened = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
        pids.push(manager.stats().pid);
        await opened.close();
      }
      expect(pids[0]).toBe(pids[1]);
      expect(pids[2]).not.toBe(pids[0]);
      expect(manager.stats().jobs).toBe(1);
    } finally {
      await manager.shutdown();
    }
  });

  it('after shutdown no page can be opened', async () => {
    const manager = managerWith();
    const opened = await manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 });
    await opened.close();
    await manager.shutdown();
    await expect(manager.openPage({ viewport: VIEWPORT, deviceScaleFactor: 1 })).rejects.toMatchObject({ status: 503, code: 'SHUTTING_DOWN' });
    await manager.shutdown();
    expect(manager.isUp()).toBe(false);
  });
});
