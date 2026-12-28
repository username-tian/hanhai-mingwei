/**
 * Entry point. The process refuses to start without an access token and
 * without a browser binary to launch: it never installs or downloads anything.
 *
 * The browser is started lazily by the first render job and stopped again
 * after the configured idle period, so an idle service holds no browser.
 */
import { loadConfig } from './config.js';
import { describeError } from './errors.js';
import { startService } from './server/app.js';

function main(): void {
  const service = (() => {
    try {
      return startService(loadConfig());
    } catch (err) {
      // A startup failure is reported and the process exits; nothing is left running.
      process.stderr.write(`document-service: ${describeError(err)}\n`);
      return process.exit(2);
    }
  })();

  service.listening.catch((err: unknown) => {
    process.stderr.write(`document-service: ${describeError(err)}\n`);
    void service.shutdown('listen_failed').then((code) => process.exit(code || 2));
  });
  process.on('SIGINT', () => void service.shutdown('SIGINT').then((code) => process.exit(code)));
  process.on('SIGTERM', () => void service.shutdown('SIGTERM').then((code) => process.exit(code)));
}

main();
