/**
 * Runtime configuration, read once from the environment.
 * The service refuses to start without an access token.
 */
import { accessSync, constants as fsConstants } from 'node:fs';
import { existsSync, readdirSync, type Dirent } from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import { basename, isAbsolute, join, win32 } from 'node:path';

export const DEFAULT_PORT = 8790;
export const DEFAULT_MAX_BODY_BYTES = 64 * 1024 * 1024;

export interface Config {
  host: string;
  port: number;
  /** Bearer token callers must present. Never logged. */
  token: string;
  maxBodyBytes: number;
  /** Browser jobs that may run at the same time (render). 1–2 recommended. */
  maxConcurrency: number;
  /** Light jobs (compose / sanitize / docx-from-messages) that may run at the same time. */
  lightConcurrency: number;
  /** Jobs waiting beyond this are refused with 429. */
  maxQueue: number;
  /** Hard wall-clock limit for one job. */
  jobTimeoutMs: number;
  /** The shared browser is stopped after this many idle seconds (0 = never). */
  idleStopSeconds: number;
  /** Browser executable; null = auto-detect on first use. */
  browserPath: string | null;
  /** Add --no-sandbox to the browser (containers without user namespaces). */
  browserNoSandbox: boolean;
  /** Recycle the shared browser after this many jobs (0 = never). */
  browserMaxJobs: number;
}

export class ConfigError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'ConfigError';
  }
}

const intEnv = (env: NodeJS.ProcessEnv, name: string, fallback: number, min: number, max: number): number => {
  const raw = env[name];
  if (raw === undefined || raw.trim() === '') return fallback;
  const value = Number(raw);
  if (!Number.isInteger(value) || value < min || value > max) {
    throw new ConfigError(`${name} must be an integer between ${min} and ${max}`);
  }
  return value;
};

export function loadConfig(env: NodeJS.ProcessEnv = process.env): Config {
  const token = String(env.DOCUMENT_SERVICE_TOKEN ?? '').trim();
  if (!token) {
    throw new ConfigError('DOCUMENT_SERVICE_TOKEN is empty: set a non-empty bearer token before starting the service');
  }
  const browserPath = env.BROWSER_PATH?.trim();
  return {
    // 0 binds any free port; the bound port is in the "listening" log line.
    host: env.HOST?.trim() || '127.0.0.1',
    port: intEnv(env, 'PORT', DEFAULT_PORT, 0, 65535),
    token,
    maxBodyBytes: intEnv(env, 'MAX_BODY_BYTES', DEFAULT_MAX_BODY_BYTES, 1024, 1024 * 1024 * 1024),
    maxConcurrency: intEnv(env, 'MAX_CONCURRENCY', 2, 1, 8),
    lightConcurrency: intEnv(env, 'LIGHT_CONCURRENCY', 4, 1, 32),
    maxQueue: intEnv(env, 'MAX_QUEUE', 16, 0, 10_000),
    jobTimeoutMs: intEnv(env, 'JOB_TIMEOUT_MS', 120_000, 1000, 3_600_000),
    idleStopSeconds: intEnv(env, 'IDLE_STOP_SECONDS', 60, 0, 86_400),
    browserPath: browserPath || null,
    browserNoSandbox: env.CHROMIUM_NO_SANDBOX === '1',
    browserMaxJobs: intEnv(env, 'BROWSER_MAX_JOBS', 500, 0, 1_000_000),
  };
}

/**
 * Executable names this service is willing to launch. The configured path is
 * treated as untrusted: it must be absolute and end in one of these names, and
 * nothing from it is ever passed through a shell.
 */
const ALLOWED_BROWSER_FILES = new Set([
  'msedge.exe',
  'chrome.exe',
  'msedge',
  'chrome',
  'google-chrome',
  'google-chrome-stable',
  'chromium',
  'chromium-browser',
  'chrome-headless-shell',
  'headless_shell',
]);

