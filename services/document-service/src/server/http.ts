/**
 * HTTP surface: JSON in over loopback, JSON / ZIP / DOCX out.
 *
 * Every request but /healthz must carry the bearer token (compared in constant
 * time). Bodies are capped (413), invalid input is a 400 or 422 with a stable
 * code, a full queue is a 429, and every job is bounded by the queue's timeout
 * and aborted when its caller goes away. One log line is written per job with
 * its phase timings; request bodies and page content are never logged.
 */
import { createHash, timingSafeEqual } from 'node:crypto';
import { createServer, type IncomingMessage, type Server, type ServerResponse } from 'node:http';
import { memoryUsage } from 'node:process';
import type { BrowserManager } from '../browser/manager.js';
import { composeDocument } from '../document/compose.js';
import { promptSets } from '../document/prompts.js';
import { sanitizeDocument } from '../document/sanitize.js';
import { buildDocxFromMessages, parseMessagesRequest } from '../export/docx.js';
import { ServiceError } from '../errors.js';
import { log, logError } from '../log.js';
import type { Renderer } from '../render/render.js';
import { SERVICE_VERSION } from '../version.js';
import { type JobQueue, type JobClass } from './queue.js';

export interface Services {
  token: string;
  maxBodyBytes: number;
  queue: JobQueue;
  renderer: Renderer;
  browser: BrowserManager;
  startedAt: number;
}

interface Reply {
  status: number;
  type: string;
  body: Buffer | string;
  /** Extra response headers. */
  headers?: Record<string, string>;
  /** Phase durations for the job log line. */
  phases?: Record<string, number>;
  /** Further fields for the job log line. */
  summary?: Record<string, unknown>;
}

type Handler = (body: Record<string, unknown>, signal: AbortSignal) => Promise<Reply> | Reply;

interface Route {
  method: 'GET' | 'POST';
  path: string;
  /** Job class; null means the route is served directly, without queueing. */
  klass: JobClass | null;
  auth: boolean;
  handler: Handler;
}

const JSON_TYPE = 'application/json; charset=utf-8';
const ZIP_TYPE = 'application/zip';
const DOCX_TYPE = 'application/vnd.openxmlformats-officedocument.wordprocessingml.document';
const RETRY_AFTER_SECONDS = '2';

const json = (value: unknown, status = 200): Reply => ({ status, type: JSON_TYPE, body: JSON.stringify(value) });

const isRecord = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value);

const routes = (services: Services): Route[] => [
  {
    method: 'GET', path: '/healthz', klass: null, auth: false,
    handler: () => json({ ok: true, version: SERVICE_VERSION, uptime_seconds: Math.round(process.uptime()) }),
  },
  {
    method: 'GET', path: '/stats', klass: null, auth: true,
    handler: async () => {
      const browser = await services.browser.memory();
      return json({
        service: 'document-service',
        version: SERVICE_VERSION,
        uptime_seconds: Math.round(process.uptime()),
        jobs_since_start: services.queue.stats().jobs.total,
        queue: services.queue.stats(),
        browser: services.browser.stats(),
        // `browser_rss_bytes` adds the working set of every browser process, so the browser program
        // is counted once per process that maps it: on Linux it reads several times too high for
        // capacity planning. `browser_private_bytes` is what the browser has to itself. Both are
        // null while the browser is down.
        memory: {
          node_rss_bytes: memoryUsage().rss,
          browser_rss_bytes: browser?.rss ?? null,
          browser_private_bytes: browser?.private ?? null,
        },
        limits: { max_body_bytes: services.maxBodyBytes },
      });
    },
  },
  {
    method: 'GET', path: '/v1/prompt-sets', klass: null, auth: true,
    handler: () => json(promptSets()),
  },
  {
    method: 'POST', path: '/v1/compose', klass: 'light', auth: true,
    handler: (body) => {
      const result = composeDocument({
        content: body.content, kind: body.kind, style: body.style, layout_hints: body.layout_hints, orientation: body.orientation,
        cover: body.cover, toc: body.toc, header_footer: body.header_footer, pages: body.pages, pages_rule: body.pages_rule,
      });
      return {
        ...json({ html: result.html, pages: result.pages, decisions: result.decisions, warnings: result.warnings, recovered: result.recovered, style: result.style }),
        summary: { pages: result.pages.length, warnings: result.warnings.length },
      };
    },
  },
  {
    method: 'POST', path: '/v1/sanitize', klass: 'light', auth: true,
    handler: (body) => {
      const clean = sanitizeDocument(body.html);
      const count = (list: Array<{ count: number }>): number => list.reduce((sum, item) => sum + item.count, 0);
      return {
        ...json({ html: clean.html, removed: clean.removed, repaired: clean.repaired, pages: clean.pages }),
        summary: { pages: clean.pages, removed: count(clean.removed), repaired: count(clean.repaired) },
      };
    },
  },
  {
    method: 'POST', path: '/v1/render', klass: 'browser', auth: true,
    handler: async (body, signal) => {
      const result = await services.renderer.render(
        { html: body.html, formats: body.formats, dpi: body.dpi, screenshot: body.screenshot, fit_pages: body.fit_pages, vary: body.vary },
        { signal },
      );
      const errors = result.manifest.health.issues.filter((issue) => issue.severity === 'error').length;
      return {
        status: 200,
        type: ZIP_TYPE,
        body: Buffer.from(result.zip),
        headers: { 'Content-Disposition': 'attachment; filename="render.zip"' },
        phases: result.timings,
        summary: {
          kind: result.manifest.kind,
          pages: result.manifest.pages.length,
          formats: result.manifest.files.filter((file) => file.format !== 'png').map((file) => file.format),
          health_ok: result.manifest.health.ok,
          issues: result.manifest.health.issues.length,
          errors,
        },
      };
    },
  },
  {
    method: 'POST', path: '/v1/docx-from-messages', klass: 'light', auth: true,
    handler: async (body) => {
      const input = parseMessagesRequest(body);
      const bytes = await buildDocxFromMessages(input);
      return {
        status: 200,
        type: DOCX_TYPE,
        body: Buffer.from(bytes),
        headers: { 'Content-Disposition': 'attachment; filename="conversation.docx"' },
        summary: { messages: input.messages.length },
      };
    },
  },
];

