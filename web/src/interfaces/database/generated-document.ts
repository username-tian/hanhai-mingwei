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

// A document the document pipeline made: what `GET /api/v1/generated-documents`
// answers, and what a `generate_document` tool adds to the download entry of a
// message.

/** What a generated document is doing. One is created pending, runs, and ends
 *  ready or failed; the daily cleanup marks an unsaved one expired once its
 *  retention is over. */
export enum GeneratedDocumentStatus {
  Pending = 'pending',
  Running = 'running',
  Ready = 'ready',
  Clarify = 'clarify',
  Failed = 'failed',
  Expired = 'expired',
}

/** The statuses a generation is still working in. */
export const MakingGeneratedDocumentStatuses: GeneratedDocumentStatus[] = [
  GeneratedDocumentStatus.Pending,
  GeneratedDocumentStatus.Running,
];

export function isGeneratedDocumentMaking(status?: GeneratedDocumentStatus) {
  return MakingGeneratedDocumentStatuses.includes(
    status as GeneratedDocumentStatus,
  );
}

/** The file a document is delivered as. A deck of page pictures (`pptx-images`)
 *  is made as a file of its own, under the name and the type of any other
 *  deck: only the document says which of the two it is. A spreadsheet is only
 *  ever a filled template that was kept as it is. */
export enum GeneratedDocumentFormat {
  Docx = 'docx',
  Pptx = 'pptx',
  PptxImages = 'pptx-images',
  Pdf = 'pdf',
  Markdown = 'markdown',
  Html = 'html',
  Txt = 'txt',
  Template = 'template',
  Xlsx = 'xlsx',
}

/** A step of a document's making. A step is kept when the pipeline tells of
 *  it as it begins, and never because time passed: a document told of no step
 *  yet is in none, and one made before steps were kept is in none too. */
export enum GeneratedDocumentStage {
  Planning = 'planning',
  Writing = 'writing',
  Layout = 'layout',
  Check = 'check',
  Export = 'export',
  Saving = 'saving',
}

export const GeneratedDocumentStages: GeneratedDocumentStage[] = [
  GeneratedDocumentStage.Planning,
  GeneratedDocumentStage.Writing,
  GeneratedDocumentStage.Layout,
  GeneratedDocumentStage.Check,
  GeneratedDocumentStage.Export,
  GeneratedDocumentStage.Saving,
];

/** A step of a document's making, and when it began. */
export interface GeneratedDocumentStep {
  stage: GeneratedDocumentStage;
  at: string;
}

/** The image of one page of a finished document. `url` is where it is read
 *  from, under `/api/v1/generated-documents`. `index` is the page's own
 *  number, which need not follow the one before it: a page the document
 *  service could not take a picture of is left out. */
export interface GeneratedDocumentPage {
  index: number;
  url: string;
  width?: number;
  height?: number;
}

/** One thing a revision changed, and why. */
export interface GeneratedDocumentChange {
  what: string;
  why: string;
}

/** A quick reply offered with a document: what the button says, and what is
 *  told to the model when it is picked. */
export interface GeneratedDocumentTag {
  label: string;
  feedback: string;
}

/** The one question a revision asks instead of guessing: two directions, and
 *  why it cannot decide. */
export interface GeneratedDocumentQuestion {
  a: string;
  b: string;
  why?: string;
}

export interface GeneratedDocumentHealthIssue {
  page: number;
  code: string;
  detail: string;
  severity: string;
}

/** What the design health check found in a rendered document: how many pages
 *  have each problem and which pages. */
export interface GeneratedDocumentHealth {
  ok: boolean;
  dense: number;
  densePages?: number[];
  overflow: number;
  overflowPages?: number[];
  overlap: number;
  overlapPages?: number[];
  empty: number;
  emptyPages?: number[];
  plain: number;
  plainPages?: number[];
  rawJson: number;
  rawJsonPages?: number[];
  issues?: GeneratedDocumentHealthIssue[];
  pages: number;
}

/** The kind a message's export is registered under. What it holds is the
 *  message's own text, which no model wrote from a request: it is told apart
 *  from a deck and a text document by this, and is not revised. */
export const GeneratedDocumentKindMessageExport = 'message_export';

/** A kept document as the server tells it. The file is kept for the retention
 *  (`expires_at`) unless it is saved elsewhere; an expired one has no file
 *  left but keeps what was asked for, so that it can be made again. */
export interface GeneratedDocument {
  id: string;
  status: GeneratedDocumentStatus;
  /** Why a generation failed. */
  error?: string;
  /** `slides`, `document`, or a message's export (see
   *  GeneratedDocumentKindMessageExport). */
  kind?: string;
  format?: GeneratedDocumentFormat;
  /** How the content came by its layout: template, free, markdown or text. */
  path?: string;
  filename?: string;
  size: number;
  mime_type?: string;
  model?: string;
  /** What was asked for, in the user's words. */
  request: string;
  /** The document this one revised or regenerated; empty for a first version. */
  parent_id?: string;
  /** The first version of the family of versions the document belongs to:
   *  the document itself for a first version. The server names it on a list
   *  row, a document and each of its versions, so a family is told apart
   *  whole even when its first version is not among the rows at hand. */
  family_id?: string;
  session_id?: string;
  canvas_id?: string;
  /** The message of the conversation the document is the task of: the id of
   *  the question that asked for it, which in an agent conversation is the
   *  request key the page sent. Empty for a document a call asked for, and
   *  for one made before the server kept it. */
  message_id?: string;
  /** The step the making is in, and the one it stopped in when it failed.
   *  Empty while no step began and once the document is finished. */
  stage?: GeneratedDocumentStage;
  /** When that step began. */
  stage_at?: string;
  /** The steps the making entered so far, oldest first: each as it really
   *  began, and none for one that did not. */
  steps?: GeneratedDocumentStep[];
  /** When the maker last said it was there. Told only while the document is
   *  pending or running, and only of a making that keeps a heartbeat: a
   *  running document without it cannot be said to be still being made. */
  heartbeat_at?: string;
  /** The making was cut off before anything finished it. Told only of a
   *  failed document, and only when it is so; the reason kept with the
   *  failure is not what tells it. */
  interrupted?: boolean;
  design_memory_id?: string;
  created_at: string;
  expires_at: string;
  /** The file is gone: the retention is over and nothing was saved. */
  expired: boolean;
  /** The file was saved elsewhere, and is kept for good. */
  saved: boolean;
  saved_at?: string;
  /** `file:<id>` for the personal file space, `dataset:<id,...>` for datasets. */
  saved_to?: string;
  expired_at?: string;
  pages?: GeneratedDocumentPage[];
  health?: GeneratedDocumentHealth;
  /** In words what is wrong with the pages, if anything. */
  issues?: string[];
  changes?: GeneratedDocumentChange[];
  tags?: GeneratedDocumentTag[];
  question?: GeneratedDocumentQuestion;
  /** What was repaired, dropped or left undone on the way. */
  notes?: string[];
  rounds?: number;
  download_url?: string;
  preview_url?: string;
}

/** What a generated document adds to the download entry of a message. It is
 *  empty for a download of another kind. */
export interface GeneratedDocumentTold {
  status?: GeneratedDocumentStatus;
  expires_at?: string;
  expired?: boolean;
  saved?: boolean;
  pages?: GeneratedDocumentPage[];
  health?: GeneratedDocumentHealth;
  issues?: string[];
  changes?: GeneratedDocumentChange[];
  tags?: GeneratedDocumentTag[];
  question?: GeneratedDocumentQuestion;
  notes?: string[];
}
