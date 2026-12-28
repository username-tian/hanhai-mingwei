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

import {
  IGeneratedDocumentListParams,
  IRegenerateGeneratedDocumentRequest,
  IReviseGeneratedDocumentRequest,
  ISaveGeneratedDocumentRequest,
  IStartReplyWordDocumentRequest,
} from '@/interfaces/request/generated-document';
import api from '@/utils/api';
import { registerNextServer } from '@/utils/register-server';

const methods = {
  list: { url: api.generatedDocuments, method: 'get' },
  start: { url: api.generatedDocumentFromChat, method: 'post' },
  detail: {
    url: (config: { documentId: string }) =>
      api.generatedDocument(config.documentId),
    method: 'get',
  },
  versions: {
    url: (config: { documentId: string }) =>
      api.generatedDocumentVersions(config.documentId),
    method: 'get',
  },
  revise: {
    url: (config: { documentId: string }) =>
      api.generatedDocumentRevise(config.documentId),
    method: 'post',
  },
  regenerate: {
    url: (config: { documentId: string }) =>
      api.generatedDocumentRegenerate(config.documentId),
    method: 'post',
  },
  save: {
    url: (config: { documentId: string }) =>
      api.generatedDocumentSave(config.documentId),
    method: 'post',
  },
  download: {
    url: (config: { documentId: string }) =>
      api.generatedDocumentDownload(config.documentId),
    method: 'get',
  },
} as const;

const generatedDocumentService =
  registerNextServer<keyof typeof methods>(methods);

// Every endpoint answers HTTP 200 and says in the body's `code` whether it
// went well. The callers read the code and word the problem themselves, so
// the request layer's own notification is turned off for these calls. The
// config is axios's own; `documentId` in it is what the address is built from.
function quietly(config: Record<string, unknown>) {
  return { ...config, skipGlobalErrorNotification: true };
}

/** My documents, newest first. */
export const listGeneratedDocuments = (params: IGeneratedDocumentListParams) =>
  generatedDocumentService.list(quietly({ params }), true);

/** Start a private Word document from the text of a reply. */
export const startReplyWordDocument = (data: IStartReplyWordDocumentRequest) =>
  generatedDocumentService.start(quietly({ data }), true);

/** A document: its status while it is being made, and its result. */
export const fetchGeneratedDocument = (documentId: string) =>
  generatedDocumentService.detail(quietly({ documentId }), true);

/** A document's versions as the server keeps them, oldest first. */
export const fetchGeneratedDocumentVersions = (documentId: string) =>
  generatedDocumentService.versions(quietly({ documentId }), true);

/** Make a new version of a document from what the user said against it. */
export const reviseGeneratedDocument = (
  documentId: string,
  data: IReviseGeneratedDocumentRequest,
) => generatedDocumentService.revise(quietly({ documentId, data }), true);

/** Make an expired or a failed document again from what was asked for it the
 *  first time, named with the key a client that may send it again gives it. */
export const regenerateGeneratedDocument = (
  documentId: string,
  data: IRegenerateGeneratedDocumentRequest,
) => generatedDocumentService.regenerate(quietly({ documentId, data }), true);

/** Save a finished document to my files and, when datasets are named, make it
 *  a document of each of them. */
export const saveGeneratedDocument = (
  documentId: string,
  data: ISaveGeneratedDocumentRequest,
) => generatedDocumentService.save(quietly({ documentId, data }), true);

/** The document's file. */
export const downloadGeneratedDocument = (documentId: string) =>
  generatedDocumentService.download(
    quietly({ documentId, responseType: 'blob' }),
    true,
  );

export default generatedDocumentService;
