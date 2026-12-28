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

import { ConfirmDeleteDialog } from '@/components/confirm-delete-dialog';
import { TruncatedText } from '@/components/truncated-text';
import { Button, ButtonLoading } from '@/components/ui/button';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Textarea } from '@/components/ui/textarea';
import {
  useApplyPublication,
  useWithdrawPublication,
} from '@/hooks/use-sharing-request';
import { PublicationScope } from '@/interfaces/database/sharing';
import {
  canApplyPublication,
  canWithdrawPublication,
  getPublicationScopeTipKey,
  PublicationState,
} from '@/utils/sharing';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

export function PublicationSection({
  kind,
  resourceId,
  state,
  reviewComment,
  inPublicTeam,
}: {
  kind: string;
  resourceId: string;
  state: PublicationState;
  reviewComment?: string;
  approverName?: string;
  // The resource belongs to the public team: P0-2 只显示"申请全员使用"，
  // 团队与全局入口（映射已由后端完成）在这里不再出现。
  inPublicTeam?: boolean;
}) {
  const { t } = useTranslation();
  const { applyPublication, loading: applying } = useApplyPublication();
  const { withdrawPublication, loading: withdrawing } =
    useWithdrawPublication();

  const [scope, setScope] = useState<PublicationScope>(
    inPublicTeam ? PublicationScope.Public : PublicationScope.Team,
  );
  const [comment, setComment] = useState('');
  const inForce = canWithdrawPublication(state);
  const rejected = state === PublicationState.Rejected;

  const scopeOptions = useMemo(
    () => [
      ...(inPublicTeam
        ? []
        : [
            {
              value: PublicationScope.Team,
              label: t('sharing.publication.scopeTeam'),
            },
          ]),
      {
        value: PublicationScope.Public,
        label: t('sharing.publication.scopePublic'),
      },
    ],
    [t, inPublicTeam],
  );

  const handleScopeChange = useCallback((value: string) => {
    setScope(value as PublicationScope);
  }, []);

  const handleSubmit = useCallback(async () => {
    const data = await applyPublication({ kind, resourceId, scope, comment });
    if (data?.code === 0) {
      setComment('');
    }
  }, [applyPublication, kind, resourceId, scope, comment]);

  const handleWithdraw = useCallback(async () => {
    await withdrawPublication({ kind, resourceId });
  }, [withdrawPublication, kind, resourceId]);

  return (
    <section className="space-y-3" data-testid="sharing-publication-section">
      <h3 className="text-base font-medium text-text-primary">
        {t('sharing.publication.title')}
      </h3>

      {rejected && (
        <div className="space-y-1 rounded-md bg-bg-card p-3 text-sm">
          <p className="text-text-primary break-words">
            {t('sharing.publication.rejectedNote')}
          </p>
          {reviewComment && (
            <p className="text-text-secondary break-words">
              {t('sharing.publication.rejectedComment', {
                comment: reviewComment,
              })}
            </p>
          )}
        </div>
      )}

      {inForce ? (
        <div className="space-y-3 rounded-md bg-bg-card p-3 text-sm">
          <p className="text-text-primary break-words">
            {state === PublicationState.PublishedPublic
              ? t('sharing.publication.publishedPublicNote')
              : t('sharing.publication.frozenNote')}
          </p>
          <ConfirmDeleteDialog
            title={t('sharing.publication.withdrawTitle')}
            okButtonText={t('sharing.publication.withdraw')}
            content={{ title: t('sharing.publication.withdrawContent') }}
            onOk={handleWithdraw}
          >
            <Button
              variant="secondary"
              disabled={withdrawing || applying}
              data-testid="sharing-withdraw"
            >
              {t('sharing.publication.withdraw')}
            </Button>
          </ConfirmDeleteDialog>
        </div>
      ) : (
        canApplyPublication(state) && (
          <div className="space-y-3 rounded-md border border-border-button p-3">
            <div className="space-y-2">
              <div className="text-sm text-text-primary">
                {t('sharing.publication.scope')}
              </div>
              <SelectWithSearch
                options={scopeOptions}
                value={scope}
                onChange={handleScopeChange}
                triggerClassName="w-full"
                testId="sharing-scope-select"
              />
              <p className="text-xs text-text-secondary break-words">
                {t(getPublicationScopeTipKey(scope))}
              </p>
            </div>
            <div className="space-y-2">
              <div className="text-sm text-text-primary">
                {t('sharing.publication.comment')}
              </div>
              <Textarea
                rows={3}
                value={comment}
                onChange={(e) => setComment(e.target.value)}
                placeholder={t('sharing.publication.commentPlaceholder')}
              />
            </div>
            <p className="text-xs text-text-secondary break-words">
              {t('sharing.publication.frozenNote')}
            </p>
            <ButtonLoading
              onClick={handleSubmit}
              loading={applying || withdrawing}
              data-testid="sharing-apply"
            >
              {t('sharing.publication.submit')}
            </ButtonLoading>
          </div>
        )
      )}
    </section>
  );
}

export function PublicationFacts({
  reviewComment,
  approverName,
  applicantName,
}: {
  reviewComment?: string;
  approverName?: string;
  applicantName?: string;
}) {
  const { t } = useTranslation();
  const facts = [
    approverName && {
      label: t('sharing.publication.approver'),
      value: approverName,
    },
    applicantName && {
      label: t('sharing.publication.appliedBy'),
      value: applicantName,
    },
  ].filter(Boolean) as { label: string; value: string }[];

  return (
    <>
      {facts.map((fact) => (
        <div
          key={fact.label}
          className="flex min-w-0 items-start gap-2 text-sm"
        >
          <span className="shrink-0 text-text-secondary">{fact.label}</span>
          <TruncatedText
            as="span"
            className="min-w-0 truncate text-text-primary"
            tooltip={fact.value}
          >
            {fact.value}
          </TruncatedText>
        </div>
      ))}
      {reviewComment && (
        <div className="flex min-w-0 items-start gap-2 text-sm">
          <span className="shrink-0 text-text-secondary">
            {t('sharing.publication.reviewComment')}
          </span>
          <span className="min-w-0 text-text-primary break-words">
            {reviewComment}
          </span>
        </div>
      )}
    </>
  );
}
