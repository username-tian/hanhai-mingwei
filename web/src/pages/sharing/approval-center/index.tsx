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
import { Button, ButtonLoading } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import message from '@/components/ui/message';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import {
  useApplicationsToReview,
  useMyApplications,
  useReviewApplication,
} from '@/hooks/use-sharing-request';
import {
  ISharingApplication,
  PublicationScope,
} from '@/interfaces/database/sharing';
import { formatDate } from '@/utils/date';
import {
  getPublicationScopeLabelKey,
  getResourceKindLabelKey,
  PublicationState,
  resolvePublicationState,
} from '@/utils/sharing';
import { ShieldCheck } from 'lucide-react';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

enum ReviewTab {
  ToReview = 'to-review',
  Mine = 'mine',
}

const AllScopes = '';

export default function ApprovalCenter() {
  const { t } = useTranslation();
  const [activeTab, setActiveTab] = useState<ReviewTab>(ReviewTab.ToReview);

  const handleTabChange = useCallback((value: string) => {
    setActiveTab(value as ReviewTab);
  }, []);

  return (
    <div className="flex size-full min-w-0 flex-col overflow-hidden p-5">
      <header className="flex items-center gap-2 pb-4">
        <ShieldCheck className="size-5 shrink-0 text-text-secondary" />
        <h1 className="text-xl font-semibold text-text-primary">
          {t('sharing.applications.title')}
        </h1>
      </header>

      <Tabs value={activeTab} onValueChange={handleTabChange}>
        <TabsList>
          <TabsTrigger
            value={ReviewTab.ToReview}
            data-testid="review-tab-to-review"
          >
            {t('sharing.applications.toReview')}
          </TabsTrigger>
          <TabsTrigger value={ReviewTab.Mine} data-testid="review-tab-mine">
            {t('sharing.applications.mine')}
          </TabsTrigger>
        </TabsList>
      </Tabs>

      {/* Each view owns its request, so a tab only loads once it is opened. */}
      {activeTab === ReviewTab.ToReview ? (
        <ApplicationsToReview />
      ) : (
        <MyApplications />
      )}
    </div>
  );
}

function ApplicationsToReview() {
  const { t } = useTranslation();
  const [scope, setScope] = useState<string>(AllScopes);
  const { data, isPending, isError } = useApplicationsToReview(
    scope === AllScopes ? undefined : scope,
  );

  const scopeOptions = useMemo(
    () => [
      { value: AllScopes, label: t('sharing.applications.all') },
      {
        value: PublicationScope.Team,
        label: t('sharing.publication.scopeTeam'),
      },
      {
        value: PublicationScope.Global,
        label: t('sharing.publication.scopeGlobal'),
      },
      {
        value: PublicationScope.Public,
        label: t('sharing.publication.scopePublic'),
      },
    ],
    [t],
  );

  const handleScopeChange = useCallback((value: string) => {
    setScope(value);
  }, []);

  return (
    <div className="mt-4 flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex items-center gap-2">
        <span className="text-sm text-text-secondary">
          {t('sharing.applications.scope')}
        </span>
        <SelectWithSearch
          options={scopeOptions}
          value={scope}
          onChange={handleScopeChange}
          triggerClassName="w-48"
          testId="review-scope-select"
        />
      </div>
      <ApplicationTable
        data={data}
        isPending={isPending}
        isError={isError}
        emptyText={t('sharing.applications.emptyToReview')}
        renderActions={(application) => (
          <ReviewActions application={application} />
        )}
      />
    </div>
  );
}

function MyApplications() {
  const { t } = useTranslation();
  const { data, isPending, isError } = useMyApplications();

  return (
    <div className="mt-4 flex min-h-0 flex-1 flex-col">
      <ApplicationTable
        data={data}
        isPending={isPending}
        isError={isError}
        emptyText={t('sharing.applications.emptyMine')}
      />
    </div>
  );
}

