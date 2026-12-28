/**
 * Configuration: read once from the environment, refused when it cannot work.
 * Nothing here starts a browser or binds a port.
 */
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { afterAll, describe, expect, it } from 'vitest';
import { ConfigError, DEFAULT_MAX_BODY_BYTES, DEFAULT_PORT, detectBrowserPath, loadConfig, pickBrowserPath, resolveBrowserPath, scratchDir } from '../src/config.js';
import { SERVICE_VERSION } from '../src/version.js';

const TOKEN = 'config-test-token';
const config = (env: Record<string, string | undefined>): ReturnType<typeof loadConfig> => loadConfig(env);

describe('config: defaults', () => {
  it('binds loopback on a fixed port with safe limits when nothing is set but the token', () => {
    expect(config({ DOCUMENT_SERVICE_TOKEN: TOKEN })).toEqual({
      host: '127.0.0.1',
      port: DEFAULT_PORT,
      token: TOKEN,
      maxBodyBytes: DEFAULT_MAX_BODY_BYTES,
      maxConcurrency: 2,
      lightConcurrency: 4,
      maxQueue: 16,
      jobTimeoutMs: 120_000,
      idleStopSeconds: 60,
      browserPath: null,
      browserNoSandbox: false,
      browserMaxJobs: 500,
    });
    expect(DEFAULT_PORT).toBe(8790);
    expect(DEFAULT_MAX_BODY_BYTES).toBe(64 * 1024 * 1024);
  });

  it('reads every setting from the environment', () => {
    const env = {
      DOCUMENT_SERVICE_TOKEN: `  ${TOKEN}  `,
      HOST: '0.0.0.0',
      PORT: '9000',
      MAX_BODY_BYTES: '2048',
      MAX_CONCURRENCY: '3',
      LIGHT_CONCURRENCY: '8',
      MAX_QUEUE: '40',
      JOB_TIMEOUT_MS: '30000',
      IDLE_STOP_SECONDS: '0',
      BROWSER_PATH: 'C:/browsers/chrome.exe',
      CHROMIUM_NO_SANDBOX: '1',
      BROWSER_MAX_JOBS: '120',
    };
    expect(config(env)).toMatchObject({
      host: '0.0.0.0',
      port: 9000,
      token: TOKEN,
      maxBodyBytes: 2048,
      maxConcurrency: 3,
      lightConcurrency: 8,
      maxQueue: 40,
      jobTimeoutMs: 30_000,
      idleStopSeconds: 0,
      browserPath: 'C:/browsers/chrome.exe',
      browserNoSandbox: true,
      browserMaxJobs: 120,
    });
    // An empty value means "not set", and anything but exactly "1" leaves the sandbox on.
    expect(config({ DOCUMENT_SERVICE_TOKEN: TOKEN, PORT: '', CHROMIUM_NO_SANDBOX: 'true' })).toMatchObject({ port: DEFAULT_PORT, browserNoSandbox: false });
  });
});

