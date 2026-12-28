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

import { TenantMembershipStatus } from '@/constants/setting';
import { ITenant } from '@/interfaces/database/user-setting';
import { teamDisplayName } from '@/utils/team';

type SwitchableTeam = {
  tenantId: string;
  // The team's name as the team list gives it. Empty for the personal
  // workspace and for the public team, whose names are the interface's to
  // give.
  name: string;
  isPersonal: boolean;
  // The public team is the one the administrator maintains for everyone.
  isPublic: boolean;
  isActive: boolean;
};

type WorkingMemberships = {
  userId?: string;
  activeTenantId?: string;
  tenants: ITenant[];
};

/**
 * The teams a user may work in: the personal workspace, then every team whose
 * invitation they accepted, in the order the server lists them. A pending
 * invitation is no team to work in. The active one is the team the session
 * names, which is the user's own id for the personal workspace.
 */
export function listSwitchableTeams({
  userId,
  activeTenantId,
  tenants,
}: WorkingMemberships): SwitchableTeam[] {
  const joined = (tenants ?? [])
    .filter(
      (tenant) =>
        tenant.status === TenantMembershipStatus.Joined &&
        tenant.tenant_id !== userId,
    )
    .map((tenant) => ({
      tenantId: tenant.tenant_id,
      name: tenant.public ? '' : teamDisplayName(tenant),
      isPersonal: false,
      isPublic: !!tenant.public,
      isActive: tenant.tenant_id === activeTenantId,
    }));

  return [
    {
      tenantId: userId ?? '',
      name: '',
      isPersonal: true,
      isPublic: false,
      isActive: !!userId && activeTenantId === userId,
    },
    ...joined,
  ];
}

/**
 * The team the session works in when it is not the user's own. The personal
 * workspace is the default one and is not announced as a team.
 */
export function findWorkingTeam({
  userId,
  activeTenantId,
  tenants,
}: WorkingMemberships): ITenant | undefined {
  if (!userId || !activeTenantId || activeTenantId === userId) {
    return undefined;
  }
  return (tenants ?? []).find((tenant) => tenant.tenant_id === activeTenantId);
}
