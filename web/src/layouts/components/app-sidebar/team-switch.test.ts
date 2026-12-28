import { TenantMembershipStatus } from '@/constants/setting';
import { ITenant } from '@/interfaces/database/user-setting';
import { findWorkingTeam, listSwitchableTeams } from './team-switch';

const Team = (
  tenantId: string,
  nickname: string,
  status = TenantMembershipStatus.Joined,
): ITenant => ({
  tenant_id: tenantId,
  nickname,
  email: `${tenantId}@example.com`,
  avatar: '',
  role: status === TenantMembershipStatus.Joined ? 'normal' : '',
  status,
  update_date: '',
  delta_seconds: 0,
});

// The team list as the server gives it to "user-1": their own team, the two
// teams they joined, and one they were only invited to.
const Teams = [
  Team('user-1', 'Me'),
  Team('team-a', 'Team A'),
  Team('team-b', 'Team B'),
  Team('team-c', 'Team C', TenantMembershipStatus.Invited),
];

const activeTeamIds = (teams: ReturnType<typeof listSwitchableTeams>) =>
  teams.filter((team) => team.isActive).map((team) => team.tenantId);

describe('listSwitchableTeams', () => {
  it('lists the personal workspace and the joined teams, never an invitation', () => {
    const teams = listSwitchableTeams({
      userId: 'user-1',
      activeTenantId: 'user-1',
      tenants: Teams,
    });

    expect(teams).toEqual([
      {
        tenantId: 'user-1',
        name: '',
        isPersonal: true,
        isPublic: false,
        isActive: true,
      },
      {
        tenantId: 'team-a',
        name: 'Team A',
        isPersonal: false,
        isPublic: false,
        isActive: false,
      },
      {
        tenantId: 'team-b',
        name: 'Team B',
        isPersonal: false,
        isPublic: false,
        isActive: false,
      },
    ]);
  });

  it('leaves the public team to be named by the interface', () => {
    const [, publicTeam] = listSwitchableTeams({
      userId: 'user-1',
      tenants: [{ ...Team('admin-1', 'Admin'), public: true }],
    });

    expect(publicTeam).toMatchObject({
      tenantId: 'admin-1',
      name: '',
      isPersonal: false,
      isPublic: true,
    });
  });

  it('marks the team the session names, and nothing while it is unknown', () => {
    const inTeamB = listSwitchableTeams({
      userId: 'user-1',
      activeTenantId: 'team-b',
      tenants: Teams,
    });
    const beforeItIsKnown = listSwitchableTeams({
      userId: 'user-1',
      tenants: Teams,
    });

    expect(activeTeamIds(inTeamB)).toEqual(['team-b']);
    expect(activeTeamIds(beforeItIsKnown)).toEqual([]);
  });

  it('keeps the personal workspace even when the list does not carry it', () => {
    const teams = listSwitchableTeams({
      userId: 'user-1',
      tenants: [Teams[2]],
    });

    expect(teams).toEqual([
      {
        tenantId: 'user-1',
        name: '',
        isPersonal: true,
        isPublic: false,
        isActive: false,
      },
      {
        tenantId: 'team-b',
        name: 'Team B',
        isPersonal: false,
        isPublic: false,
        isActive: false,
      },
    ]);
  });

  it('names a team without a nickname the way the team list does', () => {
    const [, unnamed] = listSwitchableTeams({
      userId: 'user-1',
      tenants: [Team('team-d', '')],
    });

    expect(unnamed.name).toBe('team-d@example.com');
  });
});

describe('findWorkingTeam', () => {
  it("is the team the session names when it is not the user's own", () => {
    expect(
      findWorkingTeam({
        userId: 'user-1',
        activeTenantId: 'team-a',
        tenants: Teams,
      }),
    ).toMatchObject({ tenant_id: 'team-a' });
  });

  it('is nothing in the personal workspace or before the team is known', () => {
    const personal = { userId: 'user-1', activeTenantId: 'user-1' };
    const beforeItIsKnown = { userId: 'user-1' };
    const signedOut = { activeTenantId: 'team-a' };

    expect(findWorkingTeam({ ...personal, tenants: Teams })).toBeUndefined();
    expect(
      findWorkingTeam({ ...beforeItIsKnown, tenants: Teams }),
    ).toBeUndefined();
    expect(findWorkingTeam({ ...signedOut, tenants: Teams })).toBeUndefined();
  });

  it('names no team the user is no longer a member of', () => {
    expect(
      findWorkingTeam({
        userId: 'user-1',
        activeTenantId: 'team-gone',
        tenants: Teams,
      }),
    ).toBeUndefined();
  });
});
