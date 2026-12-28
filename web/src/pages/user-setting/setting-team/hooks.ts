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

import { useSetModalState, useShowDeleteConfirm } from '@/hooks/common-hooks';
import {
  useAddTenantUser,
  useAgreeTenant,
  useCreateTenant,
  useDeleteTenantUser,
  useFetchUserInfo,
} from '@/hooks/use-user-setting-request';
import { useSwitchTeam } from '@/layouts/components/app-sidebar/use-workspace-scope';
import { useCallback, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

export const useAddUser = () => {
  const { addTenantUser, loading: inviting } = useAddTenantUser();
  const {
    visible: addingTenantModalVisible,
    hideModal: hideAddingTenantModal,
    showModal: showAddingTenantModal,
  } = useSetModalState();
  // The Enter key can send the form again while the first sending is open.
  const sendingRef = useRef(false);

  const handleAddUserOk = useCallback(
    async (email: string) => {
      if (sendingRef.current) {
        return;
      }
      sendingRef.current = true;
      try {
        const code = await addTenantUser(email);
        if (code === 0) {
          hideAddingTenantModal();
        }
      } finally {
        sendingRef.current = false;
      }
    },
    [addTenantUser, hideAddingTenantModal],
  );

  return {
    addingTenantModalVisible,
    hideAddingTenantModal,
    showAddingTenantModal,
    handleAddUserOk,
    inviting,
  };
};

// A team that was made but not switched into yet.
export type UnswitchedTeam = { tenantId: string; name: string };

// Makes a team of the caller's own and switches into it at once, the way the
// account menu switches: the session the server answers with is taken, and the
// application starts over in the new team, where the team page, its members
// and the inviting follow the new session. A switch that did not happen stays
// with the team it was for, so that the switch alone can be tried again: the
// team is made once.
export const useCreateTeam = () => {
  const { createTenant, loading: creatingTeam } = useCreateTenant();
  const { switchTeam, loading: switchingTeam } = useSwitchTeam();
  const {
    visible: creatingTeamModalVisible,
    hideModal: hideCreatingTeamModal,
    showModal: showCreatingTeamModal,
  } = useSetModalState();
  const [unswitchedTeam, setUnswitchedTeam] = useState<UnswitchedTeam | null>(
    null,
  );
  // The Enter key can send the form again while the first making is open.
  const makingRef = useRef(false);

  const switchIntoTeam = useCallback(
    async (team: UnswitchedTeam) => {
      let switched = false;
      try {
        switched = await switchTeam(team.tenantId);
      } catch {
        // Not answered: nothing was changed, and it can be tried again.
      }
      setUnswitchedTeam(switched ? null : team);
    },
    [switchTeam],
  );

  const handleCreateTeamOk = useCallback(
    async (name: string) => {
      if (makingRef.current) {
        return;
      }
      makingRef.current = true;
      try {
        const made = await createTenant(name);
        // Refused by the server: nothing was made, and the form stays for the
        // name to be corrected.
        if (!made.made && made.answered) {
          return;
        }
        // Made, or made perhaps without the answer coming back: the form closes
        // so that it is not sent a second time.
        hideCreatingTeamModal();
        if (made.made) {
          await switchIntoTeam({ tenantId: made.team.tenant_id, name });
        }
      } finally {
        makingRef.current = false;
      }
    },
    [createTenant, hideCreatingTeamModal, switchIntoTeam],
  );

  const retrySwitchTeam = useCallback(() => {
    if (unswitchedTeam) {
      switchIntoTeam(unswitchedTeam);
    }
  }, [switchIntoTeam, unswitchedTeam]);

  return {
    creatingTeamModalVisible,
    hideCreatingTeamModal,
    showCreatingTeamModal,
    handleCreateTeamOk,
    creatingTeam,
    switchingTeam,
    unswitchedTeam,
    retrySwitchTeam,
  };
};

export const useHandleDeleteUser = () => {
  const { deleteTenantUser, loading } = useDeleteTenantUser();
  const showDeleteConfirm = useShowDeleteConfirm();
  const { t } = useTranslation();

  const handleDeleteTenantUser = (userId: string) => () => {
    showDeleteConfirm({
      title: t('setting.sureDelete'),
      onOk: async () => {
        deleteTenantUser({ userId });

        return;
      },
    });
  };

  return { handleDeleteTenantUser, deleteTenantUser, loading };
};

export const useHandleAgreeTenant = () => {
  const { agreeTenant } = useAgreeTenant();
  const { deleteTenantUser } = useDeleteTenantUser();
  const { data: user } = useFetchUserInfo();

  const handleAgree = (tenantId: string, isAgree: boolean) => () => {
    if (isAgree) {
      agreeTenant(tenantId);
    } else {
      deleteTenantUser({ tenantId, userId: user.id });
    }
  };

  return { handleAgree };
};

export const useHandleQuitUser = () => {
  const { deleteTenantUser, loading } = useDeleteTenantUser();
  const showDeleteConfirm = useShowDeleteConfirm();
  const { t } = useTranslation();

  const handleQuitTenantUser = (userId: string, tenantId: string) => () => {
    showDeleteConfirm({
      title: t('setting.sureQuit'),
      onOk: async () => {
        deleteTenantUser({ userId, tenantId });
      },
    });
  };

  return { handleQuitTenantUser, loading };
};
