/**
 * The HTTP surface, on a real socket: the real server, queue and browser. Only
 * renders that have to be held open or made to fail are replaced, so that timing
 * (queue, timeout, a caller that goes away, shutdown) can be controlled.
 */
import { randomBytes } from 'node:crypto';
import { spawn } from 'node:child_process';
import { existsSync } from 'node:fs';
import { request as httpRequest, type ClientRequest } from 'node:http';
import { fileURLToPath } from 'node:url';
import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { startService } from '../src/server/app.js';
import { BrowserManager } from '../src/browser/manager.js';
import { loadConfig, pickBrowserPath, type Config } from '../src/config.js';
import { composeDocument } from '../src/document/compose.js';
import { buildZip, jsonBytes } from '../src/export/zip.js';
import type { Manifest } from '../src/render/contract.js';
import { Renderer, type RenderOutcome } from '../src/render/render.js';
import { createApp, type Services } from '../src/server/http.js';
import { JobQueue } from '../src/server/queue.js';
import { SERVICE_VERSION } from '../src/version.js';
import { captureLogs, jobLogs, readZip, sleep, stopTestBrowser, testBrowser, xmlText, type ZipEntries } from './helpers.js';

/** Random per run: no usable credential is written in this file. */
const TOKEN = `test-${randomBytes(12).toString('hex')}`;
const ROOT = fileURLToPath(new URL('..', import.meta.url));
const auth = { Authorization: `Bearer ${TOKEN}` };
const jsonHeaders = { ...auth, 'Content-Type': 'application/json' };
const DOCX_TYPE = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';

const content = (): Record<string, unknown> => ({
  slides: Array.from({ length: 3 }, (_, i) => ({
    title: `第${i + 1}页的标题文字`,
    kicker: `0${i + 1} 栏目`,
    bullets: [`第${i + 1}页的第一条要点说明文字`, `第${i + 1}页的第二条要点说明文字`, `第${i + 1}页的第三条要点说明文字`],
  })),
});

/** Resolves when `open` is called; shared by a test and the render it holds. */
const latch = (): { promise: Promise<void>; open: () => void } => {
  let open!: () => void;
  const promise = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { promise, open };
};

/** A well-formed render result without a browser, for renders a test substitutes. */
const outcome = (pages: number): RenderOutcome => {
  const manifest: Manifest = {
    kind: 'slides',
    page_size: { width: 1280, height: 720 },
    pages: Array.from({ length: pages }, (_, i) => ({
      index: i + 1, layout: 'bullets', title: `第${i + 1}页`, cover: false, file: null, width: 1280, height: 720, chars: 40, density: 0.18,
      overflows: [], overlaps: [], has: { image: false, table: false, chart: false, cards: false }, empty: false, raw_json: false, error: null,
    })),
    health: { ok: true, issues: [] },
    files: [{ format: 'pdf', path: 'document.pdf', bytes: 4 }],
    removed: [], repaired: [], blocked: [],
    thresholds: { char_limit: 220, min_font_px: 14, empty_page_chars: 20 },
    timings_ms: { total: 1 },
    service_version: SERVICE_VERSION,
  };
  return { zip: buildZip([{ path: 'manifest.json', data: jsonBytes(manifest) }, { path: 'document.pdf', data: new TextEncoder().encode('%PDF') }]), manifest, timings: { total: 1 } };
};

/** A renderer that does whatever the test needs instead of laying pages out. */
const stubRenderer = (render: Renderer['render']): Renderer => ({ render } as Renderer);

interface HarnessOptions {
  maxBodyBytes?: number;
  maxQueue?: number;
  timeoutMs?: number;
  concurrency?: number;
  renderer?: Renderer;
}

interface Harness {
  url: string;
  queue: JobQueue;
  logs: string[];
  send(method: 'GET' | 'POST', path: string, body?: unknown, headers?: Record<string, string>): Promise<Response>;
  post(path: string, body?: unknown, headers?: Record<string, string>): Promise<Response>;
  get(path: string, headers?: Record<string, string>): Promise<Response>;
  close(): Promise<void>;
}

/** The real server and queue on an ephemeral port; the browser is shared with the other suites. */
const startHarness = async (options: HarnessOptions = {}): Promise<Harness> => {
  const browser = new BrowserManager({ browserPath: pickBrowserPath(null), noSandbox: false, idleStopSeconds: 0, maxJobs: 0 });
  const queue = new JobQueue({ browser: options.concurrency ?? 2, light: 4, maxQueue: options.maxQueue ?? 16, timeoutMs: options.timeoutMs ?? 60_000 });
  const services: Services = {
    token: TOKEN,
    maxBodyBytes: options.maxBodyBytes ?? 1024 * 1024,
    queue,
    renderer: options.renderer ?? new Renderer(browser),
    browser,
    startedAt: Date.now(),
  };
  const captured = captureLogs();
  const server = createApp(services);
  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(0, '127.0.0.1', () => resolve());
  });
  const address = server.address();
  const url = `http://127.0.0.1:${typeof address === 'object' && address ? address.port : 0}`;
  const send = (method: 'GET' | 'POST', path: string, body?: unknown, headers?: Record<string, string>): Promise<Response> =>
    fetch(url + path, {
      method,
      headers,
      body: body === undefined ? undefined : typeof body === 'string' ? body : JSON.stringify(body),
      signal: AbortSignal.timeout(60_000),
    });
  return {
    url,
    queue,
    logs: captured.lines,
    send,
    post: (path, body, headers) => send('POST', path, body, headers),
    get: (path, headers) => send('GET', path, undefined, headers),
    close: async () => {
      await queue.drain(5_000);
      await new Promise<void>((resolve) => {
        server.close(() => resolve());
        server.closeAllConnections();
      });
      captured.stop();
      await browser.shutdown();
    },
  };
};

