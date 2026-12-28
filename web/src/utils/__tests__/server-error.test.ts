import {
  getServerErrorMessage,
  getRequestErrorMessage,
  isRefusalFrame,
  readResponseErrorFrame,
  readStreamErrorFrame,
  StreamError,
} from '../server-error';

const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';

describe('readStreamErrorFrame', () => {
  it('reads the frame a refused stream ends on', () => {
    expect(
      readStreamErrorFrame({
        code: 429,
        message: QuotaMessage,
        data: false,
        error_code: 'quota_exceeded',
      }),
    ).toEqual({
      code: 429,
      message: QuotaMessage,
      errorCode: 'quota_exceeded',
    });
  });

  it('keeps a refusal message word for word', () => {
    const frame = readStreamErrorFrame({
      code: 429,
      message: QuotaMessage,
      error_code: 'quota_exceeded',
    });

    expect(frame?.message).toBe(QuotaMessage);
    expect(new StreamError(frame!).message).toBe(QuotaMessage);
  });

  it.each([
    ['an answer frame', { data: { answer: 'Hello' } }],
    ['the end marker', '[DONE]'],
    ['a success envelope', { code: 0, data: true }],
    ['a frame with only data', { data: false }],
    ['text', 'data'],
    ['nothing', undefined],
  ])('returns undefined for %s', (_name, payload) => {
    expect(readStreamErrorFrame(payload)).toBeUndefined();
  });

  it('reports an error frame that carries no error_code', () => {
    expect(readStreamErrorFrame({ code: 100, message: 'Failed' })).toEqual({
      code: 100,
      message: 'Failed',
      errorCode: undefined,
    });
  });
});

describe('readResponseErrorFrame', () => {
  it('reads a refusal that was answered whole', () => {
    expect(
      readResponseErrorFrame(
        { code: 403, message: 'you are not allowed to use this model' },
        403,
      ),
    ).toEqual({
      code: 403,
      message: 'you are not allowed to use this model',
      errorCode: undefined,
    });
  });

  it.each([
    ['a body that is not JSON', 'Bad Gateway'],
    ['a successful body', { code: 0, data: [] }],
    ['nothing', undefined],
  ])('returns undefined for %s', (_name, body) => {
    expect(readResponseErrorFrame(body, 502)).toBeUndefined();
  });
});

describe('getServerErrorMessage', () => {
  it('returns the message of an error body', () => {
    expect(getServerErrorMessage({ code: 503, message: 'Gateway down' })).toBe(
      'Gateway down',
    );
  });

  it.each([
    ['a blank message', { code: 503, message: '   ' }],
    ['no message', { code: 503 }],
    ['a non-text message', { code: 503, message: 42 }],
    ['text', 'Gateway down'],
    ['nothing', null],
  ])('returns undefined for %s', (_name, body) => {
    expect(getServerErrorMessage(body)).toBeUndefined();
  });
});

describe('getRequestErrorMessage', () => {
  it("prefers what the server said over the request library's own text", () => {
    const error = {
      message: 'Request failed with status code 429',
      response: { data: { code: 429, message: QuotaMessage } },
    };

    expect(getRequestErrorMessage(error, error.message)).toBe(QuotaMessage);
  });

  it('falls back when the server said nothing', () => {
    expect(getRequestErrorMessage(new Error('boom'), 'boom')).toBe('boom');
    expect(getRequestErrorMessage({}, 'fallback')).toBe('fallback');
  });
});

describe('isRefusalFrame', () => {
  it.each([
    ['a not-allowed status', { code: 403, message: 'no' }],
    ['a quota status', { code: 429, message: 'no' }],
    ['an unavailable status', { code: 503, message: 'no' }],
    [
      'a gateway error code',
      { code: 500, message: 'no', errorCode: 'unavailable' },
    ],
  ])('recognizes %s', (_name, frame) => {
    expect(isRefusalFrame(frame)).toBe(true);
  });

  it('does not mistake another failure for a refusal', () => {
    expect(isRefusalFrame({ code: 100, message: 'Bad request' })).toBe(false);
  });
});
