import { completeUpload } from './agent-upload';
it('rejects missing, incomplete and duplicate attachment identities', () => {
  expect(completeUpload(null, 1)).toBeNull();
  expect(completeUpload({ id: ' ' }, 1)).toBeNull();
  expect(completeUpload([{ id: 'a' }], 2)).toBeNull();
  expect(completeUpload([{ id: 'a' }, { id: 'a' }], 2)).toBeNull();
});
it('keeps distinct same-name attachments and supports a single result', () => {
  const rows = [
    { id: 'a', name: 'same' },
    { id: 'b', name: 'same' },
  ];
  expect(completeUpload(rows, 2)).toEqual(rows);
  expect(completeUpload(rows[0], 1)).toEqual(rows.slice(0, 1));
});