const parsed = async (response: Response): Promise<Record<string, unknown>> => (await response.json()) as Record<string, unknown>;
const zipOf = async (response: Response): Promise<ZipEntries> => readZip(new Uint8Array(await response.arrayBuffer()));
const waitFor = async (condition: () => boolean): Promise<void> => {
  for (let i = 0; i < 300 && !condition(); i++) await sleep(20);
};

let deck: string;

beforeAll(async () => {
  testBrowser();
  deck = composeDocument({ content: content() }).html;
});
afterAll(stopTestBrowser);

describe('http: access', () => {
  it('answers /healthz without a token', async () => {
    const h = await startHarness();
    try {
      const response = await h.get('/healthz');
      expect(response.status).toBe(200);
      expect(response.headers.get('cache-control')).toBe('no-store');
      expect(response.headers.get('x-content-type-options')).toBe('nosniff');
      expect(response.headers.get('content-type')).toBe('application/json; charset=utf-8');
      expect(await response.json()).toEqual({ ok: true, version: SERVICE_VERSION, uptime_seconds: expect.any(Number) });
    } finally {
      await h.close();
    }
  });

  it('every other route needs the bearer token', async () => {
    const h = await startHarness();
    try {
      const routes: Array<['GET' | 'POST', string, unknown]> = [
        ['GET', '/stats', undefined],
        ['GET', '/v1/prompt-sets', undefined],
        ['POST', '/v1/compose', { content: { slides: [{ bullets: ['一'] }] } }],
        ['POST', '/v1/sanitize', { html: '<section class="page"><div class="page-body"><p>页面上的正文说明文字</p></div></section>' }],
        ['POST', '/v1/render', { html: deck, formats: ['pdf'], screenshot: false }],
        ['POST', '/v1/docx-from-messages', { title: '标题', messages: [{ role: 'user', content: '内容' }] }],
      ];
      for (const [method, path, body] of routes) {
        const missing = await h.send(method, path, body, method === 'POST' ? { 'Content-Type': 'application/json' } : undefined);
        expect(missing.status, `${method} ${path} without a token`).toBe(401);
        expect(missing.headers.get('www-authenticate')).toBe('Bearer realm="document-service"');
        expect((await parsed(missing)).code).toBe('UNAUTHORIZED');
        const wrong = await h.send(method, path, body, { Authorization: `Bearer ${TOKEN}x`, 'Content-Type': 'application/json' });
        expect(wrong.status, `${method} ${path} with a wrong token`).toBe(401);
        // The prefix or the suffix alone is not the token.
        expect((await h.send(method, path, body, { Authorization: `Bearer ${TOKEN.slice(0, 20)}`, 'Content-Type': 'application/json' })).status).toBe(401);
      }
      // A token in the query string is not a token.
      expect((await h.get(`/stats?token=${TOKEN}`)).status).toBe(401);
      // The scheme name is matched without regard to case.
      expect((await h.get('/stats', { Authorization: `bearer ${TOKEN}` })).status).toBe(200);
      expect((await h.post('/v1/compose', { content: { slides: [{ bullets: ['一'] }] } }, { Authorization: `BEARER ${TOKEN}`, 'Content-Type': 'application/json' })).status).toBe(200);
      // Nothing unauthorized reached the queue.
      expect(h.queue.stats().jobs.total).toBe(1);
    } finally {
      await h.close();
    }
  });

  it('unknown routes and wrong methods', async () => {
    const h = await startHarness();
    try {
      const unknown = await h.get('/nope', auth);
      expect(unknown.status).toBe(404);
      expect((await parsed(unknown)).code).toBe('NOT_FOUND');
      const wrongMethod = await h.get('/v1/render', auth);
      expect(wrongMethod.status).toBe(405);
      expect(wrongMethod.headers.get('allow')).toBe('POST');
      expect((await parsed(wrongMethod)).code).toBe('METHOD_NOT_ALLOWED');
      expect((await h.get('/v1/render/', auth)).status).toBe(405);
      expect((await h.post('/stats', {}, jsonHeaders)).status).toBe(405);
      // A trailing slash is the same route.
      expect((await h.get('/healthz/', auth)).status).toBe(200);
      expect((await h.post('/v1/compose/', { content: { slides: [{ bullets: ['一'] }] } }, jsonHeaders)).status).toBe(200);
    } finally {
      await h.close();
    }
  });

  it('bodies that are not a JSON object', async () => {
    const h = await startHarness();
    try {
      const notJson = await h.post('/v1/compose', '{not json', jsonHeaders);
      expect(notJson.status).toBe(400);
      expect((await parsed(notJson)).code).toBe('INVALID_JSON');
      const array = await h.post('/v1/compose', '[1,2]', jsonHeaders);
      expect(array.status).toBe(400);
      expect((await parsed(array)).code).toBe('INVALID_BODY');
      const empty = await h.post('/v1/compose', undefined, jsonHeaders);
      expect(empty.status).toBe(400);
      const error = await parsed(empty);
      expect(error.code).toBe('INVALID_BODY');
      // Every error carries the same three fields.
      expect(Object.keys(error).sort()).toEqual(['code', 'detail', 'message']);
    } finally {
      await h.close();
    }
  });
});

