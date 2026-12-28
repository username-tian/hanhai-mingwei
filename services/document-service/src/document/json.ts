/**
 * Tolerance for model answers that were supposed to be one JSON value but are not:
 * wrapped in prose and a code fence, missing a closing brace, or cut off.
 *
 * Rules that matter to the caller:
 * - the repaired form of the whole answer is tried before any fragment;
 * - a value is only returned when it passes the caller's structure check, so a
 *   nested fragment that happens to parse is never mistaken for the answer;
 * - a value recovered from a cut-off answer is flagged `truncated`.
 */

/** Repairs the bracket mistakes weak models make: a missing closing brace before
 * the next element, a mismatched bracket type, or unclosed values at the end of
 * a cut-off answer. */
export function repairJson(text: string): string {
  const out: string[] = [];
  const stack: string[] = [];
  let inStr = false;
  const nextNonSpace = (from: number): string => {
    for (let i = from; i < text.length; i++) if (!/\s/.test(text[i] ?? '')) return text[i] ?? '';
    return '';
  };
  for (let i = 0; i < text.length; i++) {
    const ch = text[i] ?? '';
    if (inStr) {
      out.push(ch);
      if (ch === '\\') {
        if (i + 1 < text.length) out.push(text[++i] ?? '');
      } else if (ch === '"') {
        inStr = false;
      }
      continue;
    }
    if (ch === '"') {
      inStr = true;
      out.push(ch);
      continue;
    }
    if (ch === '{' || ch === '[') {
      stack.push(ch);
      out.push(ch);
      continue;
    }
    if (ch === '}' || ch === ']') {
      // Close whatever the opener actually was, so the value stays balanced.
      let guard = 0;
      while (stack.length && stack.at(-1) !== (ch === '}' ? '{' : '[') && guard++ < 64) {
        out.push(stack.pop() === '{' ? '}' : ']');
      }
      if (stack.length) stack.pop();
      out.push(ch);
      continue;
    }
    if (ch === ',') {
      // `..."} ,{`: a comma followed by an opening brace is only legal inside
      // an array, so any object still open here is missing its closing brace.
      const next = nextNonSpace(i + 1);
      if (next === '{' || next === '[') {
        let guard = 0;
        while (stack.length && stack.at(-1) === '{' && guard++ < 64) {
          stack.pop();
          out.push('}');
        }
      }
      out.push(ch);
      continue;
    }
    out.push(ch);
  }
  // A cut-off answer often stops inside a string.
  if (inStr) out.push('"');
  while (stack.length) out.push(stack.pop() === '{' ? '}' : ']');
  return out.join('');
}

export interface ExtractedJson<T> {
  value: T;
  /** True when the answer could only be closed by appending brackets or a quote. */
  repaired: boolean;
}

/**
 * Pulls the first balanced JSON value out of a model answer that may be wrapped
 * in prose or a code fence. `accept` decides whether a parsed value has the shape
 * the caller needs; values that fail it are never returned.
 */
export function extractJson<T>(text: string, accept: (value: unknown) => boolean): ExtractedJson<T> {
  const cleaned = String(text).replace(/```(?:json)?/gi, '').trim();
  const candidates: string[] = [];
  for (let i = 0; i < cleaned.length; i++) {
    if (cleaned[i] !== '{' && cleaned[i] !== '[') continue;
    let depth = 0;
    let inStr = false;
    for (let j = i; j < cleaned.length; j++) {
      const ch = cleaned[j];
      if (inStr) {
        if (ch === '\\') j++;
        else if (ch === '"') inStr = false;
        continue;
      }
      if (ch === '"') inStr = true;
      else if (ch === '{' || ch === '[') depth++;
      else if (ch === '}' || ch === ']') {
        depth--;
        if (depth === 0) {
          candidates.push(cleaned.slice(i, j + 1));
          i = j;
          break;
        }
      }
    }
    if (depth > 0) {
      candidates.push(cleaned.slice(i));
      break;
    }
  }
  // The repaired form of the whole answer is tried before any fragment.
  const attempts: Array<{ text: string; repaired: boolean }> = [
    { text: repairJson(cleaned), repaired: true },
    ...candidates.map((text) => ({ text, repaired: false })),
    ...candidates.map((text) => ({ text: repairJson(text), repaired: true })),
  ];
  for (const attempt of attempts) {
    let value: unknown;
    try {
      value = JSON.parse(attempt.text);
    } catch {
      continue;
    }
    if (attempt.repaired && attempt.text === cleaned) attempt.repaired = false;
    if (accept(value)) return { value: value as T, repaired: attempt.repaired };
  }
  throw new Error('no JSON value with the required structure found in the model answer');
}
