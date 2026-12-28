import { TenantMembershipStatus } from '@/constants/setting';
import { PublicationScope } from '@/interfaces/database/sharing';
import { ITenant } from '@/interfaces/database/user-setting';
import {
  canApplyPublication,
  canWithdrawPublication,
  getAccessExplanationKey,
  getGrantPermissionLabelKey,
  getPublicationBadgeVariant,
  getPublicationScopeLabelKey,
  getPublicationScopeTipKey,
  getResourceKindLabelKey,
  isContentFrozen,
  isGrantToOwnTeam,
  owningTeamName,
  PublicationState,
  resolvePublicationState,
  teamGrantTargets,
} from './sharing';

const Team = (
  tenantId: string,
  nickname: string,
  status = TenantMembershipStatus.Joined,
): ITenant => ({
  tenant_id: tenantId,
  nickname,
  email: `${tenantId}@example.com`,
  avatar: '',
  role: 'normal',
  status,
  update_date: '',
  delta_seconds: 0,
});

describe('resolvePublicationState', () => {
  it.each([
    ['pending_team', PublicationState.PendingTeam],
    ['pending_global', PublicationState.PendingGlobal],
    ['pending_public', PublicationState.PendingPublic],
    ['published_team', PublicationState.PublishedTeam],
    ['published_global', PublicationState.PublishedGlobal],
    ['published_public', PublicationState.PublishedPublic],
    ['rejected', PublicationState.Rejected],
    ['private', PublicationState.Private],
  ])('maps the server status %s', (status, expected) => {
    expect(resolvePublicationState({ publication_status: status })).toBe(
      expected,
    );
  });

  it('treats a pre-sharing "team" resource as published to the team', () => {
    expect(
      resolvePublicationState({ permission: 'team', publication_status: '' }),
    ).toBe(PublicationState.PublishedTeam);
    expect(resolvePublicationState({ legacy_team: true })).toBe(
      PublicationState.PublishedTeam,
    );
  });

  it('defaults to private when nothing says otherwise', () => {
    expect(resolvePublicationState(undefined)).toBe(PublicationState.Private);
    expect(resolvePublicationState({ permission: 'me' })).toBe(
      PublicationState.Private,
    );
  });
});

describe('publication state predicates', () => {
  it('freezes content while under review or published', () => {
    expect(isContentFrozen(PublicationState.PendingTeam)).toBe(true);
    expect(isContentFrozen(PublicationState.PendingGlobal)).toBe(true);
    expect(isContentFrozen(PublicationState.PendingPublic)).toBe(true);
    expect(isContentFrozen(PublicationState.PublishedTeam)).toBe(true);
    expect(isContentFrozen(PublicationState.PublishedGlobal)).toBe(true);
    expect(isContentFrozen(PublicationState.Private)).toBe(false);
    expect(isContentFrozen(PublicationState.Rejected)).toBe(false);
  });

  it('leaves the content to the creator once it is published to the public team', () => {
    expect(isContentFrozen(PublicationState.PublishedPublic)).toBe(false);
  });

  it('lets the creator withdraw while under review or published', () => {
    expect(canWithdrawPublication(PublicationState.PendingPublic)).toBe(true);
    expect(canWithdrawPublication(PublicationState.PublishedTeam)).toBe(true);
    expect(canWithdrawPublication(PublicationState.PublishedPublic)).toBe(
      true,
    );
    expect(canWithdrawPublication(PublicationState.Private)).toBe(false);
    expect(canWithdrawPublication(PublicationState.Rejected)).toBe(false);
  });

  it('names each audience and its rule, and falls back to the team', () => {
    expect(getPublicationScopeLabelKey(PublicationScope.Public)).toBe(
      'sharing.publication.scopePublic',
    );
    expect(getPublicationScopeLabelKey(PublicationScope.Global)).toBe(
      'sharing.publication.scopeGlobal',
    );
    expect(getPublicationScopeLabelKey(undefined)).toBe(
      'sharing.publication.scopeTeam',
    );
    expect(getPublicationScopeTipKey(PublicationScope.Public)).toBe(
      'sharing.publication.scopePublicTip',
    );
    expect(getPublicationScopeTipKey('unknown')).toBe(
      'sharing.publication.scopeTeamTip',
    );
  });

  it('allows a request only from private or rejected', () => {
    expect(canApplyPublication(PublicationState.Private)).toBe(true);
    expect(canApplyPublication(PublicationState.Rejected)).toBe(true);
    expect(canApplyPublication(PublicationState.PendingTeam)).toBe(false);
    expect(canApplyPublication(PublicationState.PublishedTeam)).toBe(false);
  });

  it('colors rejected as destructive and published as success', () => {
    expect(getPublicationBadgeVariant(PublicationState.Rejected)).toBe(
      'destructive',
    );
    expect(getPublicationBadgeVariant(PublicationState.PublishedGlobal)).toBe(
      'success',
    );
    expect(getPublicationBadgeVariant(PublicationState.PendingTeam)).toBe(
      'secondary',
    );
    expect(getPublicationBadgeVariant(PublicationState.PublishedPublic)).toBe(
      'success',
    );
    expect(getPublicationBadgeVariant(PublicationState.PendingPublic)).toBe(
      'secondary',
    );
  });
});

