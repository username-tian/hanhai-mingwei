/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

/**
 * How the model gateway's refusals reach the frontend, so that every caller
 * shows the gateway's own words. A refusal that arrives before any frame is an
 * HTTP 403 (model not allowed), 429 (quota used up) or 503 (gateway
 * unavailable) whose JSON body carries the message. A stream that already
 * started ends with a frame that has the same number under `code`, the
 * gateway's name for the refusal under `error_code`, and the message.
 *
 * A quota message says which limit was hit and how much of it is used, so it is
 * always shown as it is.
 */

/** The HTTP statuses, and the application codes, of a gateway refusal. */
export const GatewayRefusalStatuses = [403, 429, 503] as const;

export type GatewayRefusalStatus = (typeof GatewayRefusalStatuses)[number];

/** The gateway's names for its refusals, as a stream frame's `error_code`. */
export enum GatewayRefusalCode {
  NotAllowed = 'not_allowed',
  QuotaExceeded = 'quota_exceeded',
  Unavailable = 'unavailable',
}

export function isGatewayRefusalStatus(
  status: number | null | undefined,
): status is GatewayRefusalStatus {
  return (
    typeof status === 'number' &&
    GatewayRefusalStatuses.includes(status as GatewayRefusalStatus)
  );
}

/** The error frame that ends a stream: its `code` is a non-zero number. */
export type StreamErrorFrame = {
  code: number;
  message: string;
  errorCode?: string;
};

/**
 * Reads the error frame out of a parsed stream payload, or returns undefined
 * for a frame that carries data.
 */
export function readStreamErrorFrame(
  payload: unknown,
): StreamErrorFrame | undefined {
  if (!payload || typeof payload !== 'object') {
    return undefined;
  }
  const { code, error_code: errorCode } = payload as {
    code?: unknown;
    error_code?: unknown;
  };
  if (typeof code !== 'number' || code === 0) {
    return undefined;
  }
  return {
    code,
    message: getServerErrorMessage(payload) ?? '',
    errorCode: typeof errorCode === 'string' ? errorCode : undefined,
  };
}

/**
 * A stream that ended on its error frame. Thrown by the stream readers, so a
 * caller that treats the end of a stream as success cannot skip the frame.
 */
export class StreamError extends Error {
  readonly frame: StreamErrorFrame;

  constructor(frame: StreamErrorFrame) {
    super(frame.message);
    this.name = 'StreamError';
    this.frame = frame;
  }
}

export function isStreamError(error: unknown): error is StreamError {
  return error instanceof StreamError;
}

/** The message a JSON error body carries, when it carries one. */
export function getServerErrorMessage(body: unknown): string | undefined {
  if (!body || typeof body !== 'object') {
    return undefined;
  }
  const { message } = body as { message?: unknown };
  return typeof message === 'string' && message.trim() ? message : undefined;
}

/**
 * The message of a failed request: what the server said when it said
 * something, and `fallback` otherwise. Reads the body of an axios error.
 */
export function getRequestErrorMessage(error: unknown, fallback: string) {
  const response = (
    error as { response?: { data?: unknown } } | null | undefined
  )?.response;
  return getServerErrorMessage(response?.data) ?? fallback;
}

/**
 * Reads what the server answered, or fails with the server's words. An answer
 * whose code is not 0 is a failure, so a page can tell a failed request from an
 * answer that has nothing in it, and shows that message in its error state.
 */
export async function unwrapServerAnswer<T>(
  send: () => Promise<{ data: { code: number; message: string; data: T } }>,
) {
  try {
    const { data } = await send();
    if (data.code !== 0) {
      throw new Error(data.message);
    }
    return data.data;
  } catch (error) {
    throw new Error(
      getRequestErrorMessage(
        error,
        error instanceof Error ? error.message : String(error),
      ),
    );
  }
}

/** The error frame of a response that was answered whole instead of streamed. */
export function readResponseErrorFrame(
  body: unknown,
  status: number,
): StreamErrorFrame | undefined {
  if (!body || typeof body !== 'object') {
    return undefined;
  }
  const { code, error_code: errorCode } = body as {
    code?: unknown;
    error_code?: unknown;
  };
  if (typeof code !== 'number' || code === 0) {
    return undefined;
  }
  return {
    code: status || code,
    message: getServerErrorMessage(body) ?? '',
    errorCode: typeof errorCode === 'string' ? errorCode : undefined,
  };
}

/** Told when the server refused a request for lack of permission. */
export const PermissionRefusedEvent = 'hanhai-mingwei:permission-refused';

export function announcePermissionRefused() {
  window.dispatchEvent(new Event(PermissionRefusedEvent));
}

/**
 * How long a refusal is kept on screen, in seconds. A quota message names the
 * limit and what was used of it, which takes longer to read than a status.
 */
export const RefusalToastDurationSeconds = 10;

export function isRefusalFrame(frame: StreamErrorFrame) {
  return (
    isGatewayRefusalStatus(frame.code) ||
    Object.values(GatewayRefusalCode).includes(
      frame.errorCode as GatewayRefusalCode,
    )
  );
}
