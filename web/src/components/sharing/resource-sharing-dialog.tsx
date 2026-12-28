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

import { PublicationStatusBadge } from '@/components/sharing/publication-status-badge';
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Separator } from '@/components/ui/separator';
import { Spin } from '@/components/ui/spin';
import {
  useResourceAccess,
  useTransferDataset,
} from '@/hooks/use-sharing-request';
import { useListTenant } from '@/hooks/use-user-setting-request';
import { AccessSource } from '@/interfaces/database/sharing';
import {
  getAccessExplanationKey,
  getResourceKindLabelKey,
  owningTeamName,
  PublicationState,
  resolvePublicationState,
} from '@/utils/sharing';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { GrantSection } from './grant-section';
import { PublicationFacts, PublicationSection } from './publication-section';

export type ResourceSharingDialogProps = {
  kind: string;
  id: string;
  open: boolean;
  onOpenChange(open: boolean): void;
};

export function ResourceSharingDialog({
  kind,
  id,
  open,
  onOpenChange,
}: ResourceSharingDialogProps) {
  const { t } = useTranslation();
  // Only fetch while open: the review is per-resource and goes stale as soon
  // as anyone changes a grant, so a closed dialog keeps nothing cached.
  const { data, isPending, isError, refetch } = useResourceAccess(
    kind,
    id,
    open,
  );
  const { data: tenants } = useListTenant();
  const { transferDataset, loading: transferring } = useTransferDataset();
  const [transferError, setTransferError] = useState<string | null>(null);
  const handleTransfer = useCallback(
    async (granteeId: string) => {
      setTransferError(null);
      try {
        const body = await transferDataset({
          kind,
          resourceId: id,
          userId: granteeId,
        });
        if (body.code === 0) onOpenChange(false);
        else
          setTransferError(body.message || t('sharing.grants.transferUnknown'));
      } catch {
        setTransferError(t('sharing.grants.transferUnknown'));
      }
    },
    [transferDataset, kind, id, onOpenChange, t],
  );
  // The review carries the publication under "publication"; a list item
  // carries its status under "publication_status". Read from the field the
  // review does not have, every state came out private: a resource under
  // review or published looked private, could not be withdrawn, and a
  // rejection was never shown to the one who applied.
  const state = resolvePublicationState(
    data?.publication
      ? { ...data, publication_status: data.publication.status }
      : data,
  );
  // The team the resource belongs to: grants go by it, not by the team the
  // caller is working in.
  const owningTeam = owningTeamName(data?.tenant_id, tenants);

  const handleRetry = useCallback(() => {
    refetch();
  }, [refetch]);

  const explanationKey = getAccessExplanationKey(data?.my_access?.source);
  const isOwner = data?.my_access?.source === AccessSource.Owner;
  const publication = data?.publication;
  const headerTitle = data?.title || t('sharing.title');

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        className="flex max-h-[85vh] flex-col overflow-hidden sm:max-w-[600px]"
        data-testid="resource-sharing-dialog"
      >
        <DialogHeader className="min-w-0">
          <DialogTitle className="min-w-0">
            <TruncatedText
              as="span"
              className="block truncate"
              tooltip={headerTitle}
            >
              {headerTitle}
            </TruncatedText>
          </DialogTitle>
          <DialogDescription className="min-w-0 truncate">
            {t(getResourceKindLabelKey(kind))}
          </DialogDescription>
        </DialogHeader>

        {isPending && (
          <div className="flex items-center justify-center py-10">
            <Spin />
          </div>
        )}

        {isError && (
          <div className="flex flex-col items-center gap-3 py-10 text-sm text-text-secondary">
            <span>{t('sharing.loadFailed')}</span>
            <Button variant="secondary" onClick={handleRetry}>
              {t('sharing.retry')}
            </Button>
          </div>
        )}

        {data && (
          <div className="min-h-0 flex-1 space-y-5 overflow-y-auto">
            <section className="space-y-2" data-testid="sharing-status-section">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <span className="shrink-0 text-sm text-text-secondary">
                  {t('sharing.statusTitle')}
                </span>
                <PublicationStatusBadge state={state} />
              </div>
              {owningTeam && (
                <div className="text-sm text-text-secondary break-words">
                  {t('sharing.owningTeam')}
                  {': '}
                  <TruncatedText
                    as="span"
                    className="font-medium text-text-primary"
                    tooltip={owningTeam}
                  >
                    {owningTeam}
                  </TruncatedText>
                </div>
              )}
              <PublicationFacts
                reviewComment={publication?.review_comment}
                approverName={publication?.approved_by_name}
                applicantName={publication?.applied_by_name}
              />
              {data.legacy_team && (
                <p className="text-sm text-text-secondary break-words">
                  {t('sharing.legacyTeam')}
                </p>
              )}
            </section>

            {explanationKey && (
              <section className="text-sm text-text-secondary break-words">
                <h3 className="mb-1 text-base font-medium text-text-primary">
                  {t('sharing.whyVisible')}
                </h3>
                <p>{t(explanationKey)}</p>
              </section>
            )}

            {isOwner && (
              <>
                <Separator />
                <PublicationSection
                  kind={kind}
                  resourceId={id}
                  state={state}
                  reviewComment={publication?.review_comment}
                  inPublicTeam={
                    data.tenant_id ===
                    tenants?.find((tenant) => tenant.public)?.tenant_id
                  }
                />
              </>
            )}

            {data.manager && (
              <>
                <Separator />
                <GrantSection
                  key={JSON.stringify([kind, id, data.tenant_id])}
                  kind={kind}
                  resourceId={id}
                  resourceTenantId={data.tenant_id}
                  grants={data.grants}
                  isOwner={isOwner}
                  onTransfer={
                    [
                      PublicationState.PendingTeam,
                      PublicationState.PendingPublic,
                      PublicationState.PendingGlobal,
                    ].includes(state)
                      ? undefined
                      : handleTransfer
                  }
                  transferring={transferring}
                />
                {transferError && (
                  <p className="text-sm text-state-error break-words">
                    {transferError}
                  </p>
                )}
              </>
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}
