import type { ComponentParams } from '../../interface';
import type { FormatPreserveEditorProps } from './interface';

type EditorValue = FormatPreserveEditorProps['initialValue'];

// Older parsers return serialized JSON, newer ones send an array. Do not
// replace missing or malformed output with a successful, empty result.
export function readParserOutput(
  params?: ComponentParams,
): EditorValue | undefined {
  const outputs = params?.outputs;
  const key = outputs?.output_format?.value;
  if (!params || !outputs || !key) return;
  if (
    key !== 'json' &&
    key !== 'chunks' &&
    key !== 'text' &&
    key !== 'html' &&
    key !== 'markdown'
  )
    return;
  const fields: Record<string, { type?: string; value?: unknown }> = outputs;
  const output = fields[key];
  if (!output) return;
  const type = output.type ?? '';
  let value = output.value;
  if (key === 'text' || key === 'html' || key === 'markdown') {
    if (typeof value === 'string') return { key, type, value, params };
    return;
  }
  if (typeof value === 'string') {
    try {
      value = JSON.parse(value);
    } catch {
      return;
    }
  }
  const textField =
    key === 'chunks' && params.field_name ? params.field_name : 'text';
  if (
    !Array.isArray(value) ||
    !value.every((entry) => entry && typeof entry[textField] === 'string')
  )
    return;
  return { key, type, value, params };
}
