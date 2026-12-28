import { TextDecoderStream, ReadableStream } from 'node:stream/web';
import type { Variable } from '@/interfaces/database/chat';
import {
  parseCompletionEventStream,
  requestChatCompletionStream,
  thinkingChoice,
  withThinkingOverride,
} from '../chat-completion-stream';
import { isStreamError } from '@/utils/server-error';

// jsdom has no web streams beyond the TransformStream the setup provides.
Object.assign(globalThis, { TextDecoderStream, ReadableStream });

const QuotaMessage =
  'the day tokens quota for team t1 on model m1 is exceeded: 1000 of 1000 tokens used';

function sseResponse(frames: string[]) {
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      frames.forEach((frame) => controller.enqueue(encoder.encode(frame)));
      controller.close();
    },
  });
  return { body } as unknown as Response;
}

async function readStream(frames: string[]) {
  const chunks: unknown[] = [];
  try {
    for await (const chunk of parseCompletionEventStream(sseResponse(frames))) {
      chunks.push(chunk);
    }
    return { chunks, error: undefined };
  } catch (e) {
    return { chunks, error: e };
  }
}

describe('parseCompletionEventStream', () => {
  it('yields the data of every frame that carries an answer', async () => {
    const { chunks, error } = await readStream([
      'data: {"data":{"answer":"He"}}\n\n',
      'data: {"data":{"answer":"llo","final":true}}\n\n',
      'data: {"code":0,"data":true}\n\n',
      'data:[DONE]\n\n',
    ]);

    expect(error).toBeUndefined();
    expect(chunks).toEqual([{ answer: 'He' }, { answer: 'llo', final: true }]);
  });

  it('surfaces the 429 frame a refused stream ends on instead of ending quietly', async () => {
    const { chunks, error } = await readStream([
      'data: {"data":{"answer":"Partial "}}\n\n',
      `data: {"code":429,"message":${JSON.stringify(QuotaMessage)},"data":false,"error_code":"quota_exceeded"}\n\n`,
      'data:[DONE]\n\n',
    ]);

    expect(chunks).toEqual([{ answer: 'Partial ' }]);
    expect(isStreamError(error)).toBe(true);
    expect((error as { frame: unknown }).frame).toEqual({
      code: 429,
      message: QuotaMessage,
      errorCode: 'quota_exceeded',
    });
  });

  it.each([
    [
      'a model the caller may not use',
      403,
      'you are not allowed to use this model',
      'not_allowed',
    ],
    [
      'an unavailable gateway',
      503,
      '模型网关不可用，请稍后重试',
      'unavailable',
    ],
  ])('surfaces the frame of %s', async (_name, code, message, errorCode) => {
    const { error } = await readStream([
      `data: {"code":${code},"message":${JSON.stringify(message)},"data":false,"error_code":"${errorCode}"}\n\n`,
      'data:[DONE]\n\n',
    ]);

    expect((error as { frame: unknown }).frame).toEqual({
      code,
      message,
      errorCode,
    });
  });

  it('ends quietly when the stream carries no error frame', async () => {
    const { error } = await readStream(['data:[DONE]\n\n']);

    expect(error).toBeUndefined();
  });
});

describe('withThinkingOverride', () => {
  const llmSetting = { temperature: 0.3, thinking: 'default' as const };

  it('leaves the chat setting alone while the toggle is untouched', () => {
    expect(withThinkingOverride(llmSetting)).toBe(llmSetting);
    expect(withThinkingOverride(undefined, undefined)).toBeUndefined();
  });

  it('writes llm_setting.thinking for the request the toggle was set for', () => {
    expect(withThinkingOverride(llmSetting, true)).toEqual({
      temperature: 0.3,
      thinking: 'enabled',
    });
    expect(withThinkingOverride(llmSetting, false)).toEqual({
      temperature: 0.3,
      thinking: 'disabled',
    });
    expect(withThinkingOverride(undefined, true)).toEqual({
      thinking: 'enabled',
    });
  });
});

describe('thinkingChoice', () => {
  it.each([
    ['"enabled"', 'enabled', 'enabled'],
    ['true', true, 'enabled'],
    ['"disabled"', 'disabled', 'disabled'],
    ['false', false, 'disabled'],
    ['"default"', 'default', undefined],
  ] as const)('reads %s as %s', (_name, thinking, expected) => {
    expect(thinkingChoice(thinking)).toBe(expected);
  });

  it('reads no setting as no choice', () => {
    expect(thinkingChoice(undefined)).toBeUndefined();
  });
});

describe('requestChatCompletionStream', () => {
  const mockFetch = jest.fn();

  beforeEach(() => {
    mockFetch.mockReset();
    mockFetch.mockResolvedValue({ body: null });
    Object.assign(globalThis, { fetch: mockFetch });
  });

  const readBody = () =>
    JSON.parse(mockFetch.mock.calls.at(-1)![1].body) as Record<string, unknown>;

  it('sends the chat setting as saved while the toggle is untouched', async () => {
    await requestChatCompletionStream(
      {
        sessionId: 'session-1',
        question: 'Hi',
        llmSetting: withThinkingOverride({ thinking: 'default' }, undefined),
      },
      new AbortController().signal,
    );

    expect(readBody()).not.toHaveProperty('thinking');
  });

  it("sends the toggle's state as llm_setting.thinking", async () => {
    await requestChatCompletionStream(
      {
        sessionId: 'session-1',
        question: 'Hi',
        llmSetting: withThinkingOverride({ thinking: 'disabled' }, true),
      },
      new AbortController().signal,
    );
    expect(readBody().thinking).toBe('enabled');

    await requestChatCompletionStream(
      {
        sessionId: 'session-1',
        question: 'Hi',
        llmSetting: withThinkingOverride({ thinking: 'enabled' }, false),
      },
      new AbortController().signal,
    );
    expect(readBody().thinking).toBe('disabled');
  });

  it('sends a saved boolean setting too', async () => {
    // A chat saved before the setting was a string keeps a boolean.
    await requestChatCompletionStream(
      {
        sessionId: 'session-1',
        question: 'Hi',
        llmSetting: { thinking: true } as unknown as Variable,
      },
      new AbortController().signal,
    );

    expect(readBody().thinking).toBe('enabled');
  });
});
