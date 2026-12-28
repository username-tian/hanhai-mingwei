import {
  AccessModule,
  AccessModules,
  buildModuleMatrix,
  getModuleForPath,
  isModuleAllowed,
  matrixToRules,
  resolveTeamRole,
  TeamAccessRole,
  TeamRole,
} from './module-access';

describe('resolveTeamRole', () => {
  it('keeps owner and admin, and treats everything else as a member', () => {
    expect(resolveTeamRole('owner')).toBe(TeamRole.Owner);
    expect(resolveTeamRole('admin')).toBe(TeamRole.Admin);
    expect(resolveTeamRole('normal')).toBe(TeamRole.Normal);
    expect(resolveTeamRole('invite')).toBe(TeamRole.Normal);
    expect(resolveTeamRole(undefined)).toBe(TeamRole.Normal);
  });
});

describe('isModuleAllowed', () => {
  const rules = {
    [AccessModule.Dataset]: ['admin'],
    [AccessModule.Model]: [],
  };

  it('always lets the owner through', () => {
    AccessModules.forEach((module) => {
      expect(isModuleAllowed({ [module]: [] }, 'owner', module)).toBe(true);
    });
  });

  it('follows the stored roles for admins and members', () => {
    expect(isModuleAllowed(rules, 'admin', AccessModule.Dataset)).toBe(true);
    expect(isModuleAllowed(rules, 'normal', AccessModule.Dataset)).toBe(false);
  });

  it('treats an unknown role as a member', () => {
    expect(isModuleAllowed(rules, 'invite', AccessModule.Dataset)).toBe(false);
  });

  it('leaves modules without a rule, or with an empty rule, open', () => {
    expect(isModuleAllowed(rules, 'normal', AccessModule.Chat)).toBe(true);
    expect(isModuleAllowed(rules, 'normal', AccessModule.Model)).toBe(true);
    expect(isModuleAllowed(undefined, 'normal', AccessModule.Dataset)).toBe(
      true,
    );
  });

  it('ignores a stored agent rule left over from before agent gating existed', () => {
    const stale = { agent: ['admin'], dataset: ['admin'] };
    expect(isModuleAllowed(stale, 'normal', AccessModule.Dataset)).toBe(false);
    expect(isModuleAllowed(stale, 'normal', AccessModule.Chat)).toBe(true);
  });
});

describe('module matrix round trip', () => {
  it('reads open modules as fully checked', () => {
    expect(buildModuleMatrix(undefined)[AccessModule.Chat]).toEqual({
      [TeamAccessRole.Admin]: true,
      [TeamAccessRole.Normal]: true,
    });
  });

  it('reads a restricted module column by column', () => {
    expect(
      buildModuleMatrix({ dataset: ['owner', 'admin'] })[AccessModule.Dataset],
    ).toEqual({
      [TeamAccessRole.Admin]: true,
      [TeamAccessRole.Normal]: false,
    });
  });

  it('writes only the modules that restrict someone, without the owner', () => {
    const matrix = buildModuleMatrix({ dataset: ['admin'], chat: ['admin'] });
    matrix.chat[TeamAccessRole.Normal] = true;

    expect(matrixToRules(matrix)).toEqual({ dataset: ['admin'] });
  });

  it('writes an empty role list when a module is switched off for both', () => {
    const matrix = buildModuleMatrix(undefined);
    matrix.memory[TeamAccessRole.Admin] = false;
    matrix.memory[TeamAccessRole.Normal] = false;

    expect(matrixToRules(matrix)).toEqual({ memory: [] });
  });

  it('never reads or writes an agent entry', () => {
    expect(AccessModules).not.toContain('agent');

    const matrix = buildModuleMatrix({ agent: ['admin'] });
    expect(matrixToRules(matrix)).toEqual({});
  });
});

describe('getModuleForPath', () => {
  it.each([
    ['/datasets', AccessModule.Dataset],
    ['/dataset/files/1', AccessModule.Dataset],
    ['/memories', AccessModule.Memory],
    ['/memory/memory-setting/1', AccessModule.Memory],
    ['/chats', AccessModule.Chat],
    ['/chat/1', AccessModule.Chat],
    ['/searches', AccessModule.Search],
    ['/search/1', AccessModule.Search],
    ['/files', AccessModule.File],
    ['/files/skills', AccessModule.File],
    ['/integrations/model', AccessModule.Model],
  ])('maps %s to its module', (pathname, module) => {
    expect(getModuleForPath(pathname)).toBe(module);
  });

  it.each([
    ['/agent-templates'],
    ['/agent-log-page/1'],
    ['/agent-list/1'],
    ['/agents'],
    ['/agent/1/setting'],
    ['/assistant'],
    ['/pipeline/1'],
    ['/dataflow-result'],
  ])('leaves the agent pages %s ungated', (pathname) => {
    expect(getModuleForPath(pathname)).toBeUndefined();
  });

  it.each(['/', '/team', '/approvals', '/user-setting/profile'])(
    'leaves %s ungated',
    (pathname) => {
      expect(getModuleForPath(pathname)).toBeUndefined();
    },
  );
});
