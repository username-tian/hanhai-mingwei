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

import { HanhaiMingweiAvatar } from '@/components/hanhai-mingwei-avatar';
import { SearchHighlight } from '@/components/search-highlight';
import { Button } from '@/components/ui/button';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import {
  useFetchUserInfo,
  useFetchTenantInfo,
  useListTenant,
} from '@/hooks/use-user-setting-request';
import { ITenant } from '@/interfaces/database/user-setting';
import { useSwitchTeam } from '@/layouts/components/app-sidebar/use-workspace-scope';
import { resolveTeamRole } from '@/utils/module-access';
import { LogOut } from 'lucide-react';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { TenantMembershipStatus } from '@/constants/setting';
import { TenantRole } from '../constants';
import { useHandleAgreeTenant, useHandleQuitUser } from './hooks';

type Translate = ReturnType<typeof useTranslation>['t'];

// The public team is named by the interface; any other team by what the list
// calls it.
const teamNameOf = (tenant: ITenant, t: Translate) =>
  tenant.public ? t('setting.publicTeam') : tenant.nickname;

const TenantTable = ({
  searchTerm,
  disabled = false,
}: {
  searchTerm: string;
  disabled?: boolean;
}) => {
  const { t } = useTranslation();
  const { data, loading, isError, refetch } = useListTenant();
  const { data: active } = useFetchTenantInfo();
  const { switchTeam, loading: switching } = useSwitchTeam();
  const [failed, setFailed] = useState(false);
  const changeTeam = async (id: string) => {
    if (switching || disabled || active?.tenant_id === id) return;
    setFailed(false);
    try {
      if (!(await switchTeam(id))) setFailed(true);
    } catch {
      setFailed(true);
    }
  };
  const { handleAgree } = useHandleAgreeTenant();
  const { data: user } = useFetchUserInfo();
  const { handleQuitTenantUser } = useHandleQuitUser();
  const sortedData = useMemo(() => {
    const wanted = searchTerm.trim().toLowerCase();
    return (data ?? [])
      .filter(
        (tenant) =>
          tenant.status === TenantMembershipStatus.Joined ||
          tenant.status === TenantMembershipStatus.Invited,
      )
      .filter(
        (tenant) =>
          !wanted ||
          [
            teamNameOf(tenant, t),
            tenant.email,
            tenant.tenant_id === user.id ? t('setting.personalWorkspace') : '',
          ].some((value) => value?.toLowerCase().includes(wanted)),
      );
  }, [data, searchTerm, t, user.id]);

  if (isError)
    return (
      <div role="alert">
        {t('setting.teamsLoadFailed')}{' '}
        <Button variant="secondary" onClick={() => void refetch()}>
          {t('explore.home.retry')}
        </Button>
      </div>
    );

  return (
    <div className="rounded-lg scrollbar-auto overflow-x-auto border border-border-default">
      {failed && (
        <p className="p-3 text-state-error" role="alert">
          {t('setting.teamSwitchError')}
        </p>
      )}
      <Table rootClassName="rounded-lg">
        <TableHeader>
          <TableRow className="hover:bg-bg-title">
            <TableHead className="h-12 px-4">{t('common.name')}</TableHead>
            <TableHead className="h-12 px-4">
              {t('setting.membershipRole')}
            </TableHead>
            <TableHead className="h-12 px-4">
              {t('setting.membershipState')}
            </TableHead>
            <TableHead className="h-12 px-4">{t('common.action')}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {loading && !sortedData.length ? (
            <TableRow>
              <TableCell colSpan={4} className="h-24 text-center">
                <div className="flex items-center justify-center">
                  <div className="h-4 w-4 animate-spin rounded-full border-2 border-solid border-current border-r-transparent align-[-0.125em] motion-reduce:animate-[spin_1.5s_linear_infinite]"></div>
                </div>
              </TableCell>
            </TableRow>
          ) : sortedData && sortedData.length > 0 ? (
            sortedData.map((tenant) => (
              <TableRow key={tenant.tenant_id} className="hover:bg-bg-card">
                <TableCell className="p-4 max-w-[20rem]">
                  <div className="flex items-center gap-1">
                    <HanhaiMingweiAvatar
                      isPerson
                      className="size-4 shrink-0"
                      avatar={tenant.avatar}
                      name={teamNameOf(tenant, t)}
                    />
                    {/* A team's name is the user's to choose and may be long: the
                        cell is bounded, and the name wraps inside it. */}
                    <SearchHighlight
                      text={
                        tenant.tenant_id === user.id
                          ? t('setting.personalWorkspace')
                          : teamNameOf(tenant, t)
                      }
                      query={searchTerm}
                      className="break-all"
                    />
                  </div>
                </TableCell>
                <TableCell className="p-4">
                  {tenant.status === TenantMembershipStatus.Invited
                    ? '—'
                    : t('moduleAccess.' + resolveTeamRole(tenant.role))}
                </TableCell>
                <TableCell className="p-4">
                  {tenant.status === TenantMembershipStatus.Invited ? (
                    t('setting.membershipInvited')
                  ) : active?.tenant_id === tenant.tenant_id ? (
                    <strong className="text-accent-primary">
                      {t('setting.membershipCurrent')}
                    </strong>
                  ) : (
                    t('setting.membershipJoined')
                  )}
                </TableCell>
                {/* Nobody leaves the public team: what the administrator shares
                    there is every member's to use. */}
                <TableCell className="p-4">
                  {tenant.status === TenantMembershipStatus.Invited ? (
                    <div className="flex gap-2">
                      <Button
                        variant="secondary"
                        className=" h-auto"
                        onClick={handleAgree(tenant.tenant_id, true)}
                      >
                        {t(`setting.agree`)}
                      </Button>
                      <Button
                        variant="secondary"
                        className=" h-auto"
                        onClick={handleAgree(tenant.tenant_id, false)}
                      >
                        {t(`setting.refuse`)}
                      </Button>
                    </div>
                  ) : (
                    <div className="flex items-center gap-2">
                      {tenant.status === TenantMembershipStatus.Joined &&
                        active?.tenant_id !== tenant.tenant_id && (
                          <Button
                            variant="secondary"
                            size="sm"
                            disabled={switching || disabled}
                            onClick={() => void changeTeam(tenant.tenant_id)}
                          >
                            {t('setting.switchTeam')}
                          </Button>
                        )}
                      {!tenant.public &&
                      tenant.role === TenantRole.Normal &&
                      user.id !== tenant.tenant_id ? (
                        <Button
                          variant="secondary"
                          size="icon"
                          disabled={switching || disabled}
                          aria-label={t('setting.quit')}
                          className="h-8 w-8 "
                          onClick={handleQuitTenantUser(
                            user.id,
                            tenant.tenant_id,
                          )}
                        >
                          {/* {t('setting.quit')} */}
                          <LogOut />
                        </Button>
                      ) : null}
                    </div>
                  )}
                </TableCell>
              </TableRow>
            ))
          ) : (
            <TableRow>
              <TableCell colSpan={4} className="h-24 text-center">
                {t('common.noData')}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  );
};

export default TenantTable;
