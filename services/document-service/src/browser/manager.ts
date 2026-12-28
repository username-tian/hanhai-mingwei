/**
 * The one shared browser: started lazily on the first job, reused by every job,
 * stopped after a configurable idle period.
 *
 * The browser is launched by this process (fixed argument list, never through a
 * shell) and driven over the DevTools protocol. Every document opened through
 * `openPage` is cut off from the outside four times over, independently:
 *   1. the page's own JavaScript cannot run at all (context-level switch);
 *   2. a Content-Security-Policy in the document allows nothing but inline CSS
 *      and `data:` images;
 *   3. every request that is not a `data:` URL is aborted and recorded;
 *   4. the browser cannot resolve any host: its resolver maps every name to
 *      "not found", numeric addresses included (measured: with the other layers
 *      off, even `http://127.0.0.1/…` fails with ERR_NAME_NOT_RESOLVED). For the
 *      browser the network is absent; the DevTools connection is made by this
 *      process, not by the browser, and is not affected.
 */
import { execFile, spawn, type ChildProcess } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { createServer, type Server } from 'node:net';
import { join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { promisify } from 'node:util';
import { chromium, type Browser, type Page } from 'playwright-core';
import { scratchDir } from '../config.js';
import { ServiceError } from '../errors.js';
import { log, logError } from '../log.js';
import { processTreeMemory, type TreeMemory } from './memory.js';

const execFileP = promisify(execFile);

/** Switches for the network guards. Production leaves all of them on; tests flip them one at a time. */
export interface GuardSwitches {
  /** Content-Security-Policy meta tag in the loaded document. Default true. */
  csp?: boolean;
  /** Abort and record every non-`data:` request. Default true. */
  intercept?: boolean;
}

export interface OpenOptions {
  viewport: { width: number; height: number };
  /** Screenshot scale: dpi / 96. Layout is measured in CSS px regardless. */
  deviceScaleFactor: number;
  guards?: GuardSwitches;
}

export interface OpenedPage {
  page: Page;
  /** Requests the guards refused (URLs) and Content-Security-Policy violations, in order. */
  blocked: string[];
  close(): Promise<void>;
}

export interface BrowserStats {
  up: boolean;
  /** Jobs served since the browser was started. */
  jobs: number;
  /** Job pages open right now. */
  active: number;
  startedAt: string | null;
  pid: number | null;
  version: string | null;
  lastError: string | null;
}

export interface ManagerOptions {
  browserPath: string;
  noSandbox: boolean;
  idleStopSeconds: number;
  /** Recycle the browser after this many jobs (0 = never). */
  maxJobs: number;
}

/** The policy every loaded document carries. Inline CSS and embedded images only. */
export const CSP_POLICY = "default-src 'none'; img-src data:; style-src 'unsafe-inline'; font-src data:; media-src data:; base-uri 'none'; form-action 'none'";
const CSP_META = `<meta http-equiv="Content-Security-Policy" content="${CSP_POLICY}">`;

/** Puts the Content-Security-Policy first in the document's head. Idempotent. */
export function withCsp(html: string): string {
  if (html.includes(CSP_META)) return html;
  const headAt = html.search(/<head[^>]*>/i);
  if (headAt >= 0) {
    const end = html.indexOf('>', headAt) + 1;
    return `${html.slice(0, end)}\n${CSP_META}${html.slice(end)}`;
  }
  return `${CSP_META}\n${html}`;
}

// Shorter than the timeout of a browser step, so that a browser that never opens anything is reported as exactly that.
const START_TIMEOUT_MS = 25_000;

const freePort = async (): Promise<number> =>
  new Promise((resolve, reject) => {
    const server: Server = createServer();
    server.on('error', reject);
    server.listen(0, '127.0.0.1', () => {
      const address = server.address();
      const port = typeof address === 'object' && address ? address.port : 0;
      server.close(() => resolve(port));
    });
  });

export class BrowserManager {
  private browser: Browser | null = null;
  private proc: ChildProcess | null = null;
  private profileDir: string | null = null;
  private starting: Promise<Browser> | null = null;
  private stopping: Promise<void> | null = null;
  private idleTimer: NodeJS.Timeout | null = null;
  private active = 0;
  private jobs = 0;
  private startedAt = 0;
  private version: string | null = null;
  private pid: number | null = null;
  private lastError: string | null = null;
  private stopped = false;

  constructor(
    private readonly options: ManagerOptions,
    private readonly hooks: { onIdleStop?: () => void } = {},
  ) {}

  stats(): BrowserStats {
    return {
      up: this.isUp(),
      jobs: this.jobs,
      active: this.active,
      startedAt: this.startedAt ? new Date(this.startedAt).toISOString() : null,
      pid: this.pid,
      version: this.version,
      lastError: this.lastError,
    };
  }

  isUp(): boolean {
    return !!this.browser && this.browser.isConnected();
  }

  /** Root process id of the browser, for memory accounting; null while it is down. */
  processId(): number | null {
    return this.isUp() ? this.pid : null;
  }

  async openPage(options: OpenOptions): Promise<OpenedPage> {
    if (this.stopped) throw new ServiceError(503, 'SHUTTING_DOWN', 'the service is shutting down');
    this.clearIdleTimer();
    // A long-lived browser is recycled now and then so a slow leak cannot accumulate.
    if (this.options.maxJobs > 0 && this.jobs >= this.options.maxJobs && this.active === 0) await this.stop();
    let browser: Browser;
    try {
      browser = await this.acquire();
    } catch (err) {
      this.lastError = err instanceof Error ? err.message : String(err);
      throw err;
    }
    const context = await browser.newContext({
      viewport: options.viewport,
      deviceScaleFactor: options.deviceScaleFactor,
      // Nothing a page contains may execute: the service drives it only through the DevTools protocol.
      javaScriptEnabled: false,
      serviceWorkers: 'block',
      colorScheme: 'light',
      reducedMotion: 'reduce',
      locale: 'zh-CN',
      isMobile: false,
      hasTouch: false,
    });
    const blocked: string[] = [];
    const guards = options.guards ?? {};
    if (guards.intercept !== false) {
      await context.route('**/*', (route) => {
        const url = route.request().url();
        if (url.startsWith('data:')) return route.continue();
        blocked.push(url.slice(0, 500));
        return route.abort('blockedbyclient');
      });
    }
    const page = await context.newPage();
    if (guards.csp !== false) {
      const session = await context.newCDPSession(page);
      session.on('Log.entryAdded', (event: { entry?: { source?: string; text?: string } }) => {
        if (event.entry?.source === 'security') blocked.push(`csp: ${(event.entry.text ?? '').slice(0, 500)}`);
      });
      await session.send('Log.enable');
    }
    this.active += 1;
    this.jobs += 1;
    let closed = false;
    const close = async (): Promise<void> => {
      if (closed) return;
      closed = true;
      try {
        await context.close();
      } catch {
        // The browser may already be gone; nothing is left open in that case.
      }
      this.active = Math.max(0, this.active - 1);
      if (this.active === 0) this.scheduleIdleStop();
    };
    return { page, blocked, close };
  }

  /**
   * Memory of the browser process tree, or null while the browser is down or
   * when it cannot be measured. `rss` adds the working set of every process,
   * which counts the browser program once per process that maps it; `private`
   * is what the tree has to itself.
   */
  async memory(): Promise<TreeMemory | null> {
    const pid = this.processId();
    if (pid === null) return null;
    return processTreeMemory(pid);
  }

  /** Stops the browser if it is running. Safe to call at any time. */
  async stop(): Promise<void> {
    this.clearIdleTimer();
    if (this.stopping) return this.stopping;
    const browser = this.browser;
    const proc = this.proc;
    const profileDir = this.profileDir;
    this.browser = null;
    this.proc = null;
    this.profileDir = null;
    this.pid = null;
    this.version = null;
    this.stopping = (async () => {
      if (browser) {
        await Promise.race([
          browser.close().catch(() => undefined),
          sleep(3_000).then(() => undefined),
        ]);
      }
      if (stillRunning(proc)) {
        try {
          proc.kill('SIGKILL');
        } catch {
          // Already exiting.
        }
      }
      await sleep(300);
      // Only a process that is known to be alive is killed by its id: the id of one that ended may belong to someone else by now.
      if (stillRunning(proc)) await killTree(proc.pid);
      if (profileDir) {
        for (let attempt = 0; attempt < 5; attempt++) {
          try {
            rmSync(profileDir, { recursive: true, force: true });
            break;
          } catch {
            await sleep(200);
          }
        }
      }
    })().finally(() => {
      this.stopping = null;
    });
    return this.stopping;
  }

  /** Definitive shutdown: no further pages can be opened. */
  async shutdown(): Promise<void> {
    this.stopped = true;
    await this.stop();
  }

  private scheduleIdleStop(): void {
    if (this.options.idleStopSeconds <= 0) return;
    this.clearIdleTimer();
    const timer = setTimeout(() => {
      this.idleTimer = null;
      if (this.active > 0) return;
      this.hooks.onIdleStop?.();
      void this.stop().catch((err: unknown) => logError('browser_stop_failed', err));
    }, this.options.idleStopSeconds * 1000);
    timer.unref();
    this.idleTimer = timer;
  }

  private clearIdleTimer(): void {
    if (this.idleTimer) clearTimeout(this.idleTimer);
    this.idleTimer = null;
  }

  private async acquire(): Promise<Browser> {
    if (this.stopping) await this.stopping;
    if (this.browser?.isConnected()) return this.browser;
    if (!this.starting) {
      this.starting = this.launch().finally(() => {
        this.starting = null;
      });
    }
    return this.starting;
  }

  private async launch(): Promise<Browser> {
    const port = await freePort();
    const profileDir = mkdtempSync(join(scratchDir(), 'docsvc-browser-'));
    this.profileDir = profileDir;
    const args = [
      '--headless=new',
      `--remote-debugging-port=${port}`,
      `--user-data-dir=${profileDir}`,
      '--disable-gpu',
      '--no-first-run',
      '--no-default-browser-check',
      '--hide-scrollbars',
      '--force-device-scale-factor=1',
      '--force-color-profile=srgb',
      '--disable-background-networking',
      '--disable-background-timer-throttling',
      '--disable-backgrounding-occluded-windows',
      '--disable-renderer-backgrounding',
      '--disable-breakpad',
      '--disable-client-side-phishing-detection',
      // Without this, Edge runs one renderer per built-in extension for as long as it lives:
      // seven processes and about 300 MB that never lay out a page (measured).
      '--disable-component-extensions-with-background-pages',
      '--disable-component-update',
      '--disable-sync',
      '--disable-default-apps',
      '--disable-extensions',
      '--disable-search-engine-choice-screen',
      '--metrics-recording-only',
      '--mute-audio',
      '--disable-dev-shm-usage',
      // No credential store of the operating system is asked or written, whatever the machine has.
      '--password-store=basic',
      '--use-mock-keychain',
      '--no-service-autorun',
      '--no-proxy-server',
      // The browser must behave as if the machine had no network: every host fails to resolve, numeric addresses included.
      '--host-resolver-rules=MAP * ~NOTFOUND',
      ...(this.options.noSandbox ? ['--no-sandbox'] : []),
      'about:blank',
    ];
    const started = Date.now();
    const proc = spawn(this.options.browserPath, args, { stdio: ['ignore', 'ignore', 'pipe'], shell: false, windowsHide: true });
    this.proc = proc;
    // A holder, not a bare variable: what the exit callback records must be seen as changed here.
    const exit: { ended: { code: number | null; signal: NodeJS.Signals | null } | null } = { ended: null };
    // What the browser last wrote is the only explanation there is when it cannot start.
    let said = '';
    proc.stderr?.on('data', (chunk: Buffer) => {
      said = `${said}${chunk.toString('utf8')}`.slice(-SAID_KEEP_CHARS);
    });
    const onExit = (code: number | null, signal: NodeJS.Signals | null): void => {
      exit.ended = { code, signal };
      if (this.proc === proc) {
        this.lastError = code === null ? `browser was killed by ${signal ?? 'a signal'}` : `browser exited with code ${code}`;
        log('browser_exited', { code, signal, pid: proc.pid });
      }
    };
    proc.once('exit', onExit);
    for (;;) {
      const { ended } = exit;
      if (ended) {
        // A browser that cannot get its sandbox, for one, aborts before it opens anything: it says why and is killed by a signal.
        throw new ServiceError(
          500,
          'BROWSER_START',
          ended.code === null ? `the browser was killed during startup (${ended.signal ?? 'a signal'})` : `the browser exited during startup with code ${ended.code}`,
          { reason: complaint(said) },
        );
      }
      try {
        const browser = await chromium.connectOverCDP(`http://127.0.0.1:${port}`);
        browser.on('disconnected', () => {
          if (this.browser === browser) {
            this.browser = null;
            this.pid = null;
            this.version = null;
          }
        });
        this.browser = browser;
        this.version = browser.version();
        this.pid = proc.pid ?? null;
        this.jobs = 0;
        this.startedAt = Date.now();
        this.lastError = null;
        log('browser_started', { ms: Date.now() - started, pid: this.pid, version: this.version });
        return browser;
      } catch (err) {
        if (Date.now() - started > START_TIMEOUT_MS) {
          proc.kill('SIGKILL');
          throw new ServiceError(500, 'BROWSER_START', `the browser did not start within ${START_TIMEOUT_MS} ms`, {
            reason: complaint(said) ?? (err instanceof Error ? err.message.slice(0, 200) : String(err)),
          });
        }
        await sleep(100);
      }
    }
  }
}

const SAID_KEEP_CHARS = 4096;

/** False once the process has ended, by an exit code or by a signal. */
const stillRunning = (proc: ChildProcess | null): proc is ChildProcess => !!proc && proc.exitCode === null && proc.signalCode === null;

/**
 * The line of a browser's output that says what went wrong: its first fatal
 * line, else the last line it wrote. Null when it wrote nothing.
 */
export function complaint(output: string): string | null {
  // Chromium prefixes each line with process, thread and time; the crash handler's own complaints are not the browser's.
  const lines = output
    .split(/\r?\n/)
    .map((line) => line.replace(/^\[\d+:\d+:[\d/]+\.\d+:?/, '').trim())
    .filter((line) => line && !/^chrome_crashpad_handler|^Try '/.test(line));
  return (lines.find((line) => /^FATAL\b/i.test(line)) ?? lines.at(-1) ?? '').slice(0, 300) || null;
}

/** Kills a process and everything it started. Used only when the browser ignored a normal close. */
async function killTree(pid: number | undefined): Promise<void> {
  if (pid === undefined) return;
  try {
    if (process.platform === 'win32') await execFileP('taskkill', ['/PID', String(pid), '/T', '/F'], { windowsHide: true, timeout: 10_000 });
    else await execFileP('pkill', ['-KILL', '-P', String(pid)], { timeout: 10_000 });
  } catch {
    // The tree is gone already.
  }
}
