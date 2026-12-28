import { act, renderHook } from '@testing-library/react';
import { TextDecoderStream, ReadableStream } from 'node:stream/web';
import message from '@/components/ui/message';
import { useSendMessageWithSse } from '../logic-hooks';

// jsdom has no web streams beyond the TransformStream the setup provides.
Object.assign(globalThis, {
  TextDecoderStream,
  ReadableStream,
  Response: globalThis.Response ?? { error: () => ({ ok: false, status: 0 }) },
});

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const mockFetch = jest.fn();
const mockError = message.error as jest.Mock;

const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';
const CompletionUrl = '/api/v1/chatbots/bot-1/completions';
const Body = { session_id: 'session-1', question: 'What is the quota?' };

function streamResponse(frames: string[]) {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      frames.forEach((frame) => controller.enqueue(encoder.encode(frame)));
      controller.close();
    },
  });
  // A stream body is not JSON: reading it as a whole fails.
  const json = () => Promise.reject(new SyntaxError('Unexpected token d'));
  return {
    ok: true,
    status: 200,
    statusText: 'OK',
    body,
    clone: () => ({ json }),
  } as unknown as Response;
}

function errorResponse(status: number, statusText: string, body: unknown) {
  const json = () => Promise.resolve(body);
  const response = { ok: false, status, statusText, clone: () => ({ json }) };
  return response as unknown as Response;
}

async function sendOnce(frames: string[]) {
  mockFetch.mockResolvedValue(streamResponse(frames));
  const { result } = renderHook(() => useSendMessageWithSse());
  let res: Awaited<ReturnType<typeof result.current.send>>;
  await act(async () => {
    res = await result.current.send(CompletionUrl, Body);
  });
  return { res, result };
}

describe('useSendMessageWithSse', () => {
  beforeEach(() => {
    mockFetch.mockReset();
    mockError.mockReset();
    Object.assign(globalThis, { fetch: mockFetch });
  });

  it('shows the 429 frame the stream ends on and reports the request as failed', async () => {
    const { res, result } = await sendOnce([
      'data: {"data":{"answer":"Partial "}}\n\n',
      `data: {"code":429,"message":${JSON.stringify(QuotaMessage)},"data":false,"error_code":"quota_exceeded"}\n\n`,
      'data:[DONE]\n\n',
    ]);

    expect(mockError).toHaveBeenCalledTimes(1);
    expect(mockError).toHaveBeenCalledWith(QuotaMessage, {
      duration: 10000,
    });
    expect(res).toMatchObject({
      response: { status: 200 },
      data: { code: 429, message: QuotaMessage, status: 200 },
    });
    expect(result.current.done).toBe(true);
    // The composer restores this question on failure. Never append a
    // buffered fragment to the preceding, already completed chat turn.
    expect(result.current.answer.answer).toBeUndefined();
  });

  it.each([
    [403, 'you are not allowed to use this model'],
    [503, '模型网关不可用，请稍后重试'],
  ])(
    'shows the message of a %s answered before any frame',
    async (status, text) => {
      mockFetch.mockResolvedValue(
        errorResponse(status, 'Refused', { code: status, message: text }),
      );
      const { result } = renderHook(() => useSendMessageWithSse());
      let res: Awaited<ReturnType<typeof result.current.send>>;
      await act(async () => {
        res = await result.current.send(CompletionUrl, Body);
      });

      expect(mockError).toHaveBeenCalledWith(text, { duration: 10000 });
      expect(res).toMatchObject({
        response: { status },
        data: { code: status, message: text },
      });
      expect(result.current.done).toBe(true);
    },
  );

  it('falls back to the status text when the server said nothing', async () => {
    mockFetch.mockResolvedValue(
      errorResponse(502, 'Bad Gateway', '<html>Bad Gateway</html>'),
    );
    const { result } = renderHook(() => useSendMessageWithSse());
    await act(async () => {
      await result.current.send(CompletionUrl, Body);
    });

    expect(mockError).toHaveBeenCalledWith('Bad Gateway', {
      duration: undefined,
    });
  });

  it('stays quiet while the stream answers', async () => {
    const { res, result } = await sendOnce([
      'data: {"data":{"answer":"All "}}\n\n',
      'data: {"data":{"answer":"good"}}\n\n',
      'data: {"code":0,"data":true}\n\n',
      'data:[DONE]\n\n',
    ]);

    expect(mockError).not.toHaveBeenCalled();
    expect(result.current.answer.answer).toBe('All good');
    expect(res?.data.code).toBe(0);
  });

  it.each([
    ['partial answer', 'data: {"data":{"answer":"partial"}}\n\n'],
    ['empty result', 'data:[DONE]\n\n'],
    [
      'another session',
      'data: {"data":{"answer":"wrong","session_id":"other"}}\n\ndata:[DONE]\n\n',
    ],
  ])('rejects %s without hanging or claiming success', async (_, frame) => {
    const { res, result } = await sendOnce([frame]);
    expect(res?.data.code).toBe(-1);
    expect(result.current.done).toBe(true);
    expect(result.current.answer.answer).not.toBe('wrong');
    expect(mockError).toHaveBeenCalledTimes(1);
  });

  it('stops reading after a stream failure and starts the next answer cleanly', async () => {
    const { result } = await sendOnce([
      'data: {"data":{"answer":"old"}}\n\ndata:[DONE]\n\n',
    ]);
    mockFetch.mockResolvedValueOnce(
      streamResponse(['data: {"data":{"answer":"new"}}\n\ndata:[DONE]\n\n']),
    );
    await act(async () => {
      await result.current.send(CompletionUrl, Body);
    });
    expect(result.current.answer.answer).toBe('new');
  });
});
