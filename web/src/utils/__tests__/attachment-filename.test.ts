import { parseAttachmentFilename } from '../file-util';

it('reads a plain file name from the disposition header', () => {
  expect(
    parseAttachmentFilename('attachment; filename=audit-events.jsonl', 'x'),
  ).toBe('audit-events.jsonl');
});

it('reads a quoted and a percent-encoded file name', () => {
  expect(
    parseAttachmentFilename('attachment; filename="audit events.jsonl"', 'x'),
  ).toBe('audit events.jsonl');
  expect(
    parseAttachmentFilename(
      "attachment; filename*=UTF-8''%E5%AE%A1%E8%AE%A1.jsonl",
      'x',
    ),
  ).toBe('审计.jsonl');
});

it('falls back when the header is missing or has no file name', () => {
  expect(parseAttachmentFilename(undefined, 'audit-events.jsonl')).toBe(
    'audit-events.jsonl',
  );
  expect(parseAttachmentFilename('attachment', 'audit-events.jsonl')).toBe(
    'audit-events.jsonl',
  );
});

it('keeps only the last path segment and rejects broken extended encoding', () => {
  expect(
    parseAttachmentFilename('attachment; filename="a/b/audit.jsonl"', 'x'),
  ).toBe('audit.jsonl');
  expect(
    parseAttachmentFilename("attachment; filename*=UTF-8''%E0%A4%A", 'x'),
  ).toBe('x');
  // A plain filename is literal and is never percent-decoded.
  expect(parseAttachmentFilename('attachment; filename=a%20b.jsonl', 'x')).toBe(
    'a%20b.jsonl',
  );
});
