/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { IAttachment } from '@/hooks/use-send-message';
import { IDocumentDownloadInfo } from '@/interfaces/database/chat';
import {
  GeneratedDocument,
  GeneratedDocumentFormat,
  GeneratedDocumentKindMessageExport,
  GeneratedDocumentPage,
  GeneratedDocumentStage,
  GeneratedDocumentStages,
  GeneratedDocumentStatus,
  GeneratedDocumentStep,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';

/** A document the document pipeline made, as a message's download entry
 *  tells it: it is told about itself, where an entry of another kind carries
 *  the file alone. */
export type GeneratedDocumentDownloadInfo = IDocumentDownloadInfo & {
  status: GeneratedDocumentStatus;
};

export function isGeneratedDocumentDownloadInfo(
  info: IDocumentDownloadInfo,
): info is GeneratedDocumentDownloadInfo {
  return Object.values(GeneratedDocumentStatus).includes(
    info.status as GeneratedDocumentStatus,
  );
}

const MimeTypeFormats: Record<string, GeneratedDocumentFormat> = {
  'application/pdf': GeneratedDocumentFormat.Pdf,
  'application/vnd.openxmlformats-officedocument.wordprocessingml.document':
    GeneratedDocumentFormat.Docx,
  'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet':
    GeneratedDocumentFormat.Xlsx,
  'application/vnd.openxmlformats-officedocument.presentationml.presentation':
    GeneratedDocumentFormat.Pptx,
  'text/plain': GeneratedDocumentFormat.Txt,
  'text/markdown': GeneratedDocumentFormat.Markdown,
  'text/html': GeneratedDocumentFormat.Html,
};

const ExtensionFormats: Record<string, GeneratedDocumentFormat> = {
  docx: GeneratedDocumentFormat.Docx,
  pptx: GeneratedDocumentFormat.Pptx,
  pdf: GeneratedDocumentFormat.Pdf,
  md: GeneratedDocumentFormat.Markdown,
  markdown: GeneratedDocumentFormat.Markdown,
  html: GeneratedDocumentFormat.Html,
  htm: GeneratedDocumentFormat.Html,
  txt: GeneratedDocumentFormat.Txt,
  xlsx: GeneratedDocumentFormat.Xlsx,
};

/** The format of a file: what its type says, else what its name ends with;
 *  undefined when neither does. A deck of page pictures is told as any other
 *  deck here, having the same type and extension: only the document itself
 *  says which of the two it is. */
export function getGeneratedDocumentFormat(
  filename?: string,
  mimeType?: string,
): GeneratedDocumentFormat | undefined {
  const type = mimeType?.split(';')[0];
  if (type && MimeTypeFormats[type]) {
    return MimeTypeFormats[type];
  }
  const extension = filename?.split('.').pop()?.toLowerCase();
  return extension ? ExtensionFormats[extension] : undefined;
}

/** The format a value names, when it is one the interface has a name for. */
export function toGeneratedDocumentFormat(
  value?: string,
): GeneratedDocumentFormat | undefined {
  return Object.values(GeneratedDocumentFormat).includes(
    value as GeneratedDocumentFormat,
  )
    ? (value as GeneratedDocumentFormat)
    : undefined;
}

/** How many pages the document has. A page the document service could not
 *  take a picture of is not offered as one, so the last page's own number is
 *  counted, not what is offered: a page left out does not make the document
 *  shorter. */
export function getGeneratedDocumentPageCount(
  pages?: GeneratedDocumentPage[],
): number {
  return pages?.reduce((count, page) => Math.max(count, page.index), 0) ?? 0;
}

/**
 * The document a download entry tells of, in the shape the document is read
 * back in. It is enough to show a card at once; the document itself is read
 * for the rest, and for its state of now.
 */
export function toGeneratedDocumentSnapshot(
  info: GeneratedDocumentDownloadInfo,
): GeneratedDocument {
  return {
    id: info.doc_id,
    status: info.status,
    filename: info.filename,
    // An entry that says the format is believed: of two formats with the same
    // file name and type, a deck and a deck of page pictures, only it tells
    // which. One that does not leaves the format to the file's type and name.
    format:
      toGeneratedDocumentFormat(info.format) ??
      getGeneratedDocumentFormat(info.filename, info.mime_type),
    mime_type: info.mime_type,
    kind: info.kind,
    size: info.size ?? 0,
    request: '',
    created_at: '',
    expires_at: info.expires_at ?? '',
    expired: info.expired === true,
    saved: info.saved === true,
    pages: info.pages,
    health: info.health,
    issues: info.issues,
    changes: info.changes,
    tags: info.tags,
    question: info.question,
    notes: info.notes,
    download_url: info.url,
    preview_url: info.preview_url ?? info.pages?.[0]?.url,
  };
}

/** A message's export as the download entry its card is read from. The export
 *  is a generated document like the others, kept for the retention unless it
 *  is saved, so what the message was told of it is kept as it is. It says the
 *  document is an export, so that nothing offers to revise it before the
 *  document itself is read. */
export function toAttachmentDownloadInfo(
  attachment: IAttachment,
): IDocumentDownloadInfo {
  const { doc_id, format, file_name, filename, download_url, ...told } =
    attachment;
  return {
    doc_id,
    format,
    kind: GeneratedDocumentKindMessageExport,
    filename: filename || file_name,
    url: download_url,
    ...told,
  };
}

/** Where a document was saved to: a file of the personal file space, or
 *  datasets it was made a document of. */
export type GeneratedDocumentSavedTo = {
  fileId?: string;
  datasetIds: string[];
};

/** Reads `saved_to`: `file:<id>` or `dataset:<id,id,...>`. */
export function parseGeneratedDocumentSavedTo(
  savedTo?: string,
): GeneratedDocumentSavedTo {
  const separator = savedTo?.indexOf(':') ?? -1;
  if (separator < 0) {
    return { datasetIds: [] };
  }
  const kind = savedTo!.slice(0, separator);
  const value = savedTo!.slice(separator + 1);
  if (kind === 'file' && value) {
    return { fileId: value, datasetIds: [] };
  }
  if (kind === 'dataset' && value) {
    return { datasetIds: value.split(',').filter(Boolean) };
  }
  return { datasetIds: [] };
}

/** The zero time the server writes when a document has none: Go's time.Time
 *  zero value, which is not a moment a user needs to see. */
export function isGeneratedDocumentTimeSet(time?: string): boolean {
  return Boolean(time) && !time!.startsWith('0001-01-01');
}

// The formats a file is written out as, with nothing laid out.
const WrittenTextFormats: GeneratedDocumentFormat[] = [
  GeneratedDocumentFormat.Markdown,
  GeneratedDocumentFormat.Html,
  GeneratedDocumentFormat.Txt,
];

/** Whether a model laid the document out, as against text that was only
 *  written to a file: a message's export is the message's own text. */
function isLaidOutByModel(
  document: Pick<GeneratedDocument, 'path' | 'format' | 'kind'>,
): boolean {
  return (
    document.kind !== GeneratedDocumentKindMessageExport &&
    document.path !== 'text' &&
    !WrittenTextFormats.includes(document.format as GeneratedDocumentFormat)
  );
}

/** Whether the server makes a new version of the document from what is said
 *  against it: only a finished document a model laid out is revised. */
export function canReviseGeneratedDocument(
  document: Pick<GeneratedDocument, 'status' | 'path' | 'format' | 'kind'>,
): boolean {
  return (
    document.status === GeneratedDocumentStatus.Ready &&
    isLaidOutByModel(document)
  );
}

/** Whether the document can be made again. An expired or a failed one is made
 *  again by the server from what was asked for it, as a version of its own.
 *  What was only kept as it is is refused there; of it a spreadsheet can be
 *  told from here, and the rest is said by the server when asked. */
export function canRemakeGeneratedDocument(
  document: Pick<GeneratedDocument, 'status' | 'format'>,
): boolean {
  if (
    document.status !== GeneratedDocumentStatus.Expired &&
    document.status !== GeneratedDocumentStatus.Failed
  ) {
    return false;
  }
  // A spreadsheet is only ever a template that was filled and kept as it was.
  return document.format !== GeneratedDocumentFormat.Xlsx;
}

export type DocumentCarrier = {
  downloads?: readonly IDocumentDownloadInfo[];
  attachment?: { doc_id?: string };
};

/** The ids of the generated documents the messages of a conversation carry:
 *  the download entries of each, and the message it was kept as. */
export function carriedGeneratedDocumentIds(
  messages: readonly DocumentCarrier[],
): ReadonlySet<string> {
  const ids = new Set<string>();
  for (const { downloads, attachment } of messages) {
    for (const entry of downloads ?? []) {
      if (entry?.doc_id) {
        ids.add(entry.doc_id);
      }
    }
    if (attachment?.doc_id) {
      ids.add(attachment.doc_id);
    }
  }
  return ids;
}

/** The first version of a document that is among those listed: the document
 *  itself, or the one it was made of, as far as that is listed too. */
function firstListedVersion(
  document: GeneratedDocument,
  listed: ReadonlyMap<string, GeneratedDocument>,
) {
  let first = document;
  const walked = new Set<string>([document.id]);
  while (first.parent_id && !walked.has(first.parent_id)) {
    const parent = listed.get(first.parent_id);
    if (!parent) {
      break;
    }
    walked.add(parent.id);
    first = parent;
  }
  return first;
}

/** The family a document belongs to, as the documents at hand tell it: the
 *  family the server named for it or for the first version of it that is
 *  listed, else that first version itself. A list is a page of a conversation:
 *  the server's name keeps a revision with its family when the first version
 *  is on another page, and however the versions branch. */
function familyKey(
  document: GeneratedDocument,
  listed: ReadonlyMap<string, GeneratedDocument>,
) {
  if (document.family_id) {
    return document.family_id;
  }
  const first = firstListedVersion(document, listed);
  return first.family_id ?? first.id;
}

/** Groups a conversation's documents, newest first, into families: a revision
 *  and a remake name the document they were made of. The server names the
 *  family of each; a document it names none for is grouped by what it was
 *  made of, as far as that is listed too, and one whose parent is not among
 *  them is taken for a first version. Each family is newest first, and the
 *  families follow their newest document. What was asked for apart is a
 *  family of its own, and so stays apart. */
export function groupGeneratedDocumentFamilies(
  documents: readonly GeneratedDocument[],
): GeneratedDocument[][] {
  const listed = new Map(documents.map((document) => [document.id, document]));
  const families = new Map<string, GeneratedDocument[]>();
  for (const document of documents) {
    const key = familyKey(document, listed);
    const family = families.get(key);
    if (family) {
      family.push(document);
    } else {
      families.set(key, [document]);
    }
  }
  return [...families.values()];
}

/** A step of a making as the server names it, when it is one this knows. One
 *  it does not know is left out rather than guessed at. */
export function toGeneratedDocumentStage(
  stage: unknown,
): GeneratedDocumentStage | undefined {
  return GeneratedDocumentStages.includes(stage as GeneratedDocumentStage)
    ? (stage as GeneratedDocumentStage)
    : undefined;
}

/** What is told of a document's making: the step it is in, and the steps it
 *  entered, oldest first. Only what the server keeps is said: no step stands
 *  in for one that was not told of, and a document made before steps were
 *  kept, or one that began none, is told of none. */
export function getGeneratedDocumentMaking(
  document: Pick<GeneratedDocument, 'stage' | 'steps'>,
): {
  stage: GeneratedDocumentStage | undefined;
  steps: GeneratedDocumentStep[];
} {
  return {
    stage: toGeneratedDocumentStage(document.stage),
    steps: (document.steps ?? []).flatMap((step) => {
      const stage = toGeneratedDocumentStage(step?.stage);
      return stage ? [{ stage, at: step.at }] : [];
    }),
  };
}

/** What the server lets a page say of a document that is not finished being
 *  made. Only what the server keeps is read: the step it told of, and whether
 *  the maker said it was there. No share of the work is said, and no clock is
 *  asked. */
export type GeneratedDocumentProgress =
  | { state: 'step'; stage: GeneratedDocumentStage }
  /** The maker said it was there; no step was told of. */
  | { state: 'making' }
  /** Waiting to be made. */
  | { state: 'queued' }
  /** Running while the maker says nothing: the server cannot say whether it
   *  is still being made, so neither can a page. */
  | { state: 'unconfirmed' };

export function getGeneratedDocumentProgress(
  document: Pick<
    GeneratedDocument,
    'status' | 'stage' | 'steps' | 'heartbeat_at'
  >,
): GeneratedDocumentProgress | undefined {
  if (!isGeneratedDocumentMaking(document.status)) {
    return undefined;
  }
  if (document.status === GeneratedDocumentStatus.Pending) {
    return { state: 'queued' };
  }
  if (!isGeneratedDocumentTimeSet(document.heartbeat_at)) {
    return { state: 'unconfirmed' };
  }
  const { stage } = getGeneratedDocumentMaking(document);
  return stage ? { state: 'step', stage } : { state: 'making' };
}

/** Whether a failed document failed because its making was cut off, as the
 *  server says of it. Only that is read: the reason kept with the failure is
 *  in the server's own words and is nothing to go by. */
export function isGeneratedDocumentInterrupted(
  document: Pick<GeneratedDocument, 'status' | 'interrupted'>,
) {
  return (
    document.status === GeneratedDocumentStatus.Failed &&
    document.interrupted === true
  );
}

/** What a document is doing, as a page names it. The server's status is
 *  named as it is, but for two: a failed document whose making was cut off is
 *  named interrupted, and a running document whose maker says nothing is
 *  named unconfirmed, for it cannot be said to be being made. */
export function getGeneratedDocumentStatusName(
  document: Pick<GeneratedDocument, 'status' | 'stage' | 'steps' | 'heartbeat_at' | 'interrupted'>,
): GeneratedDocumentStatus | 'interrupted' | 'unconfirmed' {
  if (getGeneratedDocumentProgress(document)?.state === 'unconfirmed') {
    return 'unconfirmed';
  }
  return isGeneratedDocumentInterrupted(document)
    ? 'interrupted'
    : document.status;
}

/** The documents that are the tasks of a conversation's own turns and that
 *  no message of the conversation shows, one card for each family of versions:
 *  what a page finds again after it was reloaded or the user signed in again.
 *  A document is a turn's task when the server bound it to the question of
 *  that turn, which is the request key the page sent; the card of a family
 *  stands under the turn that asked for its newest version a question asked
 *  for. A document of another conversation, one bound to a message that is
 *  not among these, and one a call asked for rather than a message, is not
 *  taken. A family a message shows, by any of its versions, is left out: its
 *  card is in that message. */
export function tasksOfTurns(
  documents: readonly GeneratedDocument[],
  {
    sessionId,
    turns,
    shown,
  }: {
    sessionId?: string;
    /** The ids of the questions asked in the conversation. */
    turns: ReadonlySet<string>;
    /** The documents the messages of the conversation carry. */
    shown: ReadonlySet<string>;
  },
): Map<string, GeneratedDocument[]> {
  const tasks = new Map<string, GeneratedDocument[]>();
  const mine = sessionId
    ? documents.filter(
        (document) => document.session_id === sessionId && document.id,
      )
    : [];
  for (const family of groupGeneratedDocumentFamilies(mine)) {
    const asked = family.find(
      (member) => member.message_id && turns.has(member.message_id),
    );
    if (!asked?.message_id) continue;
    if (family.some((member) => shown.has(member.id))) continue;
    const ofTurn = tasks.get(asked.message_id) ?? [];
    ofTurn.push(asked);
    tasks.set(asked.message_id, ofTurn);
  }
  return tasks;
}