/** True when the request carries the service token. Both sides are hashed first, so the comparison never depends on where they differ. */
function authorized(req: IncomingMessage, token: string): boolean {
  const header = req.headers.authorization;
  const presented = typeof header === 'string' && /^Bearer\s+/i.test(header) ? header.replace(/^Bearer\s+/i, '').trim() : '';
  const digest = (value: string): Buffer => createHash('sha256').update(value, 'utf8').digest();
  return timingSafeEqual(digest(presented), digest(token));
}

function readBody(req: IncomingMessage, maxBytes: number): Promise<Buffer> {
  return new Promise((resolve, reject) => {
    const declared = Number(req.headers['content-length']);
    if (Number.isFinite(declared) && declared > maxBytes) {
      reject(new ServiceError(413, 'PAYLOAD_TOO_LARGE', `the request body is larger than ${maxBytes} bytes`, { limit_bytes: maxBytes }));
      return;
    }
    const chunks: Buffer[] = [];
    let size = 0;
    const cleanup = (): void => {
      req.off('data', onData);
      req.off('end', onEnd);
      req.off('error', onError);
    };
    const onData = (chunk: Buffer): void => {
      size += chunk.length;
      if (size > maxBytes) {
        cleanup();
        reject(new ServiceError(413, 'PAYLOAD_TOO_LARGE', `the request body is larger than ${maxBytes} bytes`, { limit_bytes: maxBytes }));
      } else {
        chunks.push(chunk);
      }
    };
    const onEnd = (): void => {
      cleanup();
      resolve(Buffer.concat(chunks));
    };
    const onError = (): void => {
      cleanup();
      reject(new ServiceError(400, 'REQUEST_ABORTED', 'the request body could not be read'));
    };
    req.on('data', onData);
    req.on('end', onEnd);
    req.on('error', onError);
  });
}

function parseJsonBody(raw: Buffer): Record<string, unknown> {
  if (!raw.length) throw new ServiceError(400, 'INVALID_BODY', 'request body must be a JSON object');
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw.toString('utf8'));
  } catch {
    throw new ServiceError(400, 'INVALID_JSON', 'the request body is not valid JSON');
  }
  if (!isRecord(parsed)) throw new ServiceError(400, 'INVALID_BODY', 'request body must be a JSON object');
  return parsed;
}

