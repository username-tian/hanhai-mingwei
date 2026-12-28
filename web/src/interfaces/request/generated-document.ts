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

import { GeneratedDocument } from '@/interfaces/database/generated-document';

// What is sent to `/api/v1/generated-documents`.

/** `POST /generated-documents/from-chat`: the reply a Word is made of. */
export interface IStartReplyWordDocumentRequest {
  chat_id: string;
  session_id: string;
  message_id: string;
  /** Asks for another Word of the reply, on purpose: the next version of the
   *  reply's Word on the same card, the one made before left as it was. Sent
   *  again with the same key, the version that asking already has is answered
   *  and nothing is made twice. Without it the reply has the one Word it was
   *  asked for, however many times it is asked. A reply that has no Word yet
   *  is refused with a key, and nothing is registered. */
  request_key?: string;
}

/** `GET /generated-documents`: my documents, newest first. `page` starts at 1;
 *  the server answers 30 per page and at most 100. */
export interface IGeneratedDocumentListParams {
  session_id?: string;
  page?: number;
  page_size?: number;
}

/** `POST /generated-documents/{id}/revise`: the user's own words, the labels
 *  of the quick tags the document offered, or both. `request_key` names the
 *  revision for a client that may have to send it again: sent again with the
 *  same key, the revision the first sending asked for is answered and nothing
 *  is made twice. */
export interface IReviseGeneratedDocumentRequest {
  feedback?: string;
  tags?: string[];
  request_key?: string;
}

/** `POST /generated-documents/{id}/regenerate`: the key the client names the
 *  request with, as a revise request is named. */
export interface IRegenerateGeneratedDocumentRequest {
  request_key?: string;
}

/** `POST /generated-documents/{id}/save`: a folder of the personal file space
 *  (the root when no folder is named), and datasets the file is made a
 *  document of. */
export interface ISaveGeneratedDocumentRequest {
  folder_id?: string;
  dataset_ids?: string[];
}

/** What a save answers: the document as it stands, the file it was kept as,
 *  and the datasets it was linked to. */
export interface ISaveGeneratedDocumentResponse {
  document: GeneratedDocument;
  file?: { id: string; name: string; parent_id?: string };
  dataset_ids?: string[];
}
