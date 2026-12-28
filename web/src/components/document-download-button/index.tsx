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

import { Button } from '@/components/ui/button';
import message from '@/components/ui/message';
import { IDocumentDownloadInfo } from '@/interfaces/database/chat';
import { downloadAgentFile } from '@/services/file-manager-service';
import { downloadFileFromBlob } from '@/utils/file-util';
import {
  getDocumentDownloadError,
  getGeneratedDocumentErrorMessage,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import { Download, FileText } from 'lucide-react';
import { useCallback } from 'react';
import { useTranslation } from 'react-i18next';
import { GeneratedDocumentCard } from './generated-document-card';
import {
  getGeneratedDocumentFormat,
  isGeneratedDocumentDownloadInfo,
  toGeneratedDocumentSnapshot,
} from './generated-document-utils';

export type DocumentDownloadInfo = IDocumentDownloadInfo;

export { GeneratedDocumentCard } from './generated-document-card';
export { GeneratedDocumentPages } from './generated-document-pages';
export { ReviseGeneratedDocumentDialog } from './revise-generated-document-dialog';
export { SaveGeneratedDocumentDialog } from './save-generated-document-dialog';
export { toAttachmentDownloadInfo } from './generated-document-utils';

interface DocumentDownloadButtonProps {
  downloadInfo: DocumentDownloadInfo;
  className?: string;
  /** A page shared with others shows the document and offers nothing that
   *  would change it. */
  readOnly?: boolean;
}

/** A file of another kind than a generated document: its name, what it is,
 *  and its download. */
function FileDownloadCard({
  downloadInfo,
  className,
}: Omit<DocumentDownloadButtonProps, 'readOnly'>) {
  const { t } = useTranslation();

  const handleDownload = useCallback(async () => {
    try {
      const ext =
        downloadInfo.filename.split('.').pop()?.toLowerCase() || 'bin';
      const response = await downloadAgentFile({
        docId: downloadInfo.doc_id,
        ext,
      });
      const failure = await getDocumentDownloadError(
        response.data,
        downloadInfo.filename,
        t,
      );
      if (failure) {
        message.error(failure);
        return;
      }
      const blob = new Blob([response.data], {
        type: downloadInfo.mime_type || response.data.type,
      });
      downloadFileFromBlob(blob, downloadInfo.filename);
    } catch (error) {
      message.error(
        getGeneratedDocumentErrorMessage(toGeneratedDocumentError(error), t),
      );
    }
  }, [downloadInfo, t]);

  const format = getGeneratedDocumentFormat(
    downloadInfo.filename,
    downloadInfo.mime_type,
  );

  return (
    <div
      className={`flex items-center gap-3 p-4 border rounded-lg bg-background-card ${className || ''}`}
    >
      <div className="flex-shrink-0">
        <div className="p-2 bg-accent-primary/10 rounded-lg">
          <FileText className="w-6 h-6 text-accent-primary" />
        </div>
      </div>
      <div className="flex-1 min-w-0">
        <div className="font-medium text-sm truncate">
          {downloadInfo.filename}
        </div>
        <div className="text-xs text-muted-foreground">
          {t(`generatedDocument.format.${format ?? 'unknown'}`)}
        </div>
      </div>
      <Button
        onClick={handleDownload}
        size="sm"
        className="flex items-center gap-2"
      >
        <Download className="w-4 h-4" />
        {t('common.download')}
      </Button>
    </div>
  );
}

/** A file a message offers for download. A document the document pipeline
 *  made has a card of its own, with its pages and what can be done next. */
export function DocumentDownloadButton({
  downloadInfo,
  className,
  readOnly = false,
}: DocumentDownloadButtonProps) {
  if (
    typeof downloadInfo?.doc_id !== 'string' ||
    !downloadInfo.doc_id.trim() ||
    typeof downloadInfo.filename !== 'string' ||
    !downloadInfo.filename.trim()
  ) {
    return null;
  }

  if (isGeneratedDocumentDownloadInfo(downloadInfo)) {
    return (
      <GeneratedDocumentCard
        documentId={downloadInfo.doc_id}
        snapshot={toGeneratedDocumentSnapshot(downloadInfo)}
        className={className}
        readOnly={readOnly}
      />
    );
  }

  return <FileDownloadCard downloadInfo={downloadInfo} className={className} />;
}