describe('getAccessExplanationKey', () => {
  it('explains every non-owner source', () => {
    expect(getAccessExplanationKey('tenant_admin')).toBe(
      'sharing.accessSource.tenantAdmin',
    );
    expect(getAccessExplanationKey('grant')).toBe('sharing.accessSource.grant');
    expect(getAccessExplanationKey('publication')).toBe(
      'sharing.accessSource.publication',
    );
    expect(getAccessExplanationKey('tenant')).toBe(
      'sharing.accessSource.tenant',
    );
  });

  it('says nothing to the creator and falls back for unknown sources', () => {
    expect(getAccessExplanationKey('owner')).toBeUndefined();
    expect(getAccessExplanationKey(undefined)).toBeUndefined();
    expect(getAccessExplanationKey('something-new')).toBe(
      'sharing.accessSource.other',
    );
  });
});

describe('label lookups', () => {
  it('maps every shareable resource kind and falls back for others', () => {
    expect(getResourceKindLabelKey('dataset')).toBe(
      'sharing.resourceKind.dataset',
    );
    expect(getResourceKindLabelKey('search_app')).toBe(
      'sharing.resourceKind.search_app',
    );
    expect(getResourceKindLabelKey('document')).toBe('sharing.title');
  });

  it('maps grant levels and falls back to the lowest one', () => {
    expect(getGrantPermissionLabelKey('edit')).toBe('sharing.grants.edit');
    expect(getGrantPermissionLabelKey('use')).toBe('sharing.grants.use');
    expect(getGrantPermissionLabelKey('view')).toBe('sharing.grants.view');
    expect(getGrantPermissionLabelKey('owner')).toBe('sharing.grants.view');
  });
});

describe('isGrantToOwnTeam', () => {
  it('rejects a team grant to the active team only', () => {
    expect(
      isGrantToOwnTeam({
        granteeType: 'tenant',
        granteeId: 't1',
        tenantId: 't1',
      }),
    ).toBe(true);
    expect(
      isGrantToOwnTeam({
        granteeType: 'tenant',
        granteeId: 't2',
        tenantId: 't1',
      }),
    ).toBe(false);
    expect(
      isGrantToOwnTeam({
        granteeType: 'user',
        granteeId: 't1',
        tenantId: 't1',
      }),
    ).toBe(false);
    expect(isGrantToOwnTeam({ granteeType: 'tenant', granteeId: 't1' })).toBe(
      false,
    );
  });
});

describe('teamGrantTargets', () => {
  it('offers the joined teams other than the one the resource belongs to', () => {
    const tenants = [
      Team('team-a', 'Team A'),
      Team('team-b', 'Team B'),
      Team('team-c', 'Team C', TenantMembershipStatus.Invited),
      Team('team-d', 'Team D', TenantMembershipStatus.Left),
    ];

    expect(teamGrantTargets(tenants, 'team-a')).toEqual([
      { value: 'team-b', label: 'Team B (team-b@example.com)' },
    ]);
  });

  it('names a team without a nickname by its email', () => {
    expect(teamGrantTargets([Team('team-b', '')], 'team-a')).toEqual([
      { value: 'team-b', label: 'team-b@example.com' },
    ]);
  });

  it('offers nothing without a list', () => {
    expect(teamGrantTargets(undefined, 'team-a')).toEqual([]);
  });

  it('never offers the public team: it is reached by a reviewed publication', () => {
    const publicTeam = { ...Team('team-public', 'Admin'), public: true };
    expect(
      teamGrantTargets([publicTeam, Team('team-b', 'Team B')], 'team-a'),
    ).toEqual([{ value: 'team-b', label: 'Team B (team-b@example.com)' }]);
  });
});

describe('owningTeamName', () => {
  it('names the owning team the way the team list does', () => {
    expect(owningTeamName('team-a', [Team('team-a', 'Team A')])).toBe(
      'Team A',
    );
    expect(owningTeamName('team-a', [Team('team-a', '')])).toBe(
      'team-a@example.com',
    );
  });

  it('names a team the caller is not in by its id', () => {
    expect(owningTeamName('team-far', [Team('team-a', 'Team A')])).toBe(
      'team-far',
    );
    expect(owningTeamName('team-far', undefined)).toBe('team-far');
  });

  it('is empty while the review names no team', () => {
    expect(owningTeamName(undefined, [Team('team-a', 'Team A')])).toBe('');
  });
});
