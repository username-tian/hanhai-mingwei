/**
 * Job queue with two classes:
 *   - `browser`: render jobs, bounded by MAX_CONCURRENCY, because each one holds a page in the shared browser;
 *   - `light`: compose, sanitize and Word-from-messages, which never touch the browser.
 *
 * Each class has its own slots and its own queue. Beyond MAX_QUEUE waiting jobs of
 * a class, new ones of that class are refused with 429 instead of being accepted
 * and timing out later, and a burst of renders never keeps a compose waiting.
 *
 * A slot is held from the moment a job starts until the job is settled, and a job is
 * settled by the first of three events: its work finishes, its wall-clock limit
 * passes, or its caller goes away. In the last two cases the work is told to stop
 * through its abort signal, but it is not trusted to: the caller is answered and
 * the slot freed at once, and whatever the work does afterwards is ignored. A job
 * that throws before it even returns a promise has simply failed.
 */
import { describeError, ServiceError } from '../errors.js';

export type JobClass = 'browser' | 'light';

export interface QueueLimits {
  browser: number;
  light: number;
  maxQueue: number;
  timeoutMs: number;
}

export interface QueueStats {
  waiting: number;
  running: { browser: number; light: number };
  limits: { max_concurrency: number; light_concurrency: number; max_queue: number; timeout_ms: number };
  jobs: { total: number; ok: number; failed: number; rejected: number; timed_out: number };
}

export interface JobTiming<T> {
  value: T;
  /** Time spent waiting for a slot. */
  queuedMs: number;
  /** Time spent running. */
  ranMs: number;
}

interface Waiting {
  klass: JobClass;
  start(): void;
  /** Settles a job that never got a slot. */
  refuse(err: Error): void;
}

const CLASSES: readonly JobClass[] = ['browser', 'light'];

export class JobQueue {
  private readonly running: Record<JobClass, number> = { browser: 0, light: 0 };
  private readonly waiting: Waiting[] = [];
  private readonly counters = { total: 0, ok: 0, failed: 0, rejected: 0, timed_out: 0 };
  private closing = false;
  private idleListeners: Array<() => void> = [];

  constructor(private readonly limits: QueueLimits) {}

  stats(): QueueStats {
    return {
      waiting: this.waiting.length,
      running: { browser: this.running.browser, light: this.running.light },
      limits: { max_concurrency: this.limits.browser, light_concurrency: this.limits.light, max_queue: this.limits.maxQueue, timeout_ms: this.limits.timeoutMs },
      jobs: { ...this.counters },
    };
  }

  /** Runs `work` once a slot of its class is free. Refuses at once with 429 when the queue of that class is full. */
  run<T>(klass: JobClass, work: (signal: AbortSignal) => Promise<T>, caller?: AbortSignal): Promise<JobTiming<T>> {
    if (this.closing) return Promise.reject(new ServiceError(503, 'SHUTTING_DOWN', 'the service is shutting down'));
    const queued = this.waiting.filter((job) => job.klass === klass).length;
    if (queued >= this.limits.maxQueue) {
      this.counters.rejected++;
      return Promise.reject(
        new ServiceError(429, 'QUEUE_FULL', `${queued} ${klass} job(s) are already waiting; retry later`, { class: klass, waiting: queued, max_queue: this.limits.maxQueue }),
      );
    }
    return new Promise<JobTiming<T>>((resolve, reject) => {
      const enqueued = performance.now();
      const job: Waiting = {
        klass,
        start: () => this.start(klass, work, caller, resolve, reject, enqueued),
        refuse: (err) => {
          this.counters.rejected++;
          reject(err);
        },
      };
      this.waiting.push(job);
      this.pump();
    });
  }

  /** Refuses everything still waiting, then waits for running jobs: true when all finished, false when `timeoutMs` pass first. */
  async drain(timeoutMs: number): Promise<boolean> {
    this.closing = true;
    for (const job of this.waiting.splice(0, this.waiting.length)) {
      job.refuse(new ServiceError(503, 'SHUTTING_DOWN', 'the service is shutting down'));
    }
    if (this.isEmpty()) return true;
    return new Promise<boolean>((resolve) => {
      const done = (): void => {
        clearTimeout(timer);
        resolve(true);
      };
      const timer = setTimeout(() => {
        this.idleListeners = this.idleListeners.filter((listener) => listener !== done);
        resolve(false);
      }, timeoutMs);
      this.idleListeners.push(done);
    });
  }

  private isEmpty(): boolean {
    return this.running.browser === 0 && this.running.light === 0 && this.waiting.length === 0;
  }

  /** Starts waiting jobs while their class has a free slot, oldest first. */
  private pump(): void {
    for (const klass of CLASSES) {
      while (this.running[klass] < this.limits[klass]) {
        const index = this.waiting.findIndex((job) => job.klass === klass);
        if (index < 0) break;
        const [job] = this.waiting.splice(index, 1);
        job?.start();
      }
    }
  }

  private start<T>(klass: JobClass, work: (signal: AbortSignal) => Promise<T>, caller: AbortSignal | undefined, resolve: (timing: JobTiming<T>) => void, reject: (err: unknown) => void, enqueued: number): void {
    this.running[klass]++;
    this.counters.total++;
    const began = performance.now();
    const controller = new AbortController();
    let settled = false;

    /** Ends the job the first time it is called: frees the slot, counts the outcome and answers the caller. */
    const settle = (outcome: { value: T } | { error: unknown }): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      caller?.removeEventListener('abort', onCallerGone);
      this.running[klass]--;
      if ('value' in outcome) this.counters.ok++;
      else this.counters.failed++;
      // The slot is free and the next job started before anyone is told, so a burst never leaves a slot idle.
      this.pump();
      const timing = { queuedMs: Math.round(began - enqueued), ranMs: Math.round(performance.now() - began) };
      if ('value' in outcome) resolve({ value: outcome.value, ...timing });
      else reject(outcome.error);
      const listeners = this.idleListeners;
      this.idleListeners = [];
      if (this.isEmpty()) for (const listener of listeners) listener();
      else this.idleListeners = listeners;
    };

    const timer = setTimeout(() => {
      if (settled) return;
      this.counters.timed_out++;
      const error = new ServiceError(503, 'JOB_TIMEOUT', `the job did not finish within ${this.limits.timeoutMs} ms`);
      controller.abort(error);
      settle({ error });
    }, this.limits.timeoutMs);
    timer.unref();

    const onCallerGone = (): void => {
      if (settled) return;
      const error =
        caller?.reason instanceof ServiceError ? caller.reason : new ServiceError(503, 'CLIENT_DISCONNECTED', 'the caller went away');
      controller.abort(error);
      settle({ error });
    };
    caller?.addEventListener('abort', onCallerGone, { once: true });
    if (caller?.aborted) onCallerGone();

    let running: Promise<T>;
    try {
      running = Promise.resolve(work(controller.signal));
    } catch (err) {
      // A handler that throws before returning a promise has failed like any other; the slot is not left taken.
      running = Promise.reject(err instanceof Error ? err : new Error(describeError(err)));
    }
    running.then(
      (value) => settle({ value }),
      (error: unknown) => settle({ error }),
    );
  }
}