function ApplicationTable({
  data,
  isPending,
  isError,
  emptyText,
  renderActions,
}: {
  data: ReturnType<typeof useMyApplications>['data'];
  isPending: boolean;
  isError: boolean;
  emptyText: string;
  renderActions?(application: ISharingApplication): React.ReactNode;
}) {
  const { t } = useTranslation();
  const items = data?.items ?? [];
  // One spanning cell over every column: a count short of the columns leaves
  // the last ones outside it and the message off centre.
  const colSpan = renderActions ? 8 : 7;
  // Fixed column widths, in order. Laid out automatically, the text columns
  // took what their content asked for and the table grew past its container,
  // where the review buttons sat cut off at the edge until the table was
  // scrolled sideways.
  const widths = renderActions
    ? ['21%', '6%', '9%', '8%', '14%', '13%', '16%', '13%']
    : ['25%', '7%', '10%', '9%', '16%', '17%', '16%'];

  return (
    <div className="min-h-0 flex-1 overflow-auto rounded-lg border border-border-default">
      <Table rootClassName="rounded-lg" className="table-fixed min-w-[1120px]">
        <TableHeader>
          <TableRow className="hover:bg-bg-title">
            <TableHead style={{ width: widths[0] }} className="h-12 px-4">
              {t('sharing.applications.resource')}
            </TableHead>
            <TableHead style={{ width: widths[1] }} className="h-12 px-4">
              {t('sharing.applications.kind')}
            </TableHead>
            <TableHead style={{ width: widths[2] }} className="h-12 px-4">
              {t('sharing.applications.applicant')}
            </TableHead>
            <TableHead style={{ width: widths[3] }} className="h-12 px-4">
              {t('sharing.applications.target')}
            </TableHead>
            <TableHead style={{ width: widths[4] }} className="h-12 px-4">
              {t('sharing.applications.applyTime')}
            </TableHead>
            <TableHead style={{ width: widths[5] }} className="h-12 px-4">
              {t('sharing.applications.comment')}
            </TableHead>
            <TableHead style={{ width: widths[6] }} className="h-12 px-4">
              {t('sharing.applications.status')}
            </TableHead>
            {renderActions && (
              <TableHead style={{ width: widths[7] }} className="h-12 px-4">
                {t('sharing.applications.action')}
              </TableHead>
            )}
          </TableRow>
        </TableHeader>
        <TableBody>
          {isError ? (
            <TableRow>
              <TableCell colSpan={colSpan} className="h-24 text-center">
                {t('sharing.loadFailed')}
              </TableCell>
            </TableRow>
          ) : isPending ? (
            <TableRow>
              <TableCell colSpan={colSpan} className="h-24 text-center">
                <div className="flex items-center justify-center">
                  <div className="h-4 w-4 animate-spin rounded-full border-2 border-solid border-current border-r-transparent align-[-0.125em] motion-reduce:animate-[spin_1.5s_linear_infinite]" />
                </div>
              </TableCell>
            </TableRow>
          ) : items.length === 0 ? (
            <TableRow>
              <TableCell colSpan={colSpan} className="h-24 text-center">
                {emptyText}
              </TableCell>
            </TableRow>
          ) : (
            items.map((application) => (
              <ApplicationRow
                key={application.id}
                application={application}
                renderActions={renderActions}
              />
            ))
          )}
        </TableBody>
      </Table>
    </div>
  );
}