describe('http: the body limit', () => {
  const big = (size: number): string => JSON.stringify({ html: `<section class="page" data-title="x"><div class="page-body"><p>${'字'.repeat(size)}</p></div></section>` });

  it('a declared length over the limit is refused before it is read', async () => {
    const h = await startHarness({ maxBodyBytes: 2048 });
    try {
      const response = await h.post('/v1/sanitize', big(4096), jsonHeaders);
      expect(response.status).toBe(413);
      expect(response.headers.get('connection')).toBe('close');
      expect(await parsed(response)).toEqual({ code: 'PAYLOAD_TOO_LARGE', message: expect.stringContaining('2048'), detail: { limit_bytes: 2048 } });
      // A body under the limit is served.
      expect((await h.post('/v1/sanitize', { html: `<section class="page" data-title="x"><div class="page-body"><p>${'字'.repeat(300)}说明文字内容</p></div></section>` }, jsonHeaders)).status).toBe(200);
      expect(h.queue.stats().jobs.total).toBe(1);
    } finally {
      await h.close();
    }
  });

  it('a body sent without a length is cut off and refused once it passes the limit', async () => {
    const h = await startHarness({ maxBodyBytes: 2048 });
    try {
      const status = await new Promise<number | undefined>((resolve, reject) => {
        const request: ClientRequest = httpRequest(`${h.url}/v1/sanitize`, { method: 'POST', headers: { ...jsonHeaders, 'Transfer-Encoding': 'chunked' } }, (response) => {
          response.resume();
          response.on('end', () => resolve(response.statusCode));
        });
        request.on('error', reject);
        for (let i = 0; i < 8; i++) request.write(big(512));
        request.end();
      });
      expect(status).toBe(413);
      expect(h.queue.stats().jobs.total).toBe(0);
    } finally {
      await h.close();
    }
  });
});

