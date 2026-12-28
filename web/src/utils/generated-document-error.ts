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
 * What goes wrong with a generated document, said to the user. The server's
 * messages are English, so each is mapped to a text of the interface's
 * language here. What the model gateway says when it refuses (a model that may
 * not be used, a quota that is used up, a gateway that is down) is the one
 * exception: it names the limit and how much of it is spent, and is shown as
 * it is.
 */

import { GatewayRefusalCode } from './server-error';

type Translate = (key: string) => string;

/** The codes the generated documents answer with, in the body of an HTTP 200.
 *  None is a request that was not answered at all. */
export enum GeneratedDocumentErrorCode {
  None = 0,
  BadRequest = 400,
  Unauthorized = 401,
  Forbidden = 403,
  NotFound = 404,
  Conflict = 409,
  TooManyRequests = 429,
  ServerError = 500,
  ServiceUnavailable = 503,
}

/** The second word of a text's key under `generatedDocument.error`. */
export enum GeneratedDocumentErrorKey {
  Network = 'network',
  BadRequest = 'badRequest',
  UnsupportedFormat = 'unsupportedFormat',
  Empty = 'empty',
  UnknownTag = 'unknownTag',
  DatasetsNotLinkable = 'datasetsNotLinkable',
  Unauthorized = 'unauthorized',
  Forbidden = 'forbidden',
  NotFound = 'notFound',
  Conflict = 'conflict',
  Expired = 'expired',
  NotReady = 'notReady',
  AlreadySaved = 'alreadySaved',
  NotReviseable = 'notReviseable',
  TooLong = 'tooLong',
  CutOff = 'cutOff',
  Busy = 'busy',
  NotExpired = 'notExpired',
  NotAgain = 'notAgain',
  TooManyRequests = 'tooManyRequests',
  ServerError = 'serverError',
  ServiceUnavailable = 'serviceUnavailable',
  ServiceRefused = 'serviceRefused',
  ServiceNoFile = 'serviceNoFile',
  Interrupted = 'interrupted',
  ModelFailed = 'modelFailed',
  Unknown = 'unknown',
}

/** What went wrong: the code the server answered with, what it said, and the
 *  gateway's own name for a refusal when the message is one. */
export type GeneratedDocumentErrorSource = {
  code: number;
  message: string;
  errorCode?: string;
};

/** A call on the generated documents that did not go well. */
export class GeneratedDocumentError extends Error {
  readonly code: number;
  readonly errorCode?: string;

  constructor(source: GeneratedDocumentErrorSource) {
    super(source.message);
    this.name = 'GeneratedDocumentError';
    this.code = source.code;
    this.errorCode = source.errorCode;
  }
}

/** Cached titles and previews must disappear when the server refuses access. */
export function isDocumentAccessLost(error: unknown): boolean {
  if (!error) return false;
  const { code } = toGeneratedDocumentError(error);
  return (
    code === GeneratedDocumentErrorCode.Unauthorized ||
    code === GeneratedDocumentErrorCode.Forbidden ||
    code === GeneratedDocumentErrorCode.NotFound
  );
}

type ErrorBody = { code?: unknown; message?: unknown; error_code?: unknown };

function readErrorBody(body: unknown, status: number) {
  if (!body || typeof body !== 'object') {
    return undefined;
  }
  const { code, message, error_code: errorCode } = body as ErrorBody;
  return {
    code: typeof code === 'number' ? code : status,
    message: typeof message === 'string' ? message : '',
    errorCode: typeof errorCode === 'string' ? errorCode : undefined,
  };
}

/**
 * Reads the error out of anything a call threw: the document error a reader
 * raised, a request the server did not answer 200 (its JSON body says why), or
 * a request that never reached the server.
 */
export function toGeneratedDocumentError(
  error: unknown,
): GeneratedDocumentError {
  if (error instanceof GeneratedDocumentError) {
    return error;
  }
  const failed = error as {
    response?: { data?: unknown; status?: number };
  } | null;
  const status = failed?.response?.status;
  const body = readErrorBody(failed?.response?.data, status ?? 0);
  if (body && (body.code || body.message)) {
    return new GeneratedDocumentError(body);
  }
  // Nothing readable was answered. With a status the request failed on the
  // way; without one it never reached a server, which no server code says.
  return new GeneratedDocumentError({
    code: status ?? GeneratedDocumentErrorCode.None,
    message: '',
  });
}

