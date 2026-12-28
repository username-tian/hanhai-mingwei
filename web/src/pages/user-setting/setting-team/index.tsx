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

import { PageFrame } from '@/components/page-frame';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { useTranslation } from 'react-i18next';
import { useModuleAccess } from '@/hooks/use-module-access';
import { Routes } from '@/routes';
import { Link } from 'react-router';
import CreatingTeamModal from './create-team-modal';
import SwitchFailureNotice from './switch-failure-notice';
import { ModuleAccessSettings } from './module-access-matrix';

import Spotlight from '@/components/spotlight';
import { SearchInput } from '@/components/ui/input';
import { UserPlus } from 'lucide-react';
import { useState } from 'react';
import AddingUserModal from './add-user-modal';
import { DocumentDesignCard } from './document-design-card';
import { CompileDefaultsCard } from './compile-defaults-card';
import { useAddUser, useCreateTeam } from './hooks';
import TenantTable from './tenant-table';
import UserTable from './user-table';

const UserSettingTeam = () => {
  const { t } = useTranslation();
  const { tenantId, isOwner } = useModuleAccess();
  const {
    creatingTeamModalVisible,
    hideCreatingTeamModal,
    showCreatingTeamModal,
    handleCreateTeamOk,
    creatingTeam,
    switchingTeam,
    unswitchedTeam,
    retrySwitchTeam,
  } = useCreateTeam();
  const changing = !!(creatingTeam || switchingTeam || unswitchedTeam);
  const canInvite = !!tenantId && isOwner && !changing;
  const [searchTerm, setSearchTerm] = useState('');
  const [searchUser, setSearchUser] = useState('');
  const {
    addingTenantModalVisible,
    hideAddingTenantModal,
    showAddingTenantModal,
    handleAddUserOk,
    inviting,
  } = useAddUser();

  return (
    <PageFrame className="relative">
      <Spotlight />

      <div className="h-full overflow-x-hidden overflow-y-auto">
        <div className="flex flex-wrap items-center justify-end gap-3 px-4 pt-4">
          <Link
            data-testid="team-approval-center-link"
            className="text-sm text-text-secondary hover:underline"
            to={Routes.ApprovalCenter}
          >
            {t('setting.reviewAccess')}
          </Link>
          <Button
            data-testid="create-team"
            onClick={showCreatingTeamModal}
            disabled={changing}
          >
            {t('setting.createTeam')}
          </Button>
        </div>
        {unswitchedTeam && (
          <SwitchFailureNotice
            team={unswitchedTeam}
            switching={!!switchingTeam}
            onRetry={retrySwitchTeam}
          />
        )}
        {canInvite && (
          <Card className="bg-transparent border-none">
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0 p-4">
              {/* <User className="mr-2 h-5 w-5 text-[#1677ff]" /> */}
              <CardTitle className="text-2xl">
                {t('setting.teamMembers')}
              </CardTitle>

              <section className="flex gap-4 items-center">
                <SearchInput
                  className="bg-bg-input border-border-default w-32"
                  placeholder={t('common.search')}
                  value={searchUser}
                  onChange={(e) => setSearchUser(e.target.value)}
                />
                <Button onClick={showAddingTenantModal}>
                  <UserPlus className=" h-4 w-4" />
                  {t('setting.invite')}
                </Button>
              </section>
            </CardHeader>

            <CardContent className="p-4 pt-0">
              <UserTable searchUser={searchUser}></UserTable>
            </CardContent>
          </Card>
        )}
        {canInvite && <ModuleAccessSettings />}
        <Card className="bg-transparent border-none mt-8">
          <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2 space-y-0 p-4">
            {/* <Users className="mr-2 h-5 w-5 text-[#1677ff]" /> */}
            <CardTitle className="text-2xl w-fit">
              {t('setting.joinedTeams')}
            </CardTitle>
            <SearchInput
              className="bg-bg-input border-border-default w-32"
              value={searchTerm}
              onChange={(e) => setSearchTerm(e.target.value)}
              placeholder={t('common.search')}
            />
          </CardHeader>
          <CardContent className="p-4 pt-0">
            <TenantTable
              disabled={changing}
              searchTerm={searchTerm}
            ></TenantTable>
          </CardContent>
        </Card>

        {tenantId && isOwner && !changing && (
          <DocumentDesignCard key={tenantId} tenantId={tenantId} />
        )}
        {tenantId && !changing && (
          <CompileDefaultsCard
            key={tenantId}
            tenantId={tenantId}
            isOwner={isOwner}
          />
        )}
      </div>

      {creatingTeamModalVisible && (
        <CreatingTeamModal
          visible
          hideModal={hideCreatingTeamModal}
          onOk={handleCreateTeamOk}
          loading={creatingTeam}
        />
      )}
      {canInvite && addingTenantModalVisible && (
        <AddingUserModal
          visible
          hideModal={hideAddingTenantModal}
          onOk={handleAddUserOk}
          loading={inviting}
        ></AddingUserModal>
      )}
    </PageFrame>
  );
};

export default UserSettingTeam;