describe('http: the routes', () => {
  it('every route answers, with the documented shape', async () => {
    const h = await startHarness();
    try {
      const statistics = await parsed(await h.get('/stats', auth));
      expect(statistics).toEqual({
        service: 'document-service',
        version: SERVICE_VERSION,
        uptime_seconds: expect.any(Number),
        jobs_since_start: 0,
        queue: { waiting: 0, running: { browser: 0, light: 0 }, limits: { max_concurrency: 2, light_concurrency: 4, max_queue: 16, timeout_ms: 60_000 }, jobs: { total: 0, ok: 0, failed: 0, rejected: 0, timed_out: 0 } },
        browser: { up: false, jobs: 0, active: 0, startedAt: null, pid: null, version: null, lastError: null },
        memory: { node_rss_bytes: expect.any(Number), browser_rss_bytes: null, browser_private_bytes: null },
        limits: { max_body_bytes: 1024 * 1024 },
      });

      const prompts = await parsed(await h.get('/v1/prompt-sets', auth));
      expect(Object.keys(prompts.sets as object).sort()).toEqual(['free-document', 'free-slides', 'template-document', 'template-slides']);

      const composed = await h.post('/v1/compose', { content: content(), kind: 'slides' }, jsonHeaders);
      expect(composed.status).toBe(200);
      expect(composed.headers.get('content-type')).toBe('application/json; charset=utf-8');
      const composition = await parsed(composed);
      expect(Object.keys(composition).sort()).toEqual(['decisions', 'html', 'pages', 'recovered', 'style', 'warnings']);
      expect((composition.pages as unknown[]).length).toBeGreaterThanOrEqual(3);

      const cleaned = await parsed(await h.post('/v1/sanitize', { html: composition.html }, jsonHeaders));
      expect(Object.keys(cleaned).sort()).toEqual(['html', 'pages', 'removed', 'repaired']);
      expect(cleaned.pages).toBe((composition.pages as unknown[]).length);

      const rendered = await h.post('/v1/render', { html: composition.html, formats: ['pptx', 'pdf'], screenshot: true }, jsonHeaders);
      expect(rendered.status).toBe(200);
      expect(rendered.headers.get('content-type')).toBe('application/zip');
      expect(rendered.headers.get('content-disposition')).toBe('attachment; filename="render.zip"');
      const entries = await zipOf(rendered);
      expect(Object.keys(entries)[0]).toBe('manifest.json');
      const manifest = JSON.parse(xmlText(entries['manifest.json'] ?? new Uint8Array())) as { pages: Array<{ file: string | null }>; files: Array<{ format: string; path: string }> };
      // Screenshots are files too, one per page, listed before the documents.
      expect(manifest.files.map((file) => file.format)).toEqual(manifest.pages.map(() => 'png').concat(['pptx', 'pdf']));
      expect(manifest.pages.every((page) => page.file !== null)).toBe(true);
      for (const file of manifest.files) expect(entries[file.path]).toBeDefined();

      const conversation = await h.post('/v1/docx-from-messages', { title: '对话记录', messages: [{ role: 'user', content: '问题内容' }, { role: 'assistant', content: '回答内容' }] }, jsonHeaders);
      expect(conversation.status).toBe(200);
      expect(conversation.headers.get('content-type')).toBe(DOCX_TYPE);
      expect(conversation.headers.get('content-disposition')).toBe('attachment; filename="conversation.docx"');
      const entriesOfDocx = await zipOf(conversation);
      expect(Object.keys(entriesOfDocx)).toContain('word/document.xml');

      // Every request but the two that are not jobs was a job.
      const after = await parsed(await h.get('/stats', auth));
      expect(after.jobs_since_start).toBe(4);
      expect(after.browser).toMatchObject({ up: true, jobs: 1 });
      // The browser's working sets add up to more than it has to itself: its program is mapped by every process.
      const memory = after.memory as { browser_rss_bytes: number; browser_private_bytes: number };
      expect(memory.browser_rss_bytes).toBeGreaterThan(10 * 1024 * 1024);
      expect(memory.browser_private_bytes).toBeGreaterThan(0);
      expect(memory.browser_private_bytes).toBeLessThanOrEqual(memory.browser_rss_bytes);
      expect(after.queue).toMatchObject({ jobs: { total: 4, ok: 4, failed: 0, rejected: 0, timed_out: 0 }, running: { browser: 0, light: 0 } });
      for (const route of ['/v1/compose', '/v1/sanitize', '/v1/render', '/v1/docx-from-messages']) expect(jobLogs(h.logs, route)).toHaveLength(1);
    } finally {
      await h.close();
    }
  });

  it('input the service must refuse', async () => {
    const h = await startHarness();
    try {
      const cases: Array<[string, unknown, number, string]> = [
        ['/v1/compose', { content: '这段话里没有可用的 JSON 对象。' }, 422, 'CONTENT_UNUSABLE'],
        ['/v1/compose', { content: { slides: [{ title: '只有标题' }] } }, 422, 'EMPTY_DOCUMENT'],
        ['/v1/compose', { content: { slides: [{ bullets: ['一'] }] }, kind: 'poster' }, 400, 'INVALID_KIND'],
        ['/v1/compose', { content: { slides: [{ bullets: ['一'] }] }, style: 'navy' }, 400, 'INVALID_STYLE'],
        ['/v1/sanitize', { html: '   ' }, 422, 'EMPTY'],
        ['/v1/sanitize', { html: '--page--\n--page--' }, 422, 'EMPTY'],
        ['/v1/sanitize', { html: '<section class="page"><div class="page-body"><p>这一页没有闭合，到结尾都没有' }, 422, 'TRUNCATED'],
        ['/v1/sanitize', { html: 42 }, 400, 'INVALID_HTML'],
        ['/v1/render', { formats: ['pdf'] }, 400, 'INVALID_HTML'],
        ['/v1/render', { html: deck, formats: 'pdf' }, 400, 'INVALID_FORMATS'],
        ['/v1/render', { html: deck, formats: ['xlsx'] }, 400, 'INVALID_FORMATS'],
        ['/v1/render', { html: deck, formats: [] }, 400, 'INVALID_FORMATS'],
        ['/v1/render', { html: deck, formats: ['pdf'], dpi: 1200 }, 400, 'INVALID_DPI'],
        ['/v1/render', { html: deck, formats: ['pdf'], dpi: 96.5 }, 400, 'INVALID_DPI'],
        ['/v1/render', { html: deck, formats: ['pdf'], screenshot: 'yes' }, 400, 'INVALID_SCREENSHOT'],
        ['/v1/render', { html: deck, formats: ['pdf'], fit_pages: 0 }, 400, 'INVALID_FIT_PAGES'],
        ['/v1/render', { html: deck, formats: ['pdf'], fit_pages: '5' }, 400, 'INVALID_FIT_PAGES'],
        ['/v1/docx-from-messages', { title: '标题', messages: [] }, 400, 'INVALID_MESSAGES'],
        ['/v1/docx-from-messages', { title: 42, messages: [{ role: 'user', content: '内容' }] }, 400, 'INVALID_TITLE'],
        ['/v1/docx-from-messages', { title: '标题', messages: ['只有一句话，不是对象'] }, 400, 'INVALID_MESSAGE'],
        ['/v1/docx-from-messages', { title: '标题', messages: [{ role: 'user', content: '   ' }] }, 400, 'EMPTY_MESSAGE'],
        ['/v1/docx-from-messages', { title: '标题', messages: [{ role: 'user', content: '内容', time: {} }] }, 400, 'INVALID_TIME'],
        ['/v1/docx-from-messages', { title: '标题', messages: Array.from({ length: 5001 }, () => ({ role: 'user', content: '内容' })) }, 422, 'TOO_MANY_MESSAGES'],
      ];
      for (const [path, body, status, code] of cases) {
        const response = await h.post(path, body, jsonHeaders);
        expect(response.status, `${path} ${JSON.stringify(body)} should be ${code}`).toBe(status);
        const error = await parsed(response);
        expect(error.code, `${path} ${JSON.stringify(body)}`).toBe(code);
        expect(typeof error.message).toBe('string');
        expect('detail' in error).toBe(true);
      }
      // Each refusal was a job that failed; none was logged as an internal failure, and none took a slot with it.
      expect(h.queue.stats().jobs.failed).toBe(cases.length);
      expect(h.queue.stats().running).toEqual({ browser: 0, light: 0 });
      expect(h.queue.stats()).toMatchObject({ waiting: 0, running: { browser: 0, light: 0 } });
      // More light jobs have now failed than there are light slots; the next one still starts at once.
      expect((await h.post('/v1/compose', { content: content() }, jsonHeaders)).status).toBe(200);
      expect(h.logs.join('\n')).not.toContain('job_failed');
    } finally {
      await h.close();
    }
  });

  it('an unexpected failure inside a job is a 500 with a stable code and no internals in the body', async () => {
    let fail = true;
    const renderer = stubRenderer(async () => {
      if (fail) throw new TypeError('secret internal detail /home/user/path');
      return outcome(1);
    });
    const h = await startHarness({ renderer });
    try {
      const response = await h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders);
      expect(response.status).toBe(500);
      expect(await parsed(response)).toEqual({ code: 'INTERNAL', message: 'internal error', detail: null });
      expect(jobLogs(h.logs, '/v1/render').at(-1)).toMatchObject({ outcome: 'error', status: 500, code: 'INTERNAL' });
      expect(h.logs.join('\n')).toContain('job_failed');
      // The service goes on serving.
      fail = false;
      expect((await h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders)).status).toBe(200);
      expect(h.queue.stats().jobs).toEqual({ total: 2, ok: 1, failed: 1, rejected: 0, timed_out: 0 });
    } finally {
      await h.close();
    }
  });
});

