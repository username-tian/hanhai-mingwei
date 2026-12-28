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

import DocumentPreview from '@/components/document-preview';
import { ListPageCard } from '@/components/list-page-card';
import { Button } from '@/components/ui/button';
import { useTranslate } from '@/hooks/common-hooks';
import { LucideDownload } from 'lucide-react';
import { useCallback } from 'react';

// The manual is shipped as a static asset of the frontend bundle, so it is
// readable without an API call.
const manualUrl = '/manual/hanhai-manual-v1.1.pdf';
const manualFileName = '瀚海明微产品操作手册-V1.1.pdf';

export default function Manual() {
  const { t } = useTranslate('manual');

  const download = useCallback(() => {
    const link = document.createElement('a');
    link.href = manualUrl;
    link.download = manualFileName;
    link.click();
  }, []);

  return (
    <ListPageCard>
      <div className="flex items-center justify-between gap-4 px-5 pb-4 pt-5">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="min-w-0 overflow-hidden text-2xl font-semibold">
            {t('title')}
          </h1>
          <p className="text-sm text-text-secondary">{t('description')}</p>
        </div>
        <Button variant="outline" size="sm" onClick={download}>
          <LucideDownload />
          {t('download')}
        </Button>
      </div>
      <div className="min-h-0 flex-1 border-t border-border-default">
        <DocumentPreview fileType="pdf" className="p-5" url={manualUrl} />
      </div>
    </ListPageCard>
  );
}