// Reads a blob as text with a FileReader: it reads one in every environment
// the code runs in, where `Blob.text()` is not.
function readBlobText(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as string);
    reader.onerror = () => reject(reader.error);
    reader.readAsText(blob);
  });
}

/**
 * A file or a page is asked for as a blob, so an error comes back as a blob of
 * JSON too. Reads the error out of such a blob; undefined for the real thing.
 */
export async function readGeneratedDocumentBlobError(
  blob: Blob,
): Promise<GeneratedDocumentError | undefined> {
  if (!blob.type.includes('json')) {
    return undefined;
  }
  try {
    const body = readErrorBody(JSON.parse(await readBlobText(blob)), 0);
    return body?.code ? new GeneratedDocumentError(body) : undefined;
  } catch {
    return undefined;
  }
}

/** Check the response before the filename and MIME from the chat are applied.
 * A successful HTTP response can still be an error page or an empty body. */
export async function getDocumentDownloadError(
  blob: Blob,
  filename: string | undefined,
  t: Translate,
  expectedSize?: number,
): Promise<string | undefined> {
  if (!(blob instanceof Blob) || !blob.size) {
    return t('generatedDocument.invalidDownload');
  }
  const type = blob.type.split(';')[0].trim().toLowerCase();
  if (type.includes('json') && !/\.json$/i.test(filename ?? '')) {
    const error = await readGeneratedDocumentBlobError(blob);
    return error
      ? getGeneratedDocumentErrorMessage(error, t)
      : t('generatedDocument.invalidDownload');
  }
  if (type === 'text/html' && !/\.html?$/i.test(filename ?? '')) {
    return t('generatedDocument.invalidDownload');
  }
  // An intermediary may label an error response as octet-stream. Check
  // bounded slices only. The renderer remains responsible for the contents.
  const office = /\.(docx|pptx|xlsx)$/i.test(filename ?? '');
  const pdf = /\.pdf$/i.test(filename ?? '');
  if (!office && !pdf) return;
  if (expectedSize && expectedSize > 0 && expectedSize !== blob.size) {
    return t('generatedDocument.invalidDownload');
  }
  const [start, end] = await Promise.all([
    readBlobText(blob.slice(0, 5)),
    // A ZIP end record is followed by at most 65,535 comment bytes.
    readBlobText(blob.slice(office ? -65557 : -1024)),
  ]);
  const complete = office
    ? start.startsWith('PK\x03\x04') && end.includes('PK\x05\x06')
    : start === '%PDF-' && end.includes('%%EOF');
  if (!complete) return t('generatedDocument.invalidDownload');
}

const said =
  (phrase: string) =>
  (message: string): boolean =>
    message.includes(phrase);

// The server's messages, in the order they are told apart: a message that
// says a document "has not expired" also says "expired", so it goes first.
const MessageRules: Array<{
  is: (message: string) => boolean;
  key: GeneratedDocumentErrorKey;
}> = [
  {
    is: said('cannot be generated again'),
    key: GeneratedDocumentErrorKey.NotAgain,
  },
  { is: said('has not expired'), key: GeneratedDocumentErrorKey.NotExpired },
  {
    is: said('cannot be generated'),
    key: GeneratedDocumentErrorKey.UnsupportedFormat,
  },
  {
    is: said('nothing to make a document of'),
    key: GeneratedDocumentErrorKey.Empty,
  },
  {
    is: said('this tag was not offered'),
    key: GeneratedDocumentErrorKey.UnknownTag,
  },
  {
    is: said('datasets cannot be linked here'),
    key: GeneratedDocumentErrorKey.DatasetsNotLinkable,
  },
  { is: said('is not finished'), key: GeneratedDocumentErrorKey.NotReady },
  {
    is: said('was already saved'),
    key: GeneratedDocumentErrorKey.AlreadySaved,
  },
  { is: said('revise whole'), key: GeneratedDocumentErrorKey.TooLong },
  // A model that used up what it was allowed to write: the answer stops
  // before it is complete, three times over.
  { is: said('cut off'), key: GeneratedDocumentErrorKey.CutOff },
  {
    is: said('cannot be revised'),
    key: GeneratedDocumentErrorKey.NotReviseable,
  },
  { is: said('was already started'), key: GeneratedDocumentErrorKey.Busy },
  { is: said('expired'), key: GeneratedDocumentErrorKey.Expired },
  {
    is: said('the document service is unavailable'),
    key: GeneratedDocumentErrorKey.ServiceUnavailable,
  },
  {
    is: said('the document service refused the request'),
    key: GeneratedDocumentErrorKey.ServiceRefused,
  },
  {
    is: said('the document service made no'),
    key: GeneratedDocumentErrorKey.ServiceNoFile,
  },
  {
    is: said('the generation was interrupted'),
    key: GeneratedDocumentErrorKey.Interrupted,
  },
];

