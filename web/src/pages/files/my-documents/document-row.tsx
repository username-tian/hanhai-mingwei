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

import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import message from '@/components/ui/message';
import { TableCell, TableRow } from '@/components/ui/table';
import {
  GeneratedDocumentKeys,
  useDownloadGeneratedDocument,
  useFetchGeneratedDocument,
  useGeneratedDocumentPolling,
  useRemakeGeneratedDocument,
} from '@/hooks/use-generated-document-request';
import { useQueryClient } from '@tanstack/react-query';
import {
  GeneratedDocument,
  GeneratedDocumentStatus,
  isGeneratedDocumentMaking,
} from '@/interfaces/database/generated-document';
import { formatFileSize } from '@/utils/common-util';
import { formatDate } from '@/utils/date';
import {
  getGeneratedDocumentErrorMessage,
  getGeneratedDocumentFailureText,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import {
  Download,
  Eye,
  FolderCheck,
  LoaderCircle,
  PenLine,
  RefreshCw,
} from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  ReviseGeneratedDocumentDialog,
  SaveGeneratedDocumentDialog,
} from '@/components/document-download-button';
import {
  canRemakeGeneratedDocument,
  canReviseGeneratedDocument,
  isGeneratedDocumentTimeSet,
} from '@/components/document-download-button/generated-document-utils';
import { DocumentPreviewDialog } from './document-preview-dialog';

/** A document the list told of, read back while it is being made. The list
 *  itself is read again once it is finished, so that the row says so. */
function useTrackedDocument(document: GeneratedDocument) {
  const queryClient = useQueryClient();
  const { data } = useFetchGeneratedDocument(document.id, {
    // The list already told the document; only a document being made is read
    // again, which the polling does.
    enabled: false,
    initialData: document,
  });
  const tracked = data ?? document;
  const making = isGeneratedDocumentMaking(tracked.status);
  const wasMaking = isGeneratedDocumentMaking(document.status);
  useGeneratedDocumentPolling(document.id, making);

  useEffect(() => {
    if (wasMaking && !making) {
      queryClient.invalidateQueries({
        queryKey: GeneratedDocumentKeys.lists(),
      });
    }
  }, [making, queryClient, wasMaking]);

  return tracked;
}

function getDocumentKeptText(
  document: GeneratedDocument,
  t: (key: string, options?: Record<string, unknown>) => string,
) {
  if (document.saved) {
    return t('generatedDocument.list.keptSaved');
  }
  if (document.status === GeneratedDocumentStatus.Expired) {
    return t('generatedDocument.list.keptExpired');
  }
  return isGeneratedDocumentTimeSet(document.expires_at)
    ? t('generatedDocument.keptUntil', {
        time: formatDate(document.expires_at),
      })
    : '-';
}

function getStatusBadgeVariant(status: GeneratedDocumentStatus) {
  switch (status) {
    case GeneratedDocumentStatus.Ready:
      return 'success' as const;
    case GeneratedDocumentStatus.Failed:
      return 'destructive' as const;
    default:
      return 'secondary' as const;
  }
}