function ApplicationRow({
  application,
  renderActions,
}: {
  application: ISharingApplication;
  renderActions?(application: ISharingApplication): React.ReactNode;
}) {
  const { t } = useTranslation();
  const state = resolvePublicationState({
    publication_status: application.status,
  });
  const targetLabel = t(getPublicationScopeLabelKey(application.scope));

  return (
    <TableRow className="hover:bg-bg-card">
      <TableCell className="max-w-64 px-4">
        <TruncatedText
          className="truncate font-medium text-text-primary"
          tooltip={application.resource_title}
        >
          {application.resource_title}
        </TruncatedText>
      </TableCell>
      <TableCell className="px-4">
        <span className="block max-w-32 truncate">
          {t(getResourceKindLabelKey(application.resource_kind))}
        </span>
      </TableCell>
      <TableCell className="max-w-40 px-4">
        <TruncatedText
          className="truncate"
          tooltip={application.applied_by_name}
        >
          {application.applied_by_name}
        </TruncatedText>
      </TableCell>
      <TableCell className="px-4">
        <span className="block max-w-32 truncate">{targetLabel}</span>
      </TableCell>
      <TableCell className="px-4 whitespace-nowrap text-text-secondary">
        {formatDate(application.update_date)}
      </TableCell>
      <TableCell className="max-w-64 px-4">
        <TruncatedText className="truncate" tooltip={application.comment}>
          {application.comment}
        </TruncatedText>
      </TableCell>
      <TableCell className="max-w-48 px-4">
        <PublicationStatusBadge state={state} />
        {state === PublicationState.Rejected && application.review_comment && (
          <TruncatedText
            className="mt-1 max-w-48 truncate text-text-secondary"
            tooltip={application.review_comment}
          >
            {t('sharing.publication.rejectedComment', {
              comment: application.review_comment,
            })}
          </TruncatedText>
        )}
      </TableCell>
      {renderActions && (
        <TableCell className="px-4">{renderActions(application)}</TableCell>
      )}
    </TableRow>
  );
}

function ReviewActions({ application }: { application: ISharingApplication }) {
  const { t } = useTranslation();
  const { reviewApplication, loading } = useReviewApplication();
  const [rejectOpen, setRejectOpen] = useState(false);
  const [rejectComment, setRejectComment] = useState('');

  const handleApprove = useCallback(async () => {
    const data = await reviewApplication({
      applicationId: application.id,
      approve: true,
      comment: '',
      resourceKind: application.resource_kind,
      resourceId: application.resource_id,
    });
    if (data?.code === 0) {
      message.success(t('sharing.applications.reviewed'));
    }
  }, [application, reviewApplication, t]);

  const handleOpenReject = useCallback(() => {
    setRejectComment('');
    setRejectOpen(true);
  }, []);

  const handleRejectOpenChange = useCallback((open: boolean) => {
    setRejectOpen(open);
  }, []);

  const handleCloseReject = useCallback(() => {
    setRejectOpen(false);
  }, []);

  const handleRejectCommentChange = useCallback(
    (event: React.ChangeEvent<HTMLTextAreaElement>) => {
      setRejectComment(event.target.value);
    },
    [],
  );

  const handleReject = useCallback(async () => {
    const data = await reviewApplication({
      applicationId: application.id,
      approve: false,
      comment: rejectComment,
      resourceKind: application.resource_kind,
      resourceId: application.resource_id,
    });
    if (data?.code === 0) {
      message.success(t('sharing.applications.reviewed'));
      setRejectOpen(false);
    }
  }, [application, rejectComment, reviewApplication, t]);

  return (
    <>
      <div className="flex items-center gap-2">
        <ButtonLoading
          variant="secondary"
          size="sm"
          onClick={handleApprove}
          loading={loading}
          data-testid="application-approve"
        >
          {t('sharing.applications.approve')}
        </ButtonLoading>
        <Button
          variant="secondary"
          size="sm"
          disabled={loading}
          onClick={handleOpenReject}
          data-testid="application-reject"
        >
          {t('sharing.applications.reject')}
        </Button>
      </div>
      {rejectOpen && (
        <Dialog open onOpenChange={handleRejectOpenChange}>
          <DialogContent className="sm:max-w-[425px]">
            <DialogHeader>
              <DialogTitle className="min-w-0">
                {t('sharing.applications.rejectTitle')}
              </DialogTitle>
              <TruncatedText
                as="div"
                className="truncate text-sm text-text-secondary"
                tooltip={application.resource_title}
              >
                {application.resource_title}
              </TruncatedText>
            </DialogHeader>
            <Textarea
              rows={3}
              value={rejectComment}
              onChange={handleRejectCommentChange}
              placeholder={t('sharing.applications.rejectPlaceholder')}
            />
            <DialogFooter>
              <Button variant="transparent" onClick={handleCloseReject}>
                {t('common.cancel')}
              </Button>
              <ButtonLoading onClick={handleReject} loading={loading}>
                {t('sharing.applications.reject')}
              </ButtonLoading>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}
