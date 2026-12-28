import type { IDocumentDownloadInfo } from '@/interfaces/database/chat';

// A workflow can report the same file at message_end, at workflow_finished
// and as an attachment. Versions can have identical names but distinct IDs.
export function mergeMessageDownloads(
  ...sources: (readonly IDocumentDownloadInfo[] | null | undefined)[]
): IDocumentDownloadInfo[] {
  const files = new Map<string, IDocumentDownloadInfo>();
  for (const source of sources) {
    if (!Array.isArray(source)) continue;
    for (const file of source) {
      if (
        typeof file?.doc_id !== 'string' ||
        !file.doc_id.trim() ||
        typeof file.filename !== 'string' ||
        !file.filename.trim()
      ) {
        continue;
      }
      const id = file.doc_id.trim();
      const previous = files.get(id);
      // Prefer a generated document snapshot over a plain download link.
      if (!previous || (!previous.status && file.status)) {
        files.set(id, id === file.doc_id ? file : { ...file, doc_id: id });
      }
    }
  }
  return Array.from(files.values());
}
