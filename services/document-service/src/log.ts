/**
 * Structured logging: one JSON object per line, jobs and lifecycle events only.
 * Never log request bodies, page content or the access token.
 */

type Fields = Record<string, unknown>;

const write = (stream: NodeJS.WriteStream, event: string, fields: Fields): void => {
  let line: string;
  try {
    line = JSON.stringify({ ts: new Date().toISOString(), event, ...fields });
  } catch {
    line = JSON.stringify({ ts: new Date().toISOString(), event, warning: 'unserialisable fields dropped' });
  }
  stream.write(`${line}\n`);
};

export function log(event: string, fields: Fields = {}): void {
  write(process.stdout, event, fields);
}

export function logError(event: string, err: unknown, fields: Fields = {}): void {
  write(process.stderr, event, { ...fields, error: err instanceof Error ? `${err.name}: ${err.message}` : String(err) });
}
