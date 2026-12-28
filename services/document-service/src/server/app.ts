/**
 * Service assembly: config in, a listening HTTP server plus a graceful
 * `shutdown()` out. The entry point only wires signals to `shutdown`, so the
 * same code path is what tests exercise.
 */
import type { AddressInfo } from 'node:net';
import type { Server } from 'node:http';
import { setTimeout as sleep } from 'node:timers/promises';
import { BrowserManager } from '../browser/manager.js';
import { pickBrowserPath, type Config } from '../config.js';
import { log, logError } from '../log.js';
import { Renderer } from '../render/render.js';
import { createApp } from './http.js';
import { JobQueue } from './queue.js';

/** How long a shutdown waits for running jobs. */
const SHUTDOWN_GRACE_MS = 20_000;
/** How long a shutdown waits for connections that are still sending a response. */
const CONNECTION_GRACE_MS = 5_000;

export interface RunningService {
  config: Config;
  server: Server;
  browser: BrowserManager;
  queue: JobQueue;
  /** Resolves with the bound address once listening. */
  listening: Promise<{ host: string; port: number }>;
  /**
   * Stops accepting requests, refuses what is still waiting, lets running jobs
   * finish within the grace period, waits for their responses to be sent, and
   * stops the browser. Resolves with the process exit code: 0 when everything
   * finished, 1 otherwise. Once it resolves, the port is free.
   */
  shutdown(reason: string): Promise<number>;
}

/** What a caller may substitute for the parts the entry point builds itself. Tests hold a render open or make it fail. */
export interface ServiceOptions {
  renderer?: Renderer;
}

/** Listens on `config.host:config.port`. Throws ConfigError when there is no browser to launch (nothing is installed or downloaded). */
export function startService(config: Config, options: ServiceOptions = {}): RunningService {
  const browserPath = pickBrowserPath(config.browserPath);
  const browser = new BrowserManager(
    { browserPath, noSandbox: config.browserNoSandbox, idleStopSeconds: config.idleStopSeconds, maxJobs: config.browserMaxJobs },
    { onIdleStop: () => log('browser_stopped', { reason: 'idle' }) },
  );
  const queue = new JobQueue({ browser: config.maxConcurrency, light: config.lightConcurrency, maxQueue: config.maxQueue, timeoutMs: config.jobTimeoutMs });
  const server = createApp({ token: config.token, maxBodyBytes: config.maxBodyBytes, queue, renderer: options.renderer ?? new Renderer(browser), browser, startedAt: Date.now() });

  const listening = new Promise<{ host: string; port: number }>((resolve, reject) => {
    server.once('error', reject);
    server.listen(config.port, config.host, () => {
      server.off('error', reject);
      const address = server.address() as AddressInfo | null;
      log('listening', {
        host: config.host, port: address?.port ?? config.port, browser: browserPath,
        max_concurrency: config.maxConcurrency, light_concurrency: config.lightConcurrency,
        max_queue: config.maxQueue, job_timeout_ms: config.jobTimeoutMs, idle_stop_seconds: config.idleStopSeconds,
        max_body_bytes: config.maxBodyBytes, browser_no_sandbox: config.browserNoSandbox,
      });
      resolve({ host: config.host, port: address?.port ?? config.port });
    });
  });

  let shutdownStarted: Promise<number> | null = null;
  const shutdown = (reason: string): Promise<number> => {
    if (shutdownStarted) return shutdownStarted;
    log('shutdown_started', { reason });
    // No new connections from here on; the close event comes when the last connection is gone.
    const closed = new Promise<void>((resolve) => server.once('close', () => resolve()));
    server.close(() => undefined);
    server.closeIdleConnections();
    shutdownStarted = (async () => {
      try {
        const drained = await queue.drain(SHUTDOWN_GRACE_MS);
        // Responses already sent may still be on their way out. Connections that carry nothing are
        // dropped now; the rest get a moment to finish, and no longer.
        server.closeIdleConnections();
        await Promise.race([closed, sleep(CONNECTION_GRACE_MS)]);
        server.closeAllConnections();
        await browser.shutdown();
        log('shutdown_complete', { drained });
        return drained ? 0 : 1;
      } catch (err) {
        logError('shutdown_failed', err);
        return 1;
      }
    })();
    return shutdownStarted;
  };

  return { config, server, browser, queue, listening, shutdown };
}