describe('http: concurrency and limits', () => {
  it('a handler that fails outright does not take its slot with it', async () => {
    // compose, sanitize and the messages parser throw before returning a promise: four such failures in a row
    // used to hold every light slot for good, and every later compose waited forever.
    const h = await startHarness();
    try {
      const failing: Array<[string, unknown]> = [
        ['/v1/compose', { content: { slides: [{ title: '只有标题' }] } }],
        ['/v1/sanitize', { html: '   ' }],
        ['/v1/docx-from-messages', { title: '标题', messages: [] }],
      ];
      for (let round = 0; round < 3; round++) {
        for (const [path, body] of failing) expect((await h.post(path, body, jsonHeaders)).status, `${path}, round ${round}`).toBeLessThan(500);
      }
      expect(h.queue.stats()).toMatchObject({ waiting: 0, running: { browser: 0, light: 0 }, jobs: { total: 9, ok: 0, failed: 9 } });
      const started = Date.now();
      expect((await h.post('/v1/compose', { content: content() }, jsonHeaders)).status).toBe(200);
      expect(Date.now() - started).toBeLessThan(3_000);
      expect(jobLogs(h.logs, '/v1/compose').at(-1)?.queued_ms as number).toBeLessThan(1_000);
    } finally {
      await h.close();
    }
  });

  it('renders run in parallel up to the concurrency limit and no further', async () => {
    const real = new Renderer(testBrowser());
    let inFlight = 0;
    let peak = 0;
    const renderer = stubRenderer(async (request, options) => {
      inFlight += 1;
      peak = Math.max(peak, inFlight);
      try {
        return await real.render(request, options);
      } finally {
        inFlight -= 1;
      }
    });
    const h = await startHarness({ renderer, concurrency: 2 });
    try {
      const responses = await Promise.all(Array.from({ length: 6 }, () => h.post('/v1/render', { html: deck, formats: ['pdf'], screenshot: false }, jsonHeaders)));
      expect(responses.map((response) => response.status)).toEqual([200, 200, 200, 200, 200, 200]);
      expect(peak).toBe(2);
      expect(h.queue.stats().jobs).toEqual({ total: 6, ok: 6, failed: 0, rejected: 0, timed_out: 0 });
    } finally {
      await h.close();
    }
  });

  it('a full queue refuses at once with 429 instead of taking work it cannot finish', async () => {
    const gate = latch();
    const renderer = stubRenderer(async () => {
      await gate.promise;
      return outcome(1);
    });
    const h = await startHarness({ renderer, concurrency: 1, maxQueue: 1 });
    try {
      const first = h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders);
      await waitFor(() => h.queue.stats().running.browser === 1);
      const second = h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders);
      await waitFor(() => h.queue.stats().waiting === 1);
      const third = await h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders);
      expect(third.status).toBe(429);
      expect(third.headers.get('retry-after')).toBe('2');
      expect(await parsed(third)).toMatchObject({ code: 'QUEUE_FULL', detail: { waiting: 1, max_queue: 1 } });
      // Light jobs have a queue of their own and are not held up by the renders.
      expect((await h.post('/v1/compose', { content: content() }, jsonHeaders)).status).toBe(200);
      gate.open();
      expect((await first).status).toBe(200);
      expect((await second).status).toBe(200);
      expect(h.queue.stats()).toMatchObject({ waiting: 0, running: { browser: 0, light: 0 }, jobs: { total: 3, ok: 3, rejected: 1 } });
    } finally {
      gate.open();
      await h.close();
    }
  });

  it('a job that runs too long is aborted and answered with 503', async () => {
    const gate = latch();
    const signals: AbortSignal[] = [];
    const renderer = stubRenderer(async (_request, options) => {
      signals.push(options?.signal ?? new AbortController().signal);
      await gate.promise;
      return outcome(1);
    });
    const h = await startHarness({ renderer, timeoutMs: 400 });
    try {
      const response = await h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders);
      expect(response.status).toBe(503);
      expect(await parsed(response)).toMatchObject({ code: 'JOB_TIMEOUT', message: expect.stringContaining('400 ms') });
      // The job was told to stop.
      expect(signals[0]?.aborted).toBe(true);
      expect((signals[0]?.reason as { code?: string } | undefined)?.code).toBe('JOB_TIMEOUT');
      expect(h.queue.stats().jobs.timed_out).toBe(1);
      expect(jobLogs(h.logs, '/v1/render').at(-1)).toMatchObject({ outcome: 'error', status: 503, code: 'JOB_TIMEOUT' });
      // The slot is free again.
      gate.open();
      expect((await h.post('/v1/render', { html: deck, formats: ['pdf'] }, jsonHeaders)).status).toBe(200);
    } finally {
      gate.open();
      await h.close();
    }
  });

  it('a caller that goes away abandons its job', async () => {
    const gate = latch();
    const signals: AbortSignal[] = [];
    const renderer = stubRenderer(async (_request, options) => {
      signals.push(options?.signal ?? new AbortController().signal);
      await gate.promise;
      return outcome(1);
    });
    const h = await startHarness({ renderer });
    try {
      const request = httpRequest(`${h.url}/v1/render`, { method: 'POST', headers: jsonHeaders }, () => undefined);
      request.on('error', () => undefined);
      request.end(JSON.stringify({ html: deck, formats: ['pdf'] }));
      await waitFor(() => signals.length === 1);
      request.destroy();
      await waitFor(() => signals[0]?.aborted === true);
      expect((signals[0]?.reason as { code?: string } | undefined)?.code).toBe('CLIENT_DISCONNECTED');
      gate.open();
      await waitFor(() => h.queue.stats().running.browser === 0);
      expect(jobLogs(h.logs, '/v1/render').at(-1)).toMatchObject({ outcome: 'abandoned', status: 503, code: 'CLIENT_DISCONNECTED' });
      expect(h.queue.stats().jobs.failed).toBe(1);
    } finally {
      gate.open();
      await h.close();
    }
  });
});

