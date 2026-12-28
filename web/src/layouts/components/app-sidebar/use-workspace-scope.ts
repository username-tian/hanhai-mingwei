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

import { Authorization } from '@/constants/authorization';
import { useFetchTenantInfo } from '@/hooks/use-user-setting-request';
import { switchTenant } from '@/services/user-service';
import { default as storage } from '@/utils/authorization-util';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef } from 'react';
import { leaveWorkspace } from './leave-workspace';

export const useSwitchTeam = () => {
  const queryClient = useQueryClient();
  const {
    isPending: loading,
    mutateAsync,
  } = useMutation({
    mutationKey: ['switchTeam'],
    // Resolves to whether the switch took effect, so that what did not can be
    // tried again: true once the session the server answered with is stored
    // and the workspace is being left.
    mutationFn: async (tenantId: string) => {
      const { data: res = {}, response } = await switchTenant(tenantId);
      const authorization = response?.headers?.get(Authorization);
      // The team is switched by the session the server answers with. Without
      // one the switch did not happen, and nothing is changed here.
      if (res.code !== 0 || !authorization) {
        return false;
      }
      storage.setAuthorization(authorization);
      await queryClient.cancelQueries();
      queryClient.clear();
      leaveWorkspace();
      return true;
    },
  });

  return { switchTeam: mutateAsync, loading };
};

/**
 * The team of a session changes in a tab only by a switch, and a switch starts
 * the application over. A change seen without one comes from the server: the
 * user left or was removed from the team. What that team cached is then not
 * for them any more, so the tab starts over rather than keep showing it.
 */
export function useActiveTeamGuard() {
  const { data: tenantInfo } = useFetchTenantInfo();
  const activeTenantId: string | undefined = tenantInfo?.tenant_id;
  const firstSeenTeam = useRef<string | undefined>(undefined);

  useEffect(() => {
    if (!activeTenantId) {
      return;
    }
    if (firstSeenTeam.current === undefined) {
      firstSeenTeam.current = activeTenantId;
      return;
    }
    if (firstSeenTeam.current !== activeTenantId) {
      leaveWorkspace();
    }
  }, [activeTenantId]);
}

/**
 * The stored session is shared by every tab of this application. Another tab
 * switching team or signing in again changes it under this tab's pages, which
 * would then send the new session with the old workspace still on screen: the
 * tab leaves its workspace the same way.
 */
export function useSessionScopeSync() {
  useEffect(() => {
    const handleStorage = (event: StorageEvent) => {
      if (event.key === Authorization && event.newValue) {
        leaveWorkspace();
      }
    };
    window.addEventListener('storage', handleStorage);
    return () => window.removeEventListener('storage', handleStorage);
  }, []);
}
