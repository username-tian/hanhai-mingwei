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

import { GeneratedDocumentPages } from '@/components/document-download-button';
import { getGeneratedDocumentPageCount } from '@/components/document-download-button/generated-document-utils';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { useDownloadGeneratedDocument } from '@/hooks/use-generated-document-request';
import { GeneratedDocument } from '@/interfaces/database/generated-document';
import { Download } from 'lucide-react';
import { useTranslation } from 'react-i18next';

interface DocumentPreviewDialogProps {
  document: GeneratedDocument;
  open: boolean;
  onOpenChange(open: boolean): void;
}

/** A finished document's pages, every one of them, to look through before
 *  the file is downloaded. */
export function DocumentPreviewDialog({
  document,
  open,
  onOpenChange,
}: DocumentPreviewDialogProps) {
  const { t } = useTranslation();
  const { download, loading } = useDownloadGeneratedDocument();
  const pageCount = getGeneratedDocumentPageCount(document.pages);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="sm:max-w-[880px]"
        data-testid="generated-document-preview-dialog"
      >
        <DialogHeader>
          <DialogTitle className="truncate">
            {document.filename || t('generatedDocument.untitled')}
          </DialogTitle>
          <DialogDescription>
            {t('generatedDocument.pageCount', { count: pageCount })}
            {' · '}
            {t(`generatedDocument.format.${document.format ?? 'unknown'}`)}
          </DialogDescription>
        </DialogHeader>
        <div className="max-h-[70vh] overflow-auto">
          <GeneratedDocumentPages
            pages={document.pages ?? []}
            kind={document.kind}
            layout="grid"
          />
        </div>
        <DialogFooter>
          <Button loading={loading} onClick={() => download(document)}>
            <Download />
            {t('generatedDocument.download')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