describe('http: compose with a page count', () => {
  const deck = (): Record<string, unknown> => ({ title: '企业AI知识库与智能办公解决方案', slides: Array.from({ length: 9 }, (_, i) => ({ title: `第${i + 1}页`, bullets: ['这一页的第一条要点说明文字', '这一页的第二条要点说明文字'] })) });

  it('the count the caller asked for is passed on: ten pages asked for are ten pages, with no contents page added', async () => {
    const h = await startHarness();
    try {
      const met = await parsed(await h.post('/v1/compose', { content: deck(), pages: 10 }, jsonHeaders));
      expect((met.pages as unknown[])).toHaveLength(10);
      expect((met.warnings as unknown[])).toEqual([]);
      // Without the count the same deck is eleven pages: the contents page is added on its own.
      const plain = await parsed(await h.post('/v1/compose', { content: deck() }, jsonHeaders));
      expect((plain.pages as unknown[])).toHaveLength(11);
      // A count that is no count is reported in the warnings and otherwise ignored.
      const odd = await parsed(await h.post('/v1/compose', { content: deck(), pages: '十页' }, jsonHeaders));
      expect((odd.pages as unknown[])).toHaveLength(11);
      expect(odd.warnings).toEqual(['页数 十页 不是 1 到 200 的整数，按内容多少排版']);
      // How strictly the count is meant is passed on as well: eleven pages are "10 页左右".
      const about = await parsed(await h.post('/v1/compose', { content: deck(), pages: 10, pages_rule: 'about', toc: true }, jsonHeaders));
      expect((about.pages as unknown[])).toHaveLength(11);
      expect(about.warnings).toEqual([]);
      // The style the document was laid out in comes back, with the brand it was given.
      const styled = await parsed(await h.post('/v1/compose', { content: deck(), pages: 10, style: { theme: 'fresh', brand: { primary: '#0F766E', accent: '#F59E0B' } } }, jsonHeaders));
      expect(styled.style).toEqual({ theme: 'fresh', density: 'normal', fonts: 'sans', brand: { primary: '#0F766E', accent: '#F59E0B', onPrimary: '#FFFFFF', onAccent: '#111827' } });
      expect(String(styled.html)).toContain('data-brand="#0F766E,#F59E0B"');
    } finally {
      await h.close();
    }
  });
});

