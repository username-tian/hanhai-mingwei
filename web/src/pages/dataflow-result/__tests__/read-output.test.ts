import { readParserOutput } from '../components/parse-editer/read-output';
import type { ComponentParams } from '../interface';

function params(key: string, value: unknown, field_name = 'text') {
  const source: ComponentParams = {
    field_name,
    debug_inputs: {},
    delay_after_error: 0,
    description: '',
    exception_default_value: null,
    exception_goto: null,
    exception_method: null,
    inputs: {},
    max_retries: 0,
    message_history_window_size: 0,
    persist_logs: false,
    timeout: 1,
    outputs: {
      _created_time: {},
      _elapsed_time: {},
      name: {},
      output_format: { type: 'string', value: key },
      json: { type: 'result', value: '' },
      [key]: { type: 'result', value },
    },
  };
  return source;
}

it.each(['text', 'html', 'markdown'])(
  'preserves %s without interpreting it as chunks',
  (key) => {
    const source = params(key, '<b>仅测试</b>');
    expect(readParserOutput(source)).toEqual({
      key,
      type: 'result',
      value: '<b>仅测试</b>',
      params: source,
    });
  },
);

it('handles serialized JSON and named chunk fields without logging their contents', () => {
  const spy = jest.spyOn(console, 'log');
  try {
    const entries = [{ text: '合成段落' }];
    expect(
      readParserOutput(params('json', JSON.stringify(entries)))?.value,
    ).toEqual(entries);
    const chunks = [{ body: '合成分块', page: 3 }];
    expect(readParserOutput(params('chunks', chunks, 'body'))?.value).toEqual(
      chunks,
    );
    expect(spy).not.toHaveBeenCalled();
  } finally {
    spy.mockRestore();
  }
});

it('rejects unsupported or malformed parser results without losing valid empty arrays', () => {
  expect(readParserOutput()).toBeUndefined();
  expect(readParserOutput(params('json', '{'))).toBeUndefined();
  expect(readParserOutput(params('chunks', [null]))).toBeUndefined();
  expect(
    readParserOutput(params('unknown', 'not previewable')),
  ).toBeUndefined();
  expect(readParserOutput(params('chunks', []))?.value).toEqual([]);
});
