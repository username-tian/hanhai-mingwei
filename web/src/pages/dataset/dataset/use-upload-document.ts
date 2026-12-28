import { UploadFormSchemaType } from '@/components/file-upload-dialog';
import {
  UploadFileReceipt,
  UploadReceipt,
} from '@/components/file-upload-dialog/receipt';
import { Modal } from '@/components/ui/modal/modal';
import { useSetModalState } from '@/hooks/common-hooks';
import { canvasVersionListQuery } from '@/hooks/use-agent-request';
import {
  useRunDocument,
  useUploadDocument,
} from '@/hooks/use-document-request';
import { IDocumentInfo } from '@/interfaces/database/document';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { buildUploadGapModalContent } from './parser-gap-content';
import { useParserGapValidation } from './use-parser-gap-validation';
import { hasUnsupportedTypeGap } from './utils';

// One row per selected file. Duplicate names stay separate rows and each row
// is uploaded by its own request, so the receipt's document id comes from that
// row's own response — never from the file name or the response order.
function toRows(
  fileList: (File | { file: File; path: string })[],
): UploadFileReceipt[] {
  return fileList.map((entry, index) => {
    const file = entry instanceof File ? entry : entry.file;
    return {
      clientFileId: `${Date.now().toString(36)}-${index}-${Math.random()
        .toString(36)
        .slice(2, 8)}`,
      name: file.name,
      status: 'uploading',
      file: entry,
    };
  });
}

function receiptFrom(
  files: UploadFileReceipt[],
  parseState: UploadReceipt['parseState'],
  parseDocumentIds: string[],
  parserConfig?: Record<string, any>,
): UploadReceipt {
  return {
    total: files.length,
    uploaded: files.filter((f) => !!f.documentId).length,
    failed: files.filter((f) => f.status === 'upload_failed').length,
    parseState,
    parseDocumentIds,
    files,
    parserConfig,
  };
}