/** Validates a configured browser path; throws ConfigError when it is not usable. */
export function resolveBrowserPath(configured: string): string {
  if (configured.includes('\0')) throw new ConfigError('BROWSER_PATH must not contain NUL');
  // A trailing separator is accepted and dropped, so the answer is one path however it was written.
  const trimmed = configured.trim().replace(/[\\/]+$/, '');
  if (!/^[A-Za-z]:[\\/]/.test(trimmed) && !trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    throw new ConfigError('BROWSER_PATH must be an absolute path');
  }
  const name = basename(trimmed).toLowerCase();
  if (!ALLOWED_BROWSER_FILES.has(name)) {
    throw new ConfigError(`BROWSER_PATH must point at a Chromium-based browser, not "${name}"`);
  }
  if (!existsSync(trimmed)) {
    throw new ConfigError('BROWSER_PATH does not exist');
  }
  return process.platform === 'win32' ? win32.normalize(trimmed) : trimmed;
}

const isExecutable = (file: string): boolean => {
  try {
    accessSync(file, fsConstants.X_OK);
    return true;
  } catch {
    return false;
  }
};

/** Entries of a directory, or none where there is no such directory. */
const listDir = (path: string): Dirent[] => {
  try {
    return readdirSync(path, { withFileTypes: true });
  } catch {
    return [];
  }
};

/** First existing, allowed browser binary among the well-known install locations. */
export function detectBrowserPath(): string | null {
  const env = process.env;
  const candidates: string[] = [];
  if (process.platform === 'win32') {
    const roots = [env.PROGRAMFILES, env['PROGRAMFILES(X86)'], env.LOCALAPPDATA].filter((v): v is string => !!v);
    for (const root of roots) {
      candidates.push(join(root, 'Google', 'Chrome', 'Application', 'chrome.exe'));
      candidates.push(join(root, 'Microsoft', 'Edge', 'Application', 'msedge.exe'));
    }
    // Browsers already downloaded by a Playwright install, newest revision first.
    const cache = join(env.LOCALAPPDATA ?? homedir(), 'ms-playwright');
    const revisions = listDir(cache)
      .filter((entry) => entry.isDirectory() && /^chromium-\d+$/.test(entry.name))
      .map((entry) => Number(entry.name.slice('chromium-'.length)))
      .sort((a, b) => b - a);
    for (const rev of revisions) candidates.push(join(cache, `chromium-${rev}`, 'chrome-win', 'chrome.exe'));
  } else if (process.platform === 'darwin') {
    candidates.push('/Applications/Google Chrome.app/Contents/MacOS/Google Chrome');
    candidates.push('/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge');
    candidates.push(join(homedir(), 'Library', 'Caches', 'ms-playwright', 'chromium', 'chrome-mac', 'Chromium.app', 'Contents', 'MacOS', 'Chromium'));
  } else {
    candidates.push('/usr/bin/chromium', '/usr/bin/chromium-browser', '/usr/bin/google-chrome', '/usr/bin/google-chrome-stable');
    const caches = ['/ms-playwright', join(env.XDG_CACHE_HOME ?? join(homedir(), '.cache'), 'ms-playwright')];
    for (const cache of caches) {
      const names = listDir(cache)
        .map((entry) => entry.name)
        .filter((name) => /^chromium-\d+$/.test(name))
        .sort((a, b) => Number(b.split('-')[1]) - Number(a.split('-')[1]));
      for (const name of names) {
        // Playwright names the directory of its 64-bit Chromium builds chrome-linux64; older ones are chrome-linux.
        candidates.push(join(cache, name, 'chrome-linux64', 'chrome'));
        candidates.push(join(cache, name, 'chrome-linux', 'chrome'));
        candidates.push(join(cache, name, 'chrome-linux', 'headless_shell'));
      }
    }
  }
  for (const candidate of candidates) {
    if (!isAbsolute(candidate) || !existsSync(candidate) || !isExecutable(candidate)) continue;
    if (!ALLOWED_BROWSER_FILES.has(basename(candidate).toLowerCase())) continue;
    return candidate;
  }
  return null;
}

/** The browser this process will launch: the configured one, else the first one found. */
export function pickBrowserPath(configured: string | null): string {
  if (configured) return resolveBrowserPath(configured);
  const found = detectBrowserPath();
  if (!found) {
    throw new ConfigError('no Chromium-based browser found: install one or set BROWSER_PATH to its executable');
  }
  return found;
}

/** Scratch directory for browser profiles and job files. Overridable for read-only root filesystems. */
export const scratchDir = (): string => (process.env.TMPDIR?.trim() || tmpdir()) || '/tmp';