describe('config: what is refused', () => {
  it('an empty token: the service will not start without one', () => {
    for (const env of [{}, { DOCUMENT_SERVICE_TOKEN: '' }, { DOCUMENT_SERVICE_TOKEN: '   ' }, { DOCUMENT_SERVICE_TOKEN: '\t\n' }]) {
      expect(() => config(env)).toThrowError(ConfigError);
      expect(() => config(env)).toThrow(/DOCUMENT_SERVICE_TOKEN/);
    }
  });

  it.each([
    ['PORT', 'abc'],
    ['PORT', '65536'],
    ['PORT', '-1'],
    ['PORT', '2.5'],
    ['MAX_BODY_BYTES', '0'],
    ['MAX_BODY_BYTES', '2048px'],
    ['MAX_CONCURRENCY', '0'],
    ['MAX_CONCURRENCY', '9'],
    ['LIGHT_CONCURRENCY', '0'],
    ['MAX_QUEUE', '-1'],
    ['MAX_QUEUE', '10001'],
    ['JOB_TIMEOUT_MS', '999'],
    ['JOB_TIMEOUT_MS', '3600001'],
    ['IDLE_STOP_SECONDS', '86401'],
    ['BROWSER_MAX_JOBS', '-1'],
  ])('%s=%j', (name, value) => {
    try {
      config({ DOCUMENT_SERVICE_TOKEN: TOKEN, [name]: value });
      throw new Error(`expected ${name}=${String(value)} to be refused`);
    } catch (err) {
      expect(err).toBeInstanceOf(ConfigError);
      expect((err as Error).message).toContain(name);
    }
  });

  it('port 0 is allowed: it binds any free port', () => {
    expect(config({ DOCUMENT_SERVICE_TOKEN: TOKEN, PORT: '0' }).port).toBe(0);
    expect(config({ DOCUMENT_SERVICE_TOKEN: TOKEN, BROWSER_PATH: '  ' }).browserPath).toBeNull();
  });
});

describe('config: the browser executable', () => {
  const dir = mkdtempSync(join(tmpdir(), 'document-service-config-'));
  afterAll(() => rmSync(dir, { recursive: true, force: true }));

  it('the first browser among the well-known locations is found automatically', () => {
    const found = detectBrowserPath();
    // This suite runs where the browser suites run, so a browser is installed.
    expect(found).not.toBeNull();
    expect(basename(found ?? '')).toMatch(/^(msedge|chrome|chromium|chromium-browser|google-chrome(-stable)?|chrome-headless-shell|headless_shell)(\.exe)?$/);
    expect(pickBrowserPath(null)).toBe(found);
  });

  it('a configured path must be absolute, exist, and be named like a Chromium-based browser', () => {
    expect(() => resolveBrowserPath('chrome.exe')).toThrow(/absolute path/);
    expect(() => resolveBrowserPath(join(tmpdir(), 'no-such-dir', 'chrome.exe'))).toThrow(/does not exist/);
    // Something that exists but is not a browser.
    expect(() => resolveBrowserPath(process.execPath)).toThrow(/Chromium-based browser/);
    expect(() => resolveBrowserPath(join(tmpdir(), 'firefox.exe'))).toThrow(/Chromium-based browser/);
    expect(() => resolveBrowserPath(`C:/browsers/chro${'\0'}me.exe`)).toThrow(/NUL/);
    // A file with a browser's name in a temporary directory is accepted; nothing is executed here.
    const fake = join(dir, 'chrome.exe');
    writeFileSync(fake, '');
    const native = process.platform === 'win32' ? fake.replaceAll('/', '\\') : fake;
    expect(resolveBrowserPath(fake)).toBe(native);
    expect(resolveBrowserPath(`${fake.replaceAll('\\', '/')}/`)).toBe(native);
  });
});

describe('config: housekeeping', () => {
  it('the scratch directory follows TMPDIR, else the system temporary directory', () => {
    const saved = process.env.TMPDIR;
    try {
      process.env.TMPDIR = '';
      expect(scratchDir()).toBe(tmpdir() || '/tmp');
      process.env.TMPDIR = '  ';
      expect(scratchDir()).toBe(tmpdir() || '/tmp');
      process.env.TMPDIR = join(tmpdir(), 'elsewhere');
      expect(scratchDir()).toBe(join(tmpdir(), 'elsewhere'));
    } finally {
      if (saved === undefined) delete process.env.TMPDIR;
      else process.env.TMPDIR = saved;
    }
  });

  it('the service version is the package version', () => {
    const pkg = JSON.parse(readFileSync(fileURLToPath(new URL('../package.json', import.meta.url)), 'utf8')) as { version: string };
    expect(SERVICE_VERSION).toMatch(/^\d+\.\d+\.\d+$/);
    expect(SERVICE_VERSION).toBe(pkg.version);
  });
});
