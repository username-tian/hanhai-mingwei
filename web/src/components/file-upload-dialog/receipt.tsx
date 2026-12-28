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

import { cn } from '@/lib/utils';
import { useTranslation } from 'react-i18next';

// Per-file outcome of one upload dialog submission. The statuses form the path
// a file travels: uploading → uploaded → parse_submitted | parse_skipped, with
// upload_failed and parse_failed as the two exits a user can retry from.
export type UploadFileStatus =
  | 'uploading'
  | 'uploaded'
  | 'upload_failed'
  | 'parse_submitted'
  | 'parse_failed'
  | 'parse_skipped';

export type UploadFileReceipt = {
  // Client-side identity of one selected row. Duplicate names stay separate
  // rows, and the server's document id is attached to the row through it —
  // never through the file name or the response order.
  clientFileId: string;
  name: string;
  status: UploadFileStatus;
  documentId?: string;
  detail?: string;
  // The selected entry, kept so a retry can re-upload exactly this file.
  // Runtime only; never serialized.
  file?: File | { file: File; path: string };
};

export type UploadReceipt = {
  total: number;
  uploaded: number;
  failed: number;
  // submitted: the parse request was accepted; failed: the files are saved but
  // parsing did not start; skipped: parsing was off (or nothing eligible).
  parseState: 'submitted' | 'failed' | 'skipped';
  // Document ids that were eligible for parsing — the retry set when the
  // submission itself failed.
  parseDocumentIds?: string[];
  files: UploadFileReceipt[];
  // Parser config of the submission that produced this receipt, so a retry
  // re-uploads with the same column configuration. Runtime only.
  parserConfig?: Record<string, any>;
};

const FileStatusKeyMap: Record<UploadFileStatus, string> = {
  uploading: 'fileManager.uploadFileUploading',
  uploaded: 'fileManager.uploadFileUploaded',
  upload_failed: 'fileManager.uploadFileUploadFailed',
  parse_submitted: 'fileManager.uploadFileParseSubmitted',
  parse_failed: 'fileManager.uploadFileParseFailed',
  parse_skipped: 'fileManager.uploadFileParseSkipped',
};

const FileStatusClassNameMap: Record<UploadFileStatus, string> = {
  uploading: 'text-text-secondary',
  uploaded: 'text-text-primary',
  upload_failed: 'text-state-error',
  parse_submitted: 'text-text-primary',
  parse_failed: 'text-state-error',
  parse_skipped: 'text-text-secondary',
};

// What the dialog shows after a submission that did not fully succeed: the
// per-file outcome and the counts, with retry offered by the caller.
export function UploadReceiptPanel({
  receipt,
  className,
}: {
  receipt: UploadReceipt;
  className?: string;
}) {
  const { t } = useTranslation();

  return (
    <div
      data-testid="upload-receipt"
      className={cn('space-y-2 rounded-md border p-3', className)}
    >
      <p className="text-sm font-medium">{t('fileManager.uploadResult')}</p>
      <p className="text-sm text-text-secondary">
        {t('fileManager.uploadPartialSummary', {
          uploaded: receipt.uploaded,
          total: receipt.total,
          failed: receipt.failed,
        })}
      </p>
      {receipt.parseState === 'failed' && (
        <p className="text-sm text-state-error">
          {t('fileManager.uploadParseFailedSummary')}
        </p>
      )}
      <ul className="max-h-40 space-y-1 overflow-y-auto">
        {receipt.files.map((file) => (
          <li
            key={file.clientFileId}
            className="flex items-center justify-between gap-3 text-sm"
          >
            <span className="truncate" title={file.name}>
              {file.name}
            </span>
            <span
              className={cn(
                'shrink-0',
                FileStatusClassNameMap[file.status],
              )}
            >
              {t(FileStatusKeyMap[file.status])}
            </span>
          </li>
        ))}
      </ul>
    </div>
  );
}
