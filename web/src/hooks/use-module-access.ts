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

import {
  UserSettingKeys,
  useFetchTenantInfo,
  useFetchUserInfo,
  useListTenant,
} from '@/hooks/use-user-setting-request';
import {
  IModuleAccessRules,
  ITenantModuleAccess,
} from '@/interfaces/database/sharing';
import sharingService from '@/services/sharing-service';
import {
  AccessModule,
  isModuleAllowed,
  resolveTeamRole,
  TeamRole,
} from '@/utils/module-access';
import { PermissionRefusedEvent } from '@/utils/server-error';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo } from 'react';

export const ModuleAccessKeys = {
  matrix: (tenantId: string) => ['module-access', tenantId] as const,
};

/**
 * Reloads who the caller is and what they may do once the server refused a
 * request, so that the page shows the permissions it now has.
 */
export function usePermissionRefresh() {
  const queryClient = useQueryClient();
  const { data: tenantInfo } = useFetchTenantInfo();
  // An invalidation refetches only what is observed, so the caller's identity
  // is observed here too: a refusal re-reads it wherever this hook is mounted.
  useFetchUserInfo();
  const tenantId = tenantInfo.tenant_id;

  useEffect(() => {
    const refresh = () => {
      queryClient.invalidateQueries({ queryKey: UserSettingKeys.userInfo() });
      // The team of the session is re-read too: a refusal may be the server
      // moving a session out of a team the user is no longer in.
      queryClient.invalidateQueries({
        queryKey: UserSettingKeys.tenantInfo(),
      });
      queryClient.invalidateQueries({
        queryKey: UserSettingKeys.tenants(tenantId),
      });
      queryClient.invalidateQueries({
        queryKey: ModuleAccessKeys.matrix(tenantId ?? ''),
      });
    };
    window.addEventListener(PermissionRefusedEvent, refresh);
    return () => window.removeEventListener(PermissionRefusedEvent, refresh);
  }, [queryClient, tenantId]);
}

export function useModuleAccess() {
  const { data: tenantInfo } = useFetchTenantInfo();
  const tenantId: string | undefined = tenantInfo.tenant_id;
  const { data: tenants } = useListTenant();
  // The tenant list is the only endpoint that carries the caller's role in
  // each team, so the role comes from the entry of the active team.
  const membership = tenants.find((x) => x.tenant_id === tenantId);
  const role = resolveTeamRole(membership?.role);

  const matrixQuery = useQuery<ITenantModuleAccess>({
    queryKey: ModuleAccessKeys.matrix(tenantId ?? ''),
    enabled: !!tenantId,
    staleTime: Infinity,
    // The matrix is never stale on its own, so coming back to the page is
    // when a change made by the owner is picked up.
    refetchOnWindowFocus: 'always',
    queryFn: async () => {
      const { data } = await sharingService.getModuleAccess(tenantId ?? '');
      if (data?.code !== 0) {
        throw new Error(data?.message);
      }
      return data.data;
    },
  });

  // Until both the matrix and the caller's role are known, every module is
  // treated as available: the first paint must not hide entries and then
  // bring them back. A matrix that fails to load fails open the same way —
  // the server still rejects the calls behind the hidden entries.
  const settled =
    !!tenantId &&
    !!membership &&
    (matrixQuery.isSuccess || matrixQuery.isError);
  const rules = matrixQuery.data?.rules;

  const canUse = useCallback(
    (module: AccessModule) => !settled || isModuleAllowed(rules, role, module),
    [role, rules, settled],
  );

  return useMemo(
    () => ({
      tenantId,
      role,
      rules,
      settled,
      isOwner: role === TeamRole.Owner,
      canUse,
    }),
    [canUse, role, rules, settled, tenantId],
  );
}

export const useSaveModuleAccess = () => {
  const queryClient = useQueryClient();
  const { isPending: loading, mutateAsync } = useMutation({
    mutationFn: async (params: {
      tenantId: string;
      rules: IModuleAccessRules;
    }) => {
      const { data } = await sharingService.setModuleAccess(
        params.tenantId,
        params.rules,
      );
      if (data?.code === 0) {
        await queryClient.invalidateQueries({
          queryKey: ModuleAccessKeys.matrix(params.tenantId),
        });
      }
      return data;
    },
  });
  return { saveModuleAccess: mutateAsync, loading };
};