/** One document of the list, with what can be done with it. */
export function MyDocumentRow({ document }: { document: GeneratedDocument }) {
  const { t } = useTranslation();
  const tracked = useTrackedDocument(document);
  const { mutateAsync: remake, isPending: remaking } =
    useRemakeGeneratedDocument();
  const { download, loading: downloading } = useDownloadGeneratedDocument();
  const [previewOpen, setPreviewOpen] = useState(false);
  const [saveOpen, setSaveOpen] = useState(false);
  const [reviseOpen, setReviseOpen] = useState(false);

  const making = isGeneratedDocumentMaking(tracked.status);
  const isReady = tracked.status === GeneratedDocumentStatus.Ready;
  const canRevise = canReviseGeneratedDocument(tracked);
  const canRemake = canRemakeGeneratedDocument(tracked);
  const title =
    tracked.filename || tracked.request || t('generatedDocument.untitled');
  const failure =
    tracked.status === GeneratedDocumentStatus.Failed
      ? getGeneratedDocumentFailureText(tracked.error, t)
      : '';

  const handleRemake = useCallback(async () => {
    try {
      await remake(tracked);
      message.success(t('generatedDocument.list.remakeStarted'));
    } catch (error) {
      message.error(
        getGeneratedDocumentErrorMessage(toGeneratedDocumentError(error), t),
      );
    }
  }, [remake, t, tracked]);

  return (
    <TableRow
      data-testid="my-document-row"
      data-document-id={tracked.id}
      data-status={tracked.status}
    >
      <TableCell className="max-w-[22vw]">
        <TruncatedText className="text-sm" tooltip={title}>
          {title}
        </TruncatedText>
        {/* What was asked for can be a whole document pasted into the chat:
            two lines keep the row short, and the tooltip carries the rest. */}
        {failure ? (
          <TruncatedText
            className="line-clamp-2 text-xs text-state-error"
            tooltip={failure}
          >
            {failure}
          </TruncatedText>
        ) : (
          tracked.request && (
            <TruncatedText
              className="line-clamp-2 text-xs text-text-secondary"
              tooltip={tracked.request}
            >
              {tracked.request}
            </TruncatedText>
          )
        )}
      </TableCell>
      <TableCell>
        <span className="flex items-center gap-1.5">
          {making && (
            <LoaderCircle className="size-3.5 animate-spin text-text-secondary" />
          )}
          <Badge
            variant={getStatusBadgeVariant(tracked.status)}
            className="whitespace-nowrap"
          >
            {t(`generatedDocument.status.${tracked.status}`)}
          </Badge>
          {tracked.saved && (
            <Badge variant="success" className="whitespace-nowrap">
              <FolderCheck className="mr-1 size-3" />
              {t('generatedDocument.status.saved')}
            </Badge>
          )}
        </span>
      </TableCell>
      <TableCell>
        {t(`generatedDocument.format.${tracked.format ?? 'unknown'}`)}
        {tracked.size > 0 && (
          <span className="text-xs text-text-secondary">
            {' '}
            {formatFileSize(tracked.size)}
          </span>
        )}
      </TableCell>
      <TableCell className="lowercase">
        {formatDate(tracked.created_at)}
      </TableCell>
      <TableCell className="lowercase">
        {getDocumentKeptText(tracked, t)}
      </TableCell>
      <TableCell>
        <div className="flex items-center gap-1">
          {isReady && (
            <>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('generatedDocument.list.preview')}
                title={t('generatedDocument.list.preview')}
                onClick={() => setPreviewOpen(true)}
              >
                <Eye />
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                aria-label={t('generatedDocument.download')}
                title={t('generatedDocument.download')}
                loading={downloading}
                onClick={() => download(tracked)}
              >
                <Download />
              </Button>
              {!tracked.saved && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('generatedDocument.save')}
                  title={t('generatedDocument.save')}
                  onClick={() => setSaveOpen(true)}
                >
                  <FolderCheck />
                </Button>
              )}
              {canRevise && (
                <Button
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('generatedDocument.revise')}
                  title={t('generatedDocument.revise')}
                  onClick={() => setReviseOpen(true)}
                >
                  <PenLine />
                </Button>
              )}
            </>
          )}
          {canRemake && (
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label={t('generatedDocument.remake')}
              title={t('generatedDocument.remake')}
              loading={remaking}
              onClick={handleRemake}
            >
              <RefreshCw />
            </Button>
          )}
        </div>
      </TableCell>
      {/* The dialogs are drawn over the page, outside the table. */}
      {previewOpen && (
        <DocumentPreviewDialog
          document={tracked}
          open={previewOpen}
          onOpenChange={setPreviewOpen}
        />
      )}
      {saveOpen && (
        <SaveGeneratedDocumentDialog
          document={tracked}
          open={saveOpen}
          onOpenChange={setSaveOpen}
        />
      )}
      {reviseOpen && (
        <ReviseGeneratedDocumentDialog
          document={tracked}
          open={reviseOpen}
          onOpenChange={setReviseOpen}
        />
      )}
    </TableRow>
  );
}
