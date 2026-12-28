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

import { AsyncTreeSelect } from '@/components/ui/async-tree-select';
import { Button, ButtonLoading } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { MultiSelect } from '@/components/ui/multi-select';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { useFetchKnowledgeList } from '@/hooks/use-knowledge-request';
import { useFolderTree } from '@/hooks/use-folder-tree';
import message from '@/components/ui/message';
import {
  useReadGeneratedDocumentAgain,
  useSaveGeneratedDocument,
} from '@/hooks/use-generated-document-request';
import { GeneratedDocument } from '@/interfaces/database/generated-document';
import {
  GeneratedDocumentErrorKey,
  getGeneratedDocumentErrorKey,
  getGeneratedDocumentErrorMessage,
  toGeneratedDocumentError,
} from '@/utils/generated-document-error';
import { isDatasetWritable } from '@/utils/dataset-util';
import { RefreshCw } from 'lucide-react';
import { useDebounce } from 'ahooks';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

/** Where a document is saved to: a folder of the personal file space, or
 *  datasets it is made a document of. */
export enum SaveDocumentTarget {
  Files = 'files',
  Dataset = 'dataset',
}

interface SaveGeneratedDocumentDialogProps {
  document: GeneratedDocument;
  open: boolean;
  onOpenChange(open: boolean): void;
}

export function buildSaveGeneratedDocumentRequest({
  documentId,
  target,
  folderId,
  datasetIds,
}: {
  documentId: string;
  target: SaveDocumentTarget;
  folderId?: string;
  datasetIds: string[];
}) {
  if (target === SaveDocumentTarget.Dataset) {
    return { documentId, dataset_ids: datasetIds };
  }
  // No folder named is the root of the file space.
  return { documentId, ...(folderId ? { folder_id: folderId } : {}) };
}

export function SaveGeneratedDocumentDialog({
  document,
  open,
  onOpenChange,
}: SaveGeneratedDocumentDialogProps) {
  const { t } = useTranslation();
  const { mutateAsync: save, isPending: saving } = useSaveGeneratedDocument();
  const readAgain = useReadGeneratedDocumentAgain();
  const [target, setTarget] = useState(SaveDocumentTarget.Files);
  const [folderId, setFolderId] = useState<string>('');
  const [datasetIds, setDatasetIds] = useState<string[]>([]);
  const [error, setError] = useState<string>();
  // Another saving of this document has the first of it: the saving is not
  // asked for again until the document is read once more.
  const [waiting, setWaiting] = useState(false);

  const { treeData, loadData } = useFolderTree();

  const [searchString, setSearchString] = useState('');
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  const {
    list,
    loading: datasetsLoading,
    handleScroll,
    hasNextPage,
  } = useFetchKnowledgeList(false, debouncedSearchString);
  // Only a dataset the user may edit takes the document: the server refuses
  // any other.
  const datasets = useMemo(() => list.filter(isDatasetWritable), [list]);
  const hasEditableDatasets = datasets.length > 0;

  const datasetOptions = useMemo(
    () => datasets.map((item) => ({ label: item.name, value: item.id })),
    [datasets],
  );

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        setError(undefined);
        setWaiting(false);
      }
      onOpenChange(nextOpen);
    },
    [onOpenChange],
  );

  const handleSubmit = useCallback(async () => {
    setError(undefined);
    try {
      await save(
        buildSaveGeneratedDocumentRequest({
          documentId: document.id,
          target,
          folderId,
          datasetIds,
        }),
      );
      message.success(t('generatedDocument.saveSuccess'));
      onOpenChange(false);
    } catch (nextError) {
      // A saving another request has the first of it put nothing anywhere,
      // and was not said to have succeeded. The document was read again; it
      // is said to be saved only when a read says so.
      const failure = toGeneratedDocumentError(nextError);
      const again =
        getGeneratedDocumentErrorKey(failure) === GeneratedDocumentErrorKey.Busy;
      setWaiting(again);
      setError(
        again
          ? t('generatedDocument.saveInProgress')
          : getGeneratedDocumentErrorMessage(failure, t),
      );
    }
  }, [datasetIds, document.id, folderId, onOpenChange, save, t, target]);

  // Reads the document again. Saved, as the server now tells of it, the card
  // says so and nothing is left to save; not saved yet, the saving may be
  // asked for again.
  const handleRefresh = useCallback(async () => {
    const read = await readAgain(document.id);
    if (read?.saved) {
      onOpenChange(false);
      return;
    }
    setWaiting(false);
    setError(undefined);
  }, [document.id, onOpenChange, readAgain]);

  // A document a read says is saved is not saved again, by whichever request
  // it was saved.
  const nothingToSaveToDataset =
    target === SaveDocumentTarget.Dataset && datasetIds.length === 0;
  const canSubmit = !saving && !document.saved && !nothingToSaveToDataset;

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="sm:max-w-[460px]"
        data-testid="save-generated-document-dialog"
      >
        <DialogHeader>
          <DialogTitle className="truncate">
            {t('generatedDocument.saveTitle')}
          </DialogTitle>
          <DialogDescription className="truncate">
            {document.filename}
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-4">
          <RadioGroup
            value={target}
            onValueChange={(value) => setTarget(value as SaveDocumentTarget)}
          >
            <Label className="flex items-center space-x-2">
              <RadioGroupItem
                className="bg-bg-input border-border-button"
                value={SaveDocumentTarget.Files}
              />
              <span>{t('generatedDocument.saveToFiles')}</span>
            </Label>
            <Label className="flex items-center space-x-2">
              <RadioGroupItem
                className="bg-bg-input border-border-button"
                value={SaveDocumentTarget.Dataset}
                disabled={!hasEditableDatasets || datasetsLoading}
              />
              <span>{t('generatedDocument.saveToDataset')}</span>
            </Label>
          </RadioGroup>
          {!datasetsLoading && !hasEditableDatasets && (
            <p className="text-xs text-text-secondary">
              {t('generatedDocument.noEditableDataset')}
            </p>
          )}
          {target === SaveDocumentTarget.Files && (
            <>
              <div className="text-sm text-text-primary">
                {t('generatedDocument.saveFolder')}
              </div>
              <div className="max-h-60 overflow-auto rounded-md border border-border-normal p-2">
                <AsyncTreeSelect
                  defaultExpandRoot
                  treeData={treeData}
                  value={folderId}
                  onChange={(value) => setFolderId(String(value ?? ''))}
                  loadData={loadData}
                />
              </div>
              <p className="text-xs text-text-secondary">
                {t('generatedDocument.saveRootTip')}
              </p>
            </>
          )}
          {target === SaveDocumentTarget.Dataset && (
            <MultiSelect
              options={datasetOptions}
              value={datasetIds}
              onValueChange={setDatasetIds}
              placeholder={t('generatedDocument.saveDatasetPlaceholder')}
              maxCount={100}
              searchValue={searchString}
              onSearchChange={setSearchString}
              isSearching={datasetsLoading}
              shouldFilter={false}
              onListScroll={hasNextPage ? handleScroll : undefined}
              modalPopover
            />
          )}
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
          {waiting ? (
            <Button variant="secondary" onClick={handleRefresh}>
              <RefreshCw />
              {t('generatedDocument.refresh')}
            </Button>
          ) : (
            <ButtonLoading
              type="submit"
              onClick={handleSubmit}
              disabled={!canSubmit}
              loading={saving}
            >
              {t('generatedDocument.saveConfirm')}
            </ButtonLoading>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
