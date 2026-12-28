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
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PublicationStatusBadge } from './publication-status-badge';
import { ResourceSharingDialog } from './resource-sharing-dialog';
import {
  PublicationStatusSource,
  resolvePublicationState,
} from '@/utils/sharing';

// A read-only status row with the entry point to the sharing dialog. It
// replaces the "me / team" permission picker that used to sit in settings
// forms: visibility is now an approved state, not a field to save.
export function SharingVisibilityField({
  kind,
  id,
  source,
}: {
  kind: string;
  id: string;
  source: PublicationStatusSource;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const state = resolvePublicationState(source);

  const handleOpenChange = useCallback((nextOpen: boolean) => {
    setOpen(nextOpen);
  }, []);

  const handleOpen = useCallback(() => {
    setOpen(true);
  }, []);

  return (
    <>
      <div
        className="flex w-full flex-wrap items-center justify-between gap-x-4 gap-y-2"
        data-testid="sharing-visibility-field"
      >
        <span className="shrink-0 text-sm text-text-secondary">
          {t('sharing.statusTitle')}
        </span>
        <div className="flex min-w-0 flex-1 items-center justify-end gap-2">
          <PublicationStatusBadge state={state} />
          <span className="hidden min-w-0 truncate text-sm text-text-secondary md:inline">
            {t('sharing.publication.frozenNote')}
          </span>
          {/* Sits inside a settings <form>; without this the click would
              submit the form instead of only opening the dialog. */}
          <Button
            type="button"
            variant="secondary"
            size="sm"
            className="shrink-0"
            onClick={handleOpen}
            data-testid="sharing-visibility-open"
          >
            {t('sharing.share')}
          </Button>
        </div>
      </div>
      {open && (
        <ResourceSharingDialog
          kind={kind}
          id={id}
          open={open}
          onOpenChange={handleOpenChange}
        />
      )}
    </>
  );
}
