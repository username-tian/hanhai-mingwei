/**
 * Error type carried by every failure this service reports to a caller.
 * `status` is the HTTP status, `code` a stable machine-readable string,
 * `detail` optional structured context (never secrets, never page content beyond a short excerpt).
 */
export type ErrorStatus = 400 | 401 | 404 | 405 | 408 | 413 | 422 | 429 | 500 | 503;

export class ServiceError extends Error {
  readonly status: ErrorStatus;
  readonly code: string;
  readonly detail: unknown;

  constructor(status: ErrorStatus, code: string, message: string, detail: unknown = null) {
    super(message);
    this.name = 'ServiceError';
    this.status = status;
    this.code = code;
    this.detail = detail;
  }
}

export const badRequest = (code: string, message: string, detail: unknown = null): ServiceError =>
  new ServiceError(400, code, message, detail);

export const unprocessable = (code: string, message: string, detail: unknown = null): ServiceError =>
  new ServiceError(422, code, message, detail);

/** Short, log-safe description of any thrown value. */
export function describeError(err: unknown): string {
  if (err instanceof ServiceError) return `${err.code}: ${err.message}`;
  if (err instanceof Error) return `${err.name}: ${err.message || '(no message)'}`;
  if (typeof err === 'string') return err;
  try {
    return JSON.stringify(err) ?? String(err);
  } catch {
    return String(err);
  }
}