// What a failure of the model that writes the document comes to.
const ModelFailureRules: Array<(message: string) => boolean> = [
  said('the model'),
  said('cannot write a document'),
];

/** Whether the message is the model gateway's own refusal. */
export function isModelGatewayMessage(
  message: string,
  errorCode?: string,
): boolean {
  if (
    errorCode &&
    Object.values(GatewayRefusalCode).includes(errorCode as GatewayRefusalCode)
  ) {
    return true;
  }
  return (
    message.includes('you are not allowed to use this model') ||
    message.includes('the model was not found') ||
    message.includes('the model gateway is unavailable') ||
    (message.includes('quota') && message.includes('exceeded'))
  );
}

function matchRule(message: string) {
  return MessageRules.find((rule) => rule.is(message))?.key;
}

/** The text's key for a call that did not go well. What the server said comes
 *  first: the same code means different things, and a 409 may be a document
 *  that expired as well as one that is still being made. */
export function getGeneratedDocumentErrorKey(
  source?: GeneratedDocumentErrorSource,
): GeneratedDocumentErrorKey {
  const key = source?.message ? matchRule(source.message) : undefined;
  if (key) {
    return key;
  }
  switch (source?.code) {
    case GeneratedDocumentErrorCode.BadRequest:
      return GeneratedDocumentErrorKey.BadRequest;
    case GeneratedDocumentErrorCode.Unauthorized:
      return GeneratedDocumentErrorKey.Unauthorized;
    case GeneratedDocumentErrorCode.Forbidden:
      return GeneratedDocumentErrorKey.Forbidden;
    case GeneratedDocumentErrorCode.NotFound:
      return GeneratedDocumentErrorKey.NotFound;
    case GeneratedDocumentErrorCode.Conflict:
      return GeneratedDocumentErrorKey.Conflict;
    case GeneratedDocumentErrorCode.TooManyRequests:
      return GeneratedDocumentErrorKey.TooManyRequests;
    case GeneratedDocumentErrorCode.ServerError:
      return GeneratedDocumentErrorKey.ServerError;
    case GeneratedDocumentErrorCode.ServiceUnavailable:
      return GeneratedDocumentErrorKey.ServiceUnavailable;
    case GeneratedDocumentErrorCode.None:
      return GeneratedDocumentErrorKey.Network;
    default:
      return GeneratedDocumentErrorKey.Unknown;
  }
}

/** Says a call that did not go well. The gateway's refusals are quoted. */
export function getGeneratedDocumentErrorMessage(
  source: GeneratedDocumentErrorSource | undefined,
  t: Translate,
): string {
  const message = source?.message ?? '';
  if (isModelGatewayMessage(message, source?.errorCode)) {
    return message;
  }
  return t(`generatedDocument.error.${getGeneratedDocumentErrorKey(source)}`);
}

/**
 * Says why a generation failed, from the reason the server kept with the
 * failed document. A reason that is not known here is the only explanation
 * there is, so it is said as it is.
 */
export function getGeneratedDocumentFailureText(
  reason: string | undefined,
  t: Translate,
): string {
  const message = reason ?? '';
  if (isModelGatewayMessage(message)) {
    return message;
  }
  const key =
    matchRule(message) ??
    (ModelFailureRules.some((is) => is(message))
      ? GeneratedDocumentErrorKey.ModelFailed
      : undefined);
  return key ? t(`generatedDocument.error.${key}`) : message;
}
