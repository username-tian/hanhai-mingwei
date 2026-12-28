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

import ListFilterBar from '@/components/list-filter-bar';
import { TableSkeleton } from '@/components/table-skeleton';
import { Button } from '@/components/ui/button';
import { HanhaiMingweiPagination } from '@/components/ui/hanhai-mingwei-pagination';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useGetPaginationWithRouter } from '@/hooks/logic-hooks';
import { useFetchGeneratedDocuments } from '@/hooks/use-generated-document-request';
import { getGeneratedDocumentErrorMessage } from '@/utils/generated-document-error';
import { pick } from 'lodash';
import { useCallback, useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { MyDocumentRow } from './document-row';

const ColumnCount = 6;

/** The documents the document pipeline made for the user: what is still
 *  being made, how long each is kept, and what was saved where. */
export default function MyDocuments() {
  const { t } = useTranslation();
  const { pagination, setPagination } = useGetPaginationWithRouter();
  const { current: page, pageSize } = pagination;
  const params = useMemo(
    () => ({ page, page_size: pageSize }),
    [page, pageSize],
  );
  const { documents, total, loading, isError, error, refetch } =
    useFetchGeneratedDocuments(params);

  const handlePageChange = useCallback(
    (page: number, pageSize: number) => {
      setPagination({ page, pageSize });
    },
    [setPagination],
  );

  return (
    <article
      className="size-full min-w-0 flex flex-col"
      data-testid="my-documents"
    >
      <header className="mb-4 min-w-0 px-5 pt-8">
        <ListFilterBar
          leftPanel={<div>{t('generatedDocument.list.title')}</div>}
          showFilter={false}
          showSearch={false}
          icon={'file'}
        />
      </header>

      <div className="flex-1 px-5 flex flex-col overflow-hidden">
        {isError ? (
          <div
            className="flex flex-1 flex-col items-center justify-center gap-3 text-sm text-text-secondary"
            role="alert"
            data-testid="my-documents-error"
          >
            <span>
              {getGeneratedDocumentErrorMessage(error ?? undefined, t)}
            </span>
            <Button variant="secondary" size="sm" onClick={() => refetch()}>
              {t('generatedDocument.retry')}
            </Button>
          </div>
        ) : (
          <>
            <Table rootClassName="flex-1 min-h-0 mb-4">
              <TableHeader>
                <TableRow>
                  <TableHead>{t('generatedDocument.list.name')}</TableHead>
                  <TableHead>{t('generatedDocument.list.status')}</TableHead>
                  <TableHead>{t('generatedDocument.list.format')}</TableHead>
                  <TableHead>{t('generatedDocument.list.created')}</TableHead>
                  <TableHead>{t('generatedDocument.list.kept')}</TableHead>
                  <TableHead className="w-0 whitespace-nowrap">
                    {t('generatedDocument.list.actions')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody className="max-h-96 overflow-y-auto">
                {loading ? (
                  <TableSkeleton columnsLength={ColumnCount} />
                ) : (documents ?? []).length > 0 ? (
                  (documents ?? []).map((document) => (
                    <MyDocumentRow key={document.id} document={document} />
                  ))
                ) : (
                  <TableRow>
                    <TableCell
                      colSpan={ColumnCount}
                      className="h-24 text-center text-text-secondary"
                      data-testid="my-documents-empty"
                    >
                      {t('generatedDocument.list.empty')}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
            <div className="flex shrink-0 justify-end pb-5">
              <HanhaiMingweiPagination
                {...pick(pagination, 'current', 'pageSize')}
                total={total ?? 0}
                onChange={handlePageChange}
              />
            </div>
          </>
        )}
      </div>
    </article>
  );
}
