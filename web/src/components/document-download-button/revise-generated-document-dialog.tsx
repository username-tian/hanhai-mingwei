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

import { Button, ButtonLoading } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Textarea } from '@/components/ui/textarea';
import { useReviseGeneratedDocument } from '@/hooks/use-generated-document-request';
import { GeneratedDocument } from '@/interfaces/database/generated-document';
import {
  getGeneratedDocumentErrorMessage,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';

interface ReviseGeneratedDocumentDialogProps {
  document: GeneratedDocument;
  open: boolean;
  onOpenChange(open: boolean): void;
  /** Told of the new version, which is answered pending. */
  onRevised?(document: GeneratedDocument): void;
}

/** Asks in the user's own words what is wrong with a document, and has a new
 *  version made of what they say. */
export function ReviseGeneratedDocumentDialog({
  document,
  open,
  onOpenChange,
  onRevised,
}: ReviseGeneratedDocumentDialogProps) {
  const { t } = useTranslation();
  const { mutateAsync: revise, isPending: revising } =
    useReviseGeneratedDocument();
  const [feedback, setFeedback] = useState('');
  const [error, setError] = useState<string>();

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        setError(undefined);
      }
      onOpenChange(nextOpen);
    },
    [onOpenChange],
  );

  const handleSubmit = useCallback(async () => {
    const said = feedback.trim();
    if (!said) {
      return;
    }
    setError(undefined);
    try {
      const next = await revise({ documentId: document.id, feedback: said });
      setFeedback('');
      onOpenChange(false);
      onRevised?.(next);
    } catch (nextError) {
      setError(
        getGeneratedDocumentErrorMessage(
          toGeneratedDocumentError(nextError),
          t,
        ),
      );
    }
  }, [document.id, feedback, onOpenChange, onRevised, revise, t]);

  const nothingSaid = feedback.trim().length === 0;

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="sm:max-w-[460px]"
        data-testid="revise-generated-document-dialog"
      >
        <DialogHeader>
          <DialogTitle className="truncate">
            {t('generatedDocument.reviseTitle')}
          </DialogTitle>
          <DialogDescription className="truncate">
            {document.filename}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Textarea
            value={feedback}
            onChange={(event) => setFeedback(event.target.value)}
            placeholder={t('generatedDocument.revisePlaceholder')}
            autoSize={{ minRows: 3, maxRows: 8 }}
            data-testid="revise-generated-document-input"
          />
          {error && (
            <p role="alert" className="text-sm text-state-error">
              {error}
            </p>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => handleOpenChange(false)}>
            {t('common.cancel')}
          </Button>
          <ButtonLoading
            type="submit"
            onClick={handleSubmit}
            disabled={revising || nothingSaid}
            loading={revising}
          >
            {t('generatedDocument.reviseConfirm')}
          </ButtonLoading>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