export const useHandleUploadDocument = (pipelineId?: string) => {
  const { t } = useTranslation();
  const {
    visible: documentUploadVisible,
    hideModal: hideModalRaw,
    showModal: showModalRaw,
  } = useSetModalState();
  const { uploadDocument, loading } = useUploadDocument();
  const { runDocumentByIds } = useRunDocument();
  const { findParseGaps, findDocumentParseGaps } = useParserGapValidation();
  const queryClient = useQueryClient();
  const [uploadReceipt, setUploadReceipt] = useState<UploadReceipt | null>(
    null,
  );
  const [retryLoading, setRetryLoading] = useState(false);

  // A receipt describes one submission; opening or closing the dialog starts
  // from scratch.
  const hideDocumentUploadModal = useCallback(() => {
    setUploadReceipt(null);
    hideModalRaw();
  }, [hideModalRaw]);
  const showDocumentUploadModal = useCallback(() => {
    setUploadReceipt(null);
    showModalRaw();
  }, [showModalRaw]);

  // The dataset's version list only feeds the parse-on-creation warning, so
  // fetch it at submit time instead of on page entry — a dataset whose bound
  // pipeline was deleted should not raise the request (and the global error
  // notification) every time the file list opens. A fetch failure or an empty
  // list means the pipeline can no longer parse.
  const checkPipelineMissing = useCallback(async (): Promise<boolean> => {
    if (!pipelineId) return false;
    try {
      const versions = await queryClient.fetchQuery({
        ...canvasVersionListQuery(pipelineId),
        staleTime: 60_000,
      });
      return versions.length === 0;
    } catch {
      return true;
    }
  }, [pipelineId, queryClient]);

  // One submission: upload each selected file by its own request, submit the
  // parse run once for every eligible document, and keep a per-file receipt.
  // The dialog closes only when everything succeeded; otherwise it stays open
  // on the receipt and the user retries exactly the failed part.
  const runSubmission = useCallback(
    async (
      rows: UploadFileReceipt[],
      parserConfig: Record<string, any> | undefined,
      wantParse: boolean,
    ) => {
      const docsByRow = new Map<string, IDocumentInfo>();
      let parseState: UploadReceipt['parseState'] = 'skipped';
      let parseDocumentIds: string[] = [];
      setUploadReceipt(receiptFrom(rows, parseState, parseDocumentIds, parserConfig));

      for (const row of rows) {
        const entry = row.file;
        if (!entry) {
          row.status = 'upload_failed';
          setUploadReceipt(receiptFrom(rows, parseState, parseDocumentIds, parserConfig));
          continue;
        }
        const file = entry instanceof File ? entry : entry.file;
        const ret = await uploadDocument([file], parserConfig);
        const doc = Array.isArray(ret?.data)
          ? (ret.data as IDocumentInfo[])[0]
          : undefined;
        if (ret?.code === 0 && typeof doc?.id === 'string' && doc.id.trim() !== '') {
          row.documentId = doc.id;
          row.status = 'uploaded';
          docsByRow.set(row.clientFileId, doc);
        } else {
          row.status = 'upload_failed';
          row.detail = ret?.message;
        }
        setUploadReceipt(receiptFrom(rows, parseState, parseDocumentIds, parserConfig));
      }

      const uploaded = uploadedRows(rows);
      if (wantParse && uploaded.length > 0) {
        parseDocumentIds = uploaded
          .filter((row) => {
            const doc = docsByRow.get(row.clientFileId);
            return doc && findDocumentParseGaps([doc]).length === 0;
          })
          .map((row) => row.documentId!)
          .filter((id, index, all) => all.indexOf(id) === index);
        if (parseDocumentIds.length > 0) {
          // Await the run submission and check its business code: the files
          // are saved either way, but "parsing started" may only be said when
          // the server accepted the run.
          let code = 0;
          try {
            code = ((await runDocumentByIds({
              documentIds: parseDocumentIds,
              run: 1,
            })) as number) || 0;
          } catch {
            // Network failure: the files are saved but the parse never started.
            code = 500;
          }
          parseState = code === 0 ? 'submitted' : 'failed';
          const accepted = parseState === 'submitted';
          for (const row of rows) {
            if (row.documentId && parseDocumentIds.includes(row.documentId)) {
              row.status = accepted ? 'parse_submitted' : 'parse_failed';
            } else if (row.status === 'uploaded') {
              row.status = 'parse_skipped';
            }
          }
        } else {
          for (const row of rows) {
            if (row.status === 'uploaded') {
              row.status = 'parse_skipped';
            }
          }
        }
        setUploadReceipt(receiptFrom(rows, parseState, parseDocumentIds, parserConfig));
      }

      const failed = rows.filter((r) => r.status === 'upload_failed').length;
      if (failed === 0 && parseState !== 'failed') {
        setUploadReceipt(null);
        hideDocumentUploadModal();
        return 0;
      }
      return 500;
    },
    [
      uploadDocument,
      runDocumentByIds,
      findDocumentParseGaps,
      hideDocumentUploadModal,
    ],
  );

  const proceedUpload = useCallback(
    async ({
      fileList,
      parseOnCreation,
      tableColumnMode,
      tableColumnRoles,
    }: UploadFormSchemaType) => {
      // Build parser_config if column roles are configured
      let parserConfig: Record<string, any> | undefined;
      if (
        tableColumnMode === 'manual' &&
        tableColumnRoles &&
        Object.keys(tableColumnRoles).length > 0
      ) {
        parserConfig = {
          table_column_mode: 'manual',
          table_column_roles: tableColumnRoles,
        };
      }

      return runSubmission(
        toRows(fileList as (File | { file: File; path: string })[]),
        parserConfig,
        !!parseOnCreation,
      );
    },
    [runSubmission],
  );

  // Retry exactly the failed part of the last submission: re-upload the files
  // that failed (successful ones are never created twice), and re-submit the
  // parse run if its acceptance failed.
  const retryFailedUpload = useCallback(async () => {
    const current = uploadReceipt;
    if (!current) {
      return 0;
    }
    setRetryLoading(true);
    try {
      const rows = current.files.map((f) => ({ ...f }));
      const failedRows = rows.filter((r) => r.status === 'upload_failed');
      for (const row of failedRows) {
        row.status = 'uploading';
        setUploadReceipt(
          receiptFrom(rows, current.parseState, current.parseDocumentIds || [], current.parserConfig),
        );
        const entry = row.file;
        const file = entry instanceof File ? entry : entry?.file;
        if (!file) {
          row.status = 'upload_failed';
          row.detail = 'The selected file is gone; pick it again.';
          setUploadReceipt(
            receiptFrom(rows, current.parseState, current.parseDocumentIds || [], current.parserConfig),
          );
          continue;
        }
        const ret = await uploadDocument([file], current.parserConfig);
        const doc = Array.isArray(ret?.data)
          ? (ret.data as IDocumentInfo[])[0]
          : undefined;
        if (ret?.code === 0 && typeof doc?.id === 'string' && doc.id.trim() !== '') {
          row.documentId = doc.id;
          row.status = 'uploaded';
        } else {
          row.status = 'upload_failed';
          row.detail = ret?.message;
        }
        setUploadReceipt(
          receiptFrom(rows, current.parseState, current.parseDocumentIds || [], current.parserConfig),
        );
      }

      let parseState = current.parseState;
      if (parseState === 'failed') {
        const ids = current.parseDocumentIds || [];
        if (ids.length === 0) {
          parseState = 'skipped';
        } else {
          let code = 0;
          try {
            code = (await runDocumentByIds({
              documentIds: ids,
              run: 1,
            })) as number;
            code = code || 0;
          } catch {
            code = 500;
          }
          if (code === 0) {
            parseState = 'submitted';
            for (const row of rows) {
              if (row.documentId && ids.includes(row.documentId)) {
                row.status = 'parse_submitted';
              }
            }
          }
        }
        setUploadReceipt(receiptFrom(rows, parseState, current.parseDocumentIds || [], current.parserConfig));
      }

      const failed = rows.filter((r) => r.status === 'upload_failed').length;
      if (failed === 0 && parseState !== 'failed') {
        setUploadReceipt(null);
        hideDocumentUploadModal();
        return 0;
      }
      return 500;
    } finally {
      setRetryLoading(false);
    }
  }, [uploadReceipt, uploadDocument, runDocumentByIds, hideDocumentUploadModal]);

  const validateGapsAndUpload = useCallback(
    async (values: UploadFormSchemaType) => {
      const names = values.fileList.map((file) =>
        file instanceof File ? file.name : file.file.name,
      );
      const gaps = findParseGaps(names);
      if (gaps.length > 0) {
        Modal.warning({
          title: t(
            hasUnsupportedTypeGap(gaps)
              ? 'knowledgeDetails.uploadUnsupportedTypesTitle'
              : 'knowledgeDetails.uploadMissingModelsTitle',
          ),
          content: buildUploadGapModalContent(t, gaps, {
            missingModel: 'knowledgeDetails.addModelAfterUploadHint',
            autoSwitch: 'knowledgeDetails.reselectParserAfterUploadHint',
            manualSwitch: 'knowledgeDetails.manualSwitchAfterUploadHint',
            mixedSwitch: 'knowledgeDetails.mixedSwitchAfterUploadHint',
          }),
          okText: t('knowledgeDetails.continueUpload'),
          cancelText: t('common.cancel'),
          closable: false,
          onOk: () => {
            proceedUpload(values);
          },
        });
        return;
      }

      return proceedUpload(values);
    },
    [findParseGaps, proceedUpload, t],
  );

  const onDocumentUploadOk = useCallback(
    async (values: UploadFormSchemaType) => {
      if (values.fileList.length === 0) {
        return;
      }

      // The configured pipeline can no longer parse, so parse-on-creation
      // would silently do nothing. Confirm first; on "Continue upload" the
      // parsing is dropped. The gap check still runs because the backend
      // reseeds parser configs at upload regardless.
      if (values.parseOnCreation && (await checkPipelineMissing())) {
        Modal.warning({
          title: t('knowledgeDetails.uploadPipelineDeletedTitle'),
          content: t('knowledgeDetails.uploadPipelineDeletedContent'),
          okText: t('knowledgeDetails.continueUpload'),
          cancelText: t('common.cancel'),
          closable: false,
          onOk: () => {
            validateGapsAndUpload({ ...values, parseOnCreation: false });
          },
        });
        return;
      }

      return validateGapsAndUpload(values);
    },
    [checkPipelineMissing, validateGapsAndUpload, t],
  );

  return {
    documentUploadLoading: loading,
    onDocumentUploadOk,
    documentUploadVisible,
    hideDocumentUploadModal,
    showDocumentUploadModal,
    uploadReceipt,
    retryFailedUpload,
    retryLoading,
  };
};

function uploadedRows(rows: UploadFileReceipt[]): UploadFileReceipt[] {
  return rows.filter((r) => !!r.documentId);
}
