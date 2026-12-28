import { UploadResponseDataType } from '@/interfaces/database/chat';

export type SessionUpload = { file: File; uploaded: UploadResponseDataType };

export type SessionDraft = { text: string; uploads: SessionUpload[] };

/** The conversation that has no session yet. */
export const NewSessionDraftKey = 'new';

export const pairUploads = (
  uploaded: UploadResponseDataType[],
  files: File[],
): SessionUpload[] =>
  uploaded.map((item, index) => ({ uploaded: item, file: files[index] }));

/**
 * Moves the input from the session that was left to the one that was opened.
 * `left` is what the old session still holds, or null when its question was
 * sent. Returns what the opened session was holding.
 */
export function swapSessionDraft(
  drafts: Map<string, SessionDraft>,
  from: string,
  to: string,
  left: SessionDraft | null,
): SessionDraft | null {
  if (left) {
    drafts.set(from, left);
  } else {
    drafts.delete(from);
  }
  return drafts.get(to) ?? null;
}
