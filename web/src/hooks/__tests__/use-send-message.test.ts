import { act, renderHook } from '@testing-library/react';
import { ReadableStream, TextDecoderStream } from 'node:stream/web';
import { useSendMessageBySSE } from '../use-send-message';

// jsdom has no web streams beyond the TransformStream the setup provides.
Object.assign(globalThis, { TextDecoderStream, ReadableStream });

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const mockFetch = jest.fn();
const Url = '/api/v1/agents/chat/completions';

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

const frameOf = (sessionId: string, content: string) =>
  `data: ${JSON.stringify({
    event: 'message',
    message_id: 'message-1',
    session_id: sessionId,
    created_at: 1,
    data: { content },
  })}\n\n`;

async function sendOnce(
  body: Record<string, unknown>,
  frames: string[],
  onFrame: jest.Mock,
) {
  mockFetch.mockResolvedValue(streamResponse(frames));
  const { result } = renderHook(() => useSendMessageBySSE(Url, { onFrame }));
  await act(async () => {
    await result.current.send(body);
  });
  return result;
}

describe('useSendMessageBySSE tells of the frames it accepts', () => {
  it.each([
    ['failed', 'Some partial output', false],
    ['failed', '**ERROR**: model unavailable', false],
    ['success', '**ERROR** is Markdown for a log level', true],
  ] as const)('respects the terminal status %s after %s', async (status, text, ok) => {
    mockFetch.mockResolvedValue(streamResponse([
      frameOf('first', text),
      'data: ' + JSON.stringify({event: 'message_end', session_id: 'first', data: {status}}) + '\n\n',
      'data: [DONE]\n\n',
    ]));
    const { result } = renderHook(() => useSendMessageBySSE(Url, {}));
    await act(async () => {
      const response = await result.current.send({session_id: 'first'});
      expect(Boolean(response)).toBe(ok);
    });
    expect(result.current.done).toBe(true);
  });

  beforeEach(() => {
    mockFetch.mockReset();
    Object.assign(globalThis, { fetch: mockFetch });
  });

  it('releases the composer immediately on stop even if fetch has not settled', async () => {
    let finish!: (response: Response) => void;
    mockFetch.mockReturnValueOnce(new Promise((resolve) => (finish = resolve)));
    const onFrame = jest.fn();
    const { result } = renderHook(() => useSendMessageBySSE(Url, { onFrame }));
    let pending!: Promise<unknown>;
    act(() => {
      pending = result.current.send({ session_id: 'first' });
    });
    expect(result.current.done).toBe(false);
    act(() => result.current.stopOutputMessage());
    const stopped = result.current.done;
    await act(async () => {
      finish(streamResponse([frameOf('first', 'stale')]));
      await pending;
    });
    expect(stopped).toBe(true);
    expect(onFrame).not.toHaveBeenCalled();
  });

  it('ignores a stopped stream resolving after a replacement starts', async () => {
    const replies: ((response: Response) => void)[] = [];
    mockFetch.mockImplementation(
      () => new Promise((resolve) => replies.push(resolve)),
    );
    const onFrame = jest.fn();
    const { result } = renderHook(() => useSendMessageBySSE(Url, { onFrame }));
    let first!: Promise<unknown>;
    let next!: Promise<unknown>;
    act(() => {
      first = result.current.send({ session_id: 'first' });
    });
    act(() => result.current.stopOutputMessage());
    act(() => {
      next = result.current.send({ session_id: 'second' });
    });
    await act(async () => {
      replies[0](streamResponse([frameOf('first', 'stale')]));
      await first;
    });
    const endedEarly = result.current.done;
    await act(async () => {
      replies[1](streamResponse([frameOf('second', 'current')]));
      await next;
    });
    expect(endedEarly).toBe(false);
    expect(onFrame.mock.calls.map(([event]) => event.session_id)).toEqual([
      'second',
    ]);
    expect(result.current.answerList).toHaveLength(1);
    expect(result.current.done).toBe(true);
  });

  it('tells of each frame as it arrives, though the stream then fails', async () => {
    const onFrame = jest.fn();
    // The connection drops after half an answer: nothing ends the workflow.
    const result = await sendOnce(
      { query: 'the question' },
      [
        frameOf('session-opened', 'half an '),
        frameOf('session-opened', 'answer'),
      ],
      onFrame,
    );
    expect(
      onFrame.mock.calls.map(([frame]) => [
        frame.session_id,
        frame.data.content,
      ]),
    ).toEqual([
      ['session-opened', 'half an '],
      ['session-opened', 'answer'],
    ]);
    expect(result.current.answerList).toHaveLength(2);
  });

  it('binds a first send to the session that actually opened', async () => {
    const onFrame = jest.fn();
    await sendOnce(
      {},
      [frameOf('opened', 'ours'), frameOf('another', 'foreign')],
      onFrame,
    );
    expect(onFrame).toHaveBeenCalledTimes(1);
    expect(onFrame.mock.calls[0][0].session_id).toBe('opened');
  });

  it('tells of no frame that belongs to a session the request did not name', async () => {
    const onFrame = jest.fn();
    const result = await sendOnce(
      { session_id: 'session-asked' },
      [
        frameOf('session-elsewhere', 'not mine'),
        frameOf('session-asked', 'mine'),
      ],
      onFrame,
    );
    expect(onFrame.mock.calls.map(([frame]) => frame.data.content)).toEqual([
      'mine',
    ]);
    expect(result.current.answerList).toHaveLength(1);
  });

  it('tells of a frame that carries no session id, as it is shown', async () => {
    const onFrame = jest.fn();
    await sendOnce(
      { query: 'the question' },
      [
        'data: {"event":"message","message_id":"message-2","data":{"content":"legacy"}}\n\n',
      ],
      onFrame,
    );
    expect(onFrame).toHaveBeenCalledTimes(1);
    expect(onFrame.mock.calls[0][0]).not.toHaveProperty('session_id');
  });

  it('tells of no frame that reports a failure', async () => {
    const onFrame = jest.fn();
    await sendOnce(
      { query: 'the question' },
      [
        frameOf('session-opened', 'half an '),
        'data: {"code":429,"message":"quota used up","data":false}\n\n',
      ],
      onFrame,
    );
    expect(onFrame).toHaveBeenCalledTimes(1);
  });
});
