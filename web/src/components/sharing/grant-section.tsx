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
import { Input } from '@/components/ui/input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import {
  useEligibleEditors,
  useRemoveGrant,
  useSetGrant,
} from '@/hooks/use-sharing-request';
import {
  useFetchUserInfo,
  useListTenant,
  useListTenantUser,
} from '@/hooks/use-user-setting-request';
import {
  GranteeType,
  GrantPermission,
  IResourceGrant,
} from '@/interfaces/database/sharing';
import { formatDate } from '@/utils/date';
import {
  getGrantPermissionLabelKey,
  isGrantToOwnTeam,
  teamGrantTargets,
} from '@/utils/sharing';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

enum GranteeTab {
  User = 'user',
  Team = 'team',
  ById = 'by-id',
}

export function GrantSection({
  kind,
  resourceId,
  resourceTenantId,
  grants,
  isOwner,
  onTransfer,
  transferring,
}: {
  kind: string;
  resourceId: string;
  // The team the resource belongs to, which decides who may be granted.
  resourceTenantId?: string;
  grants: IResourceGrant[];
  // P0-3: 只有负责人能看到移交入口；接手人=本团队的具名协作者。
  isOwner?: boolean;
  onTransfer?(granteeId: string, granteeName: string): void;
  transferring?: boolean;
}) {
  const { t } = useTranslation();
  const { data: userInfo } = useFetchUserInfo();
  const dataset = kind === 'dataset';
  const { data: tenantUsers } = useListTenantUser(
    dataset ? '' : (resourceTenantId ?? ''),
    true,
  );
  const { data: tenants } = useListTenant();
  const { setGrant, loading: settingGrant } = useSetGrant();
  const { removeGrant, loading: removingGrant } = useRemoveGrant();

  const [activeTab, setActiveTab] = useState<GranteeTab>(GranteeTab.User);
  const [userTarget, setUserTarget] = useState('');
  const [teamTarget, setTeamTarget] = useState('');
  const [byIdType, setByIdType] = useState<GranteeType>(GranteeType.User);
  const [byIdValue, setByIdValue] = useState('');
  const [permission, setPermission] = useState<GrantPermission>(
    GrantPermission.Use,
  );
  const [grantError, setGrantError] = useState('');

  const [search, setSearch] = useState('');
  const [query, setQuery] = useState('');
  useEffect(() => {
    const timer = setTimeout(() => setQuery(search.trim()), 250);
    return () => clearTimeout(timer);
  }, [search]);
  const eligible = useEligibleEditors(
    dataset && isOwner ? resourceId : undefined,
    resourceTenantId,
    userInfo.id,
    query,
  );
  const searching = dataset && (eligible.isFetching || query !== search.trim());
  const userOptions = useMemo(() => {
    if (dataset) {
      const items =
        searching || eligible.isError ? [] : (eligible.data?.items ?? []);
      return items.map((item) => ({
        value: item.user_id,
        label: item.contact
          ? `${item.display_name} (${item.contact})`
          : item.display_name,
      }));
    }
    return tenantUsers
      .filter((user) => user.user_id !== userInfo.id)
      .map((user) => ({
        value: user.user_id,
        label: `${user.nickname || user.email} (${user.email})`,
      }));
  }, [
    dataset,
    searching,
    eligible.isError,
    eligible.data,
    tenantUsers,
    userInfo.id,
  ]);

  const teamOptions = useMemo(
    () => teamGrantTargets(tenants, resourceTenantId),
    [tenants, resourceTenantId],
  );
  // The access an approved publication gives the public team goes with the
  // publication, and is not revoked on its own.
  const publicTeam = tenants?.find((tenant) => tenant.public);

  const forDataset = dataset;
  const permissionOptions = useMemo(() => {
    const levels = [GrantPermission.View, GrantPermission.Use];
    if (!forDataset) levels.push(GrantPermission.Edit);
    else if (isOwner && activeTab === GranteeTab.User)
      levels.push(GrantPermission.Collaborate);
    return levels.map((value) => ({
      value,
      label: t(getGrantPermissionLabelKey(value)),
    }));
  }, [t, forDataset, isOwner, activeTab]);

  const idTypeOptions = useMemo(
    () => [
      { value: GranteeType.User, label: t('sharing.grants.userId') },
      { value: GranteeType.Tenant, label: t('sharing.grants.teamId') },
    ],
    [t],
  );

  const resolveTarget = useCallback((): {
    granteeType: string;
    granteeId: string;
  } | null => {
    switch (activeTab) {
      case GranteeTab.User:
        return userTarget
          ? { granteeType: GranteeType.User, granteeId: userTarget }
          : null;
      case GranteeTab.Team:
        return teamTarget
          ? { granteeType: GranteeType.Tenant, granteeId: teamTarget }
          : null;
      default:
        return byIdValue.trim()
          ? { granteeType: byIdType, granteeId: byIdValue.trim() }
          : null;
    }
  }, [activeTab, byIdType, byIdValue, teamTarget, userTarget]);

  const handleAddGrant = useCallback(async () => {
    const target = resolveTarget();
    setGrantError('');
    if (!target) {
      setGrantError(t('sharing.grants.pickTarget'));
      return;
    }
    if (
      target.granteeType === GranteeType.User &&
      target.granteeId === userInfo.id
    ) {
      setGrantError(t('sharing.grants.self'));
      return;
    }
    if (isGrantToOwnTeam({ ...target, tenantId: resourceTenantId })) {
      setGrantError(t('sharing.grants.ownTeam'));
      return;
    }
    if (!permissionOptions.some((opt) => opt.value === permission)) return;
    const data = await setGrant({ ...target, kind, resourceId, permission });
    if (data?.code === 0) {
      setUserTarget('');
      setTeamTarget('');
      setByIdValue('');
    }
  }, [
    resolveTarget,
    permissionOptions,
    setGrant,
    t,
    userInfo.id,
    resourceTenantId,
    kind,
    resourceId,
    permission,
  ]);

  const handleRevokeGrant = useCallback(
    (grant: IResourceGrant) => {
      removeGrant({
        kind,
        resourceId,
        granteeType: grant.grantee_type,
        granteeId: grant.grantee_id,
      });
    },
    [removeGrant, kind, resourceId],
  );

  return (
    <section className="space-y-4" data-testid="sharing-grant-section">
      <div className="space-y-1">
        <h3 className="text-base font-medium text-text-primary">
          {t('sharing.grants.title')}
        </h3>
        <p className="text-sm text-text-secondary break-words">
          {t('sharing.grants.description')}
        </p>
      </div>

      <ul className="divide-y divide-border-button rounded-md border border-border-button">
        {grants.length === 0 ? (
          <li className="p-3 text-sm text-text-secondary">
            {t('sharing.grants.empty')}
          </li>
        ) : (
          grants.map((grant) => (
            <GrantRow
              key={`${grant.grantee_type}:${grant.grantee_id}`}
              grant={grant}
              disabled={removingGrant}
              publicationMade={
                grant.grantee_type === GranteeType.Tenant &&
                grant.grantee_id === publicTeam?.tenant_id
              }
              onRevoke={handleRevokeGrant}
              // 工单 F01: 移交资格由后端 can_transfer 判定（负责人/在审/activeEditor），
              // 不再用当前搜索名单的有无决定按钮。
              canTransfer={
                forDataset &&
                !!grant.can_transfer &&
                grant.grantee_type === GranteeType.User
              }
              onTransfer={onTransfer}
              transferring={transferring}
            />
          ))
        )}
      </ul>

      <div className="space-y-3 rounded-md border border-border-button p-3">
        <Tabs
          value={activeTab}
          onValueChange={(value) => {
            setPermission(GrantPermission.Use);
            setGrantError('');
            setActiveTab(value as GranteeTab);
          }}
        >
          <TabsList>
            <TabsTrigger value={GranteeTab.User}>
              {t('sharing.grants.pickUser')}
            </TabsTrigger>
            <TabsTrigger value={GranteeTab.Team}>
              {t('sharing.grants.pickTeam')}
            </TabsTrigger>
            <TabsTrigger value={GranteeTab.ById}>
              {t('sharing.grants.byId')}
            </TabsTrigger>
          </TabsList>
        </Tabs>

        {activeTab === GranteeTab.User && (
          <SelectWithSearch
            alwaysShowSearch={dataset}
            loading={searching}
            emptyData={searching ? t('sharing.grants.searching') : undefined}
            onSearchChange={
              dataset
                ? (term) => {
                    setSearch(term);
                    setUserTarget('');
                  }
                : undefined
            }
            options={userOptions}
            value={userTarget}
            onChange={setUserTarget}
            triggerClassName="w-full"
            placeholder={t('sharing.grants.userPlaceholder')}
            testId="sharing-grant-user-select"
          />
        )}
        {activeTab === GranteeTab.Team && (
          <SelectWithSearch
            options={teamOptions}
            value={teamTarget}
            onChange={setTeamTarget}
            triggerClassName="w-full"
            placeholder={t('sharing.grants.teamPlaceholder')}
            testId="sharing-grant-team-select"
          />
        )}
        {activeTab === GranteeTab.ById && (
          <div className="space-y-2">
            <SelectWithSearch
              options={idTypeOptions}
              value={byIdType}
              onChange={(value) => setByIdType(value as GranteeType)}
              triggerClassName="w-full"
            />
            <Input
              value={byIdValue}
              onChange={(e) => setByIdValue(e.target.value)}
              placeholder={t('sharing.grants.idPlaceholder')}
            />
          </div>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <div className="min-w-40 flex-1">
            <SelectWithSearch
              options={permissionOptions}
              value={permission}
              onChange={(value) => setPermission(value as GrantPermission)}
              triggerClassName="w-full"
              testId="sharing-grant-permission-select"
            />
          </div>
          <ButtonLoading
            onClick={handleAddGrant}
            loading={settingGrant}
            data-testid="sharing-grant-add"
          >
            {t('sharing.grants.add')}
          </ButtonLoading>
        </div>
        {dataset && activeTab === GranteeTab.User && eligible.isError && (
          <p role="alert" className="text-sm text-state-error">
            {t('sharing.grants.loadFailed')}{' '}
            <button
              type="button"
              className="underline"
              onClick={() => eligible.refetch()}
            >
              {t('knowledgeCompilation.retryQuery')}
            </button>
          </p>
        )}
        {grantError && (
          <p className="text-sm text-state-error break-words">{grantError}</p>
        )}
      </div>
    </section>
  );
}

function GrantRow({
  grant,
  disabled,
  publicationMade,
  onRevoke,
  canTransfer,
  onTransfer,
  transferring,
}: {
  grant: IResourceGrant;
  disabled: boolean;
  // The grant an approved publication made to the public team: it is taken
  // back by withdrawing the publication, not on its own.
  publicationMade: boolean;
  onRevoke(grant: IResourceGrant): void;
  // 工单 F01: 后端判定该行是否可移交（负责人+非在审+activeEditor）。
  canTransfer?: boolean;
  onTransfer?(granteeId: string, granteeName: string): void;
  transferring?: boolean;
}) {
  const { t } = useTranslation();
  const isTeam = grant.grantee_type === GranteeType.Tenant;
  const typeLabel = t(isTeam ? 'sharing.grants.team' : 'sharing.grants.user');
  const granteeName = (
    <TruncatedText className="truncate">{grant.grantee_name}</TruncatedText>
  );

  return (
    <li className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 p-3 text-sm">
      <TruncatedText
        className="min-w-0 flex-1 basis-40 truncate font-medium text-text-primary"
        tooltip={grant.grantee_name}
      >
        {grant.grantee_name}
      </TruncatedText>
      <span className="shrink-0 rounded-sm bg-bg-card px-1.5 py-0.5 text-text-secondary">
        {typeLabel}
      </span>
      <span className="shrink-0 text-text-secondary">
        {t(getGrantPermissionLabelKey(grant.permission))}
      </span>
      <TruncatedText
        as="span"
        className="min-w-0 max-w-40 truncate text-text-secondary"
        tooltip={t('sharing.grants.grantedBy') + ': ' + grant.granted_by_name}
      >
        {grant.granted_by_name}
      </TruncatedText>
      <span className="shrink-0 text-text-disabled">
        {formatDate(grant.update_date)}
      </span>
      {canTransfer && onTransfer && (
        <ConfirmDeleteDialog
          title={t('sharing.grants.transferTitle')}
          okButtonText={t('sharing.grants.transfer')}
          onOk={() => onTransfer(grant.grantee_id, grant.grantee_name)}
          content={{
            node: (
              <span>
                {t('sharing.grants.transferConfirm', {
                  grantee: grant.grantee_name,
                })}
              </span>
            ),
          }}
        >
          <Button
            variant="secondary"
            size="sm"
            disabled={transferring || disabled}
            data-testid="sharing-grant-transfer"
          >
            {t('sharing.grants.transfer')}
          </Button>
        </ConfirmDeleteDialog>
      )}
      {!publicationMade && (
        <ConfirmDeleteDialog
          title={t('sharing.grants.revokeTitle')}
          okButtonText={t('sharing.grants.revoke')}
          onOk={() => onRevoke(grant)}
          content={{ node: granteeName }}
        >
          <Button
            variant="delete"
            size="sm"
            disabled={disabled}
            data-testid="sharing-grant-revoke"
          >
            {t('sharing.grants.revoke')}
          </Button>
        </ConfirmDeleteDialog>
      )}
    </li>
  );
}