const send = (res: ServerResponse, status: number, type: string, body: Buffer, headers: Record<string, string> = {}): void => {
  if (res.headersSent) return;
  res.writeHead(status, { 'Content-Type': type, 'Content-Length': body.length, 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff', ...headers });
  res.end(body);
};

const sendError = (res: ServerResponse, err: unknown, extra: Record<string, string> = {}): void => {
  const known = err instanceof ServiceError;
  const status = known ? err.status : 500;
  const body = JSON.stringify({ code: known ? err.code : 'INTERNAL', message: known ? err.message : 'internal error', detail: known ? err.detail : null });
  const headers: Record<string, string> = {
    ...extra,
    ...(status === 401 ? { 'WWW-Authenticate': 'Bearer realm="document-service"' } : {}),
    ...(status === 429 ? { 'Retry-After': RETRY_AFTER_SECONDS } : {}),
    // A body refused mid-stream is not worth reading to the end.
    ...(status === 413 ? { Connection: 'close' } : {}),
  };
  send(res, status, JSON_TYPE, Buffer.from(body), headers);
};

/** The HTTP server for the given services. Callers own listen/close; tests pass an ephemeral port. */
export function createApp(services: Services): Server {
  const table = routes(services);
  let jobId = 0;

  const serve = async (req: IncomingMessage, res: ServerResponse): Promise<void> => {
    const started = performance.now();
    const method = (req.method ?? 'GET').toUpperCase();
    const path = (req.url ?? '/').split('?')[0]?.replace(/\/+$/, '') || '/';
    const matching = table.filter((route) => route.path === path);
    if (!matching.length) {
      sendError(res, new ServiceError(404, 'NOT_FOUND', `no route for ${path}`));
      return;
    }
    const route = matching.find((candidate) => candidate.method === method);
    if (!route) {
      sendError(res, new ServiceError(405, 'METHOD_NOT_ALLOWED', `${method} is not allowed for ${path}`), { Allow: matching.map((candidate) => candidate.method).join(', ') });
      return;
    }
    if (route.auth && !authorized(req, services.token)) {
      sendError(res, new ServiceError(401, 'UNAUTHORIZED', 'a valid bearer token is required'));
      return;
    }

    // The job is abandoned when the caller closes the connection before the response is finished.
    const caller = new AbortController();
    res.on('close', () => {
      if (!res.writableFinished) caller.abort(new ServiceError(503, 'CLIENT_DISCONNECTED', 'the caller went away'));
    });

    const isJob = route.klass !== null;
    const id = isJob ? ++jobId : 0;
    const finishLog = (fields: Record<string, unknown>): void => {
      if (isJob) log('job', { id, job: route.path, ms: Math.round(performance.now() - started), ...fields });
    };

    try {
      const body: Record<string, unknown> = route.method === 'POST' ? parseJsonBody(await readBody(req, services.maxBodyBytes)) : {};
      // `async` turns a handler that throws outright into a rejected promise, which is what the queue settles.
      const invoke = async (signal: AbortSignal): Promise<Reply> => route.handler(body, signal);
      if (route.klass) {
        const timing = await services.queue.run(route.klass, invoke, caller.signal);
        const reply = timing.value;
        send(res, reply.status, reply.type, Buffer.isBuffer(reply.body) ? reply.body : Buffer.from(reply.body), reply.headers);
        finishLog({ outcome: 'ok', status: reply.status, queued_ms: timing.queuedMs, run_ms: timing.ranMs, phases: reply.phases ?? {}, ...reply.summary });
      } else {
        const reply = await invoke(caller.signal);
        send(res, reply.status, reply.type, Buffer.isBuffer(reply.body) ? reply.body : Buffer.from(reply.body), reply.headers);
      }
    } catch (err) {
      if (err instanceof ServiceError) {
        // Nothing to answer once the caller is gone; the disconnect itself was the abort reason.
        if (!res.writableEnded && !res.destroyed) sendError(res, err);
        finishLog({ outcome: err.status === 503 && err.code === 'CLIENT_DISCONNECTED' ? 'abandoned' : 'error', status: err.status, code: err.code, error: err.message });
        return;
      }
      logError('job_failed', err, { id, job: route.path });
      if (!res.writableEnded && !res.destroyed) sendError(res, err);
      finishLog({ outcome: 'error', status: 500, code: 'INTERNAL' });
    }
    // Whatever is left of a body that was refused is discarded, so the socket can close cleanly.
    if (!req.readableEnded) req.resume();
  };

  const server = createServer((req, res) => {
    void serve(req, res);
  });
  // A request may legitimately take as long as a job plus the body transfer.
  server.requestTimeout = services.queue.stats().limits.timeout_ms + 60_000;
  server.headersTimeout = 60_000;
  return server;
}