describe('http: what a render is asked of a deck, and which way a document is turned', () => {
  it('vary reaches the render, and the manifest that comes back says which pages were laid out differently; compose is told the turn', async () => {
    const h = await startHarness();
    try {
      const html = composeDocument({ toc: false, content: { title: '企业知识库试点汇报', slides: Array.from({ length: 8 }, (_, i) => ({ title: `第${i + 1}页`, bullets: [`第${i + 1}页的第一条要点`, `第${i + 1}页的第二条要点`, `第${i + 1}页的第三条要点`] })) } }).html;
      const manifestOf = async (body: Record<string, unknown>): Promise<{ relaid?: Array<{ page: number }>; health: { issues: Array<{ code: string }> } }> => {
        const entries = await zipOf(await h.post('/v1/render', { html, formats: ['pdf'], screenshot: false, ...body }, jsonHeaders));
        return JSON.parse(xmlText(entries['manifest.json'] ?? new Uint8Array())) as { relaid?: Array<{ page: number }>; health: { issues: Array<{ code: string }> } };
      };
      // Unasked, the deck is rendered as it reads: one list after another.
      const unasked = await manifestOf({});
      expect(unasked).not.toHaveProperty('relaid');
      expect(unasked.health.issues.map((issue) => issue.code)).toContain('MONOTONOUS');
      const asked = await manifestOf({ vary: true });
      expect(asked.relaid?.map((item) => item.page)).toEqual([4, 5, 7]);
      expect(asked.health.issues.map((issue) => issue.code)).not.toContain('MONOTONOUS');
      // The turn of a document's pages reaches compose in a caller's words as well.
      const composed = await parsed(await h.post('/v1/compose', { content: { title: '总结', blocks: [{ type: 'h2', text: '一' }, { type: 'p', text: '正文。' }] }, kind: 'document', orientation: '横向' }, jsonHeaders));
      expect(composed.html).toContain('data-orientation="landscape"');
      // A render body is checked before it reaches the browser.
      const refused = await h.post('/v1/render', { html, formats: ['pdf'], vary: 'yes' }, jsonHeaders);
      expect(refused.status).toBe(400);
      expect((await parsed(refused)).code).toBe('INVALID_VARY');
    } finally {
      await h.close();
    }
  }, 120_000);
});

describe('http: the job log line', () => {
  it('one line per job, with phase timings and a summary, and never the token or the content', async () => {
    const h = await startHarness();
    const secret = '这一段页面正文不应出现在日志里的一句独特的话';
    const html = `<section class="page" data-layout="bullets" data-title="日志检查"><div class="page-body"><h2>日志检查</h2><ul class="bullets"><li>${secret}</li></ul></div></section>`;
    try {
      await h.post('/v1/compose', { content: content() }, jsonHeaders);
      await h.post('/v1/render', { html, formats: ['pptx', 'pdf'], screenshot: true }, jsonHeaders);
      await h.post('/v1/docx-from-messages', { title: '标题文字', messages: [{ role: 'user', content: secret }] }, jsonHeaders);
      const render = jobLogs(h.logs, '/v1/render');
      expect(render).toHaveLength(1);
      expect(render[0]).toMatchObject({ id: expect.any(Number), outcome: 'ok', status: 200, queued_ms: expect.any(Number), run_ms: expect.any(Number), kind: 'slides', pages: 1, formats: ['pptx', 'pdf'], health_ok: true, issues: 1 });
      const phases = render[0]?.phases as Record<string, number>;
      for (const phase of ['sanitize', 'browser_open', 'load', 'measure', 'extract', 'screenshot', 'export_pptx', 'export_pdf', 'total', 'zip']) expect(phases[phase], phase).toBeGreaterThanOrEqual(0);
      // The deck names no title of its own, so it gets no cover: its three pages, and none named after the first of them.
      expect(jobLogs(h.logs, '/v1/compose')[0]).toMatchObject({ outcome: 'ok', status: 200, pages: 3, warnings: 0 });
      expect(jobLogs(h.logs, '/v1/docx-from-messages')[0]).toMatchObject({ outcome: 'ok', status: 200, messages: 1 });
      // Ids are unique and increase with each job.
      const ids = ['compose', 'render', 'docx-from-messages'].map((route) => jobLogs(h.logs, `/v1/${route}`)[0]?.id as number);
      expect(ids[1]).toBeGreaterThan(ids[0] as number);
      expect(ids[2]).toBeGreaterThan(ids[1] as number);
      const text = h.logs.join('\n');
      expect(text).not.toContain(TOKEN);
      expect(text).not.toContain(secret);
      // Requests that are not jobs (health, stats) get no job line.
      await h.get('/healthz');
      await h.get('/stats', auth);
      expect(h.logs.join('\n').split('\n').filter((line) => line.includes('"event":"job"'))).toHaveLength(3);
    } finally {
      await h.close();
    }
  });
});

