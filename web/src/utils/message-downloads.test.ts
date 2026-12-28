import { GeneratedDocumentStatus } from '@/interfaces/database/generated-document';
import { mergeMessageDownloads } from './message-downloads';

const entry = { doc_id: 'ppt-1', filename: 'report.pptx' };

describe('message download cards', () => {
  it('shows the attachment once and never merges different versions by name', () => {
    const next = { ...entry, doc_id: 'ppt-2' };
    const snapshot = { ...entry, status: GeneratedDocumentStatus.Ready };
    expect(mergeMessageDownloads([entry, entry, next], [snapshot])).toEqual([
      snapshot,
      next,
    ]);
    expect(mergeMessageDownloads([snapshot], [entry])).toEqual([snapshot]);
  });

  it('ignores empty legacy attachments and malformed downloads without losing a valid one', () => {
    expect(
      mergeMessageDownloads({} as any, [
        null,
        {},
        { ...entry, doc_id: 12 },
        { ...entry, filename: ' ' },
        { ...entry, doc_id: ' ppt-1 ' },
        entry,
      ] as any),
    ).toEqual([entry]);
  });
});
