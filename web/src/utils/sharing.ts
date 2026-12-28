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

import { PermissionRole } from '@/constants/permission';
import { TenantMembershipStatus } from '@/constants/setting';
import {
  AccessSource,
  GrantPermission,
  GranteeType,
  PublicationScope,
  PublicationStatus,
  SharingResourceKind,
} from '@/interfaces/database/sharing';
import { ITenant } from '@/interfaces/database/user-setting';
import { teamDisplayName } from './team';

export enum PublicationState {
  Private = 'private',
  PendingTeam = 'pendingTeam',
  PendingGlobal = 'pendingGlobal',
  PendingPublic = 'pendingPublic',
  PublishedTeam = 'publishedTeam',
  PublishedGlobal = 'publishedGlobal',
  PublishedPublic = 'publishedPublic',
  Rejected = 'rejected',
}

export type PublicationStatusSource = {
  publication_status?: string | null;
  permission?: string | null;
  legacy_team?: boolean;
};

// Collapses the server statuses (plus the pre-sharing "team" flag) into the
// states the UI distinguishes.
export function resolvePublicationState(
  source: PublicationStatusSource | null | undefined,
): PublicationState {
  switch (source?.publication_status) {
    case PublicationStatus.PendingTeam:
      return PublicationState.PendingTeam;
    case PublicationStatus.PendingGlobal:
      return PublicationState.PendingGlobal;
    case PublicationStatus.PendingPublic:
      return PublicationState.PendingPublic;
    case PublicationStatus.PublishedTeam:
      return PublicationState.PublishedTeam;
    case PublicationStatus.PublishedGlobal:
      return PublicationState.PublishedGlobal;
    case PublicationStatus.PublishedPublic:
      return PublicationState.PublishedPublic;
    case PublicationStatus.Rejected:
      return PublicationState.Rejected;
    case PublicationStatus.Private:
      return PublicationState.Private;
    default:
      break;
  }
  const legacyTeamVisible =
    source?.legacy_team || source?.permission === PermissionRole.Team;
  return legacyTeamVisible
    ? PublicationState.PublishedTeam
    : PublicationState.Private;
}

export const PublicationStateLabelKey: Record<PublicationState, string> = {
  [PublicationState.Private]: 'sharing.status.private',
  [PublicationState.PendingTeam]: 'sharing.status.pendingTeam',
  [PublicationState.PendingGlobal]: 'sharing.status.pendingGlobal',
  [PublicationState.PendingPublic]: 'sharing.status.pendingPublic',
  [PublicationState.PublishedTeam]: 'sharing.status.publishedTeam',
  [PublicationState.PublishedGlobal]: 'sharing.status.publishedGlobal',
  [PublicationState.PublishedPublic]: 'sharing.status.publishedPublic',
  [PublicationState.Rejected]: 'sharing.status.rejected',
};

// Badge tone per state; all three are shadcn badge variants.
export function getPublicationBadgeVariant(
  state: PublicationState,
): 'secondary' | 'success' | 'destructive' {
  switch (state) {
    case PublicationState.PublishedTeam:
    case PublicationState.PublishedGlobal:
    case PublicationState.PublishedPublic:
      return 'success';
    case PublicationState.Rejected:
      return 'destructive';
    default:
      return 'secondary';
  }
}

// While a review or a publication is in force nobody — the creator included —
// may change the resource's content. A publication to the public team is the
// exception once it is approved: its creator goes on maintaining what they
// shared, and everyone else only uses it.
export function isContentFrozen(state: PublicationState): boolean {
  return (
    state === PublicationState.PendingTeam ||
    state === PublicationState.PendingGlobal ||
    state === PublicationState.PendingPublic ||
    state === PublicationState.PublishedTeam ||
    state === PublicationState.PublishedGlobal
  );
}

// While a publication is under review or live, only its creator may withdraw
// it, and nothing else may be asked of it.
export function canWithdrawPublication(state: PublicationState): boolean {
  return isContentFrozen(state) || state === PublicationState.PublishedPublic;
}

export function canApplyPublication(state: PublicationState): boolean {
  return (
    state === PublicationState.Private || state === PublicationState.Rejected
  );
}

const PublicationScopeLabelKey: Record<string, string> = {
  [PublicationScope.Team]: 'sharing.publication.scopeTeam',
  [PublicationScope.Global]: 'sharing.publication.scopeGlobal',
  [PublicationScope.Public]: 'sharing.publication.scopePublic',
};