describe('the service as a whole', () => {
  const configFor = (extra: Record<string, string> = {}): Config => loadConfig({ DOCUMENT_SERVICE_TOKEN: TOKEN, PORT: '0', MAX_CONCURRENCY: '1', ...extra });
  const renderBody = JSON.stringify({ html: deck, formats: ['pdf'] });

  it('shuts down gracefully: waiting jobs are refused, running ones finish, and the exit code is 0', async () => {
    const gate = latch();
    const renderer = stubRenderer(async () => {
      await gate.promise;
      return outcome(1);
    });
    const service = startService(configFor(), { renderer });
    const { host, port } = await service.listening;
    const url = `http://${host}:${port}`;
    try {
      const first = fetch(`${url}/v1/render`, { method: 'POST', headers: jsonHeaders, body: renderBody });
      await waitFor(() => service.queue.stats().running.browser === 1);
      const second = fetch(`${url}/v1/render`, { method: 'POST', headers: jsonHeaders, body: renderBody });
      await waitFor(() => service.queue.stats().waiting === 1);
      const shuttingDown = service.shutdown('test');
      const refused = await second;
      expect(refused.status).toBe(503);
      expect(await parsed(refused)).toMatchObject({ code: 'SHUTTING_DOWN' });
      gate.open();
      expect((await first).status).toBe(200);
      expect(await shuttingDown).toBe(0);
      // Nothing listens any more, and the browser is gone.
      await expect(fetch(`${url}/healthz`)).rejects.toThrow();
      expect(service.browser.isUp()).toBe(false);
      // Shutting down again answers with the same result.
      expect(await service.shutdown('again')).toBe(0);
    } finally {
      gate.open();
      await service.shutdown('cleanup');
    }
  });

  it('does not start without a token, without a browser, or on a port it cannot bind', async () => {
    expect(() => loadConfig({})).toThrow(/DOCUMENT_SERVICE_TOKEN/);
    expect(() => loadConfig({ DOCUMENT_SERVICE_TOKEN: '   ' })).toThrow(/DOCUMENT_SERVICE_TOKEN/);
    expect(() => startService(configFor({ BROWSER_PATH: 'C:/no-such-dir/chrome.exe' }))).toThrow(/BROWSER_PATH/);
    expect(() => configFor({ MAX_CONCURRENCY: '0' })).toThrow(/MAX_CONCURRENCY/);

    // A port that is taken: the failure is reported on `listening`, and shutdown still completes.
    const spare = new BrowserManager({ browserPath: pickBrowserPath(null), noSandbox: false, idleStopSeconds: 0, maxJobs: 0 });
    const holder = createApp({ token: TOKEN, maxBodyBytes: 1024, queue: new JobQueue({ browser: 1, light: 1, maxQueue: 1, timeoutMs: 1000 }), renderer: stubRenderer(async () => outcome(1)), browser: spare, startedAt: 0 });
    await new Promise<void>((resolve, reject) => {
      holder.once('error', reject);
      holder.listen(0, '127.0.0.1', () => resolve());
    });
    const taken = holder.address();
    try {
      const service = startService(configFor({ PORT: String(typeof taken === 'object' && taken ? taken.port : 0) }));
      await expect(service.listening).rejects.toThrow(/EADDRINUSE/);
      expect(await service.shutdown('listen_failed')).toBe(0);
    } finally {
      await new Promise<void>((resolve) => holder.close(() => resolve()));
      await spare.shutdown();
    }
  });

  it('the entry point exits with code 2 and says why when it cannot start; it installs nothing', async () => {
    const entry = fileURLToPath(new URL('../dist/index.js', import.meta.url));
    expect(existsSync(entry), 'dist/index.js is missing: run `npm run build` first').toBe(true);
    const run = (env: Record<string, string>): Promise<{ code: number | null; stderr: string; stdout: string }> =>
      new Promise((resolve, reject) => {
        const child = spawn(process.execPath, [entry], { cwd: ROOT, env: { PATH: process.env.PATH ?? '', SystemRoot: process.env.SystemRoot ?? '', ...env }, stdio: ['ignore', 'pipe', 'pipe'] });
        let stderr = '';
        let stdout = '';
        child.stdout.setEncoding('utf8').on('data', (chunk: string) => (stdout += chunk));
        child.stderr.setEncoding('utf8').on('data', (chunk: string) => (stderr += chunk));
        const timer = setTimeout(() => {
          child.kill();
          reject(new Error(`the entry point did not exit: ${stderr}`));
        }, 30_000);
        child.once('exit', (code) => {
          clearTimeout(timer);
          resolve({ code, stderr, stdout });
        });
      });
    const noToken = await run({});
    expect(noToken.code).toBe(2);
    expect(noToken.stderr).toContain('DOCUMENT_SERVICE_TOKEN');
    const noBrowser = await run({ DOCUMENT_SERVICE_TOKEN: TOKEN, BROWSER_PATH: 'C:/no-such-dir/chrome.exe' });
    expect(noBrowser.code).toBe(2);
    expect(noBrowser.stderr).toContain('BROWSER_PATH');
    expect(noBrowser.stdout).toBe('');
    const badLimit = await run({ DOCUMENT_SERVICE_TOKEN: TOKEN, JOB_TIMEOUT_MS: '10' });
    expect(badLimit.code).toBe(2);
    expect(badLimit.stderr).toContain('JOB_TIMEOUT_MS');
  }, 120_000);
});