export function getPublicationScopeLabelKey(scope?: string | null): string {
  return (
    (scope && PublicationScopeLabelKey[scope]) ||
    PublicationScopeLabelKey[PublicationScope.Team]
  );
}

const PublicationScopeTipKey: Record<string, string> = {
  [PublicationScope.Team]: 'sharing.publication.scopeTeamTip',
  [PublicationScope.Global]: 'sharing.publication.scopeGlobalTip',
  [PublicationScope.Public]: 'sharing.publication.scopePublicTip',
};

export function getPublicationScopeTipKey(scope: string): string {
  return (
    PublicationScopeTipKey[scope] ||
    PublicationScopeTipKey[PublicationScope.Team]
  );
}

const AccessSourceExplanationKey: Record<string, string> = {
  [AccessSource.TenantAdmin]: 'sharing.accessSource.tenantAdmin',
  [AccessSource.Grant]: 'sharing.accessSource.grant',
  [AccessSource.Publication]: 'sharing.accessSource.publication',
  [AccessSource.Tenant]: 'sharing.accessSource.tenant',
  [AccessSource.Creator]: 'sharing.accessSource.creator',
  [AccessSource.Shared]: 'sharing.accessSource.shared',
};

// The creator is told nothing ("it is mine" needs no explanation).
export function getAccessExplanationKey(
  source: string | undefined,
): string | undefined {
  if (!source || source === AccessSource.Owner) {
    return undefined;
  }
  return AccessSourceExplanationKey[source] ?? 'sharing.accessSource.other';
}

export function isGrantToOwnTeam(params: {
  granteeType: string;
  granteeId: string;
  tenantId?: string;
}): boolean {
  return (
    params.granteeType === GranteeType.Tenant &&
    !!params.tenantId &&
    params.granteeId === params.tenantId
  );
}

// A resource belongs to a team, and grants work by that team, not by the one
// the caller happens to be working in: its members are offered as grantees,
// while the team itself is reached through team publishing and is no target.
// The public team is reached through a publication its administrator reviews,
// so it is no target of a grant either.
export function teamGrantTargets(
  tenants: ITenant[] | undefined,
  resourceTenantId: string | undefined,
) {
  return (tenants ?? [])
    .filter(
      (tenant) =>
        tenant.tenant_id !== resourceTenantId &&
        tenant.status === TenantMembershipStatus.Joined &&
        !tenant.public,
    )
    .map((tenant) => ({
      value: tenant.tenant_id,
      label: tenant.nickname
        ? `${tenant.nickname} (${tenant.email})`
        : teamDisplayName(tenant),
    }));
}

// The name of the team a resource belongs to, as the caller can recognise it;
// a team the caller is not in is named by its id.
export function owningTeamName(
  resourceTenantId: string | undefined,
  tenants: ITenant[] | undefined,
) {
  if (!resourceTenantId) {
    return '';
  }
  const team = (tenants ?? []).find(
    (tenant) => tenant.tenant_id === resourceTenantId,
  );
  return team ? teamDisplayName(team) : resourceTenantId;
}

// Only the reviewer inbox distinguishes scopes, so an unset scope means "all".
export function normalizeScopeFilter(scope?: string | null) {
  return scope || undefined;
}

const ResourceKindLabelKey: Record<string, string> = {
  [SharingResourceKind.Dataset]: 'sharing.resourceKind.dataset',
  [SharingResourceKind.Canvas]: 'sharing.resourceKind.canvas',
  [SharingResourceKind.Chat]: 'sharing.resourceKind.chat',
  [SharingResourceKind.SearchApp]: 'sharing.resourceKind.search_app',
};

export function getResourceKindLabelKey(kind?: string | null): string {
  return (kind && ResourceKindLabelKey[kind]) || 'sharing.title';
}

export const GrantPermissionLabelKey: Record<string, string> = {
  [GrantPermission.View]: 'sharing.grants.view',
  [GrantPermission.Use]: 'sharing.grants.use',
  [GrantPermission.Edit]: 'sharing.grants.edit',
  [GrantPermission.Collaborate]: 'sharing.grants.collaborate',
};

export function getGrantPermissionLabelKey(permission?: string | null): string {
  return (
    (permission && GrantPermissionLabelKey[permission]) ||
    GrantPermissionLabelKey[GrantPermission.View]
  );
}
