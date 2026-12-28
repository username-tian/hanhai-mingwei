import { Routes } from '@/routes';
import { AccessModule } from '@/utils/module-access';
import {
  forgetBuiltinCanvasIds,
  getActiveIntegrationKey,
  getActiveNavItemKey,
  getActivePageTab,
  isIntegrationChildAvailable,
  isNavItemAvailable,
  matchesPath,
  NavItemKey,
  NavItems,
  rememberBuiltinAppCanvasId,
  rememberBuiltinAppCanvasIds,
  rememberBuiltinHomeCanvasId,
  subscribeBuiltinCanvasIds,
} from './navigation';

describe('matchesPath', () => {
  it('matches exact paths and path-segment boundaries', () => {
    expect(matchesPath('/datasets', '/datasets')).toBe(true);
    expect(matchesPath('/dataset/files/1', '/dataset')).toBe(true);
    expect(matchesPath('/chat/abc', '/chat')).toBe(true);
  });

  it('does not match loose substrings', () => {
    expect(matchesPath('/user-setting/chat-channel', '/chat')).toBe(false);
    expect(matchesPath('/searches', '/search')).toBe(false);
    expect(matchesPath('/datasets-extra', '/datasets')).toBe(false);
  });
});

describe('getActiveNavItemKey', () => {
  it('matches home only on the exact root path', () => {
    expect(getActiveNavItemKey('/')).toBe(NavItemKey.Home);
    expect(getActiveNavItemKey('/datasets')).not.toBe(NavItemKey.Home);
  });

  it.each([
    ['/datasets', NavItemKey.Context],
    ['/dataset/files/1', NavItemKey.Context],
    ['/dataset/retrieval/1', NavItemKey.Context],
    ['/memories', NavItemKey.Context],
    ['/memory/memory-message/1', NavItemKey.Context],
    ['/chats', NavItemKey.Application],
    ['/chat/1', NavItemKey.Application],
    ['/searches', NavItemKey.Application],
    ['/search/1', NavItemKey.Application],
    ['/agents', NavItemKey.Studio],
    ['/agent-templates', NavItemKey.Studio],
    ['/agent/1', NavItemKey.Studio],
    ['/pipeline/1', NavItemKey.Studio],
    ['/agent-log-page/1', NavItemKey.Studio],
    ['/compilation-templates/edit-next', NavItemKey.Studio],
    ['/compilation-templates/edit-next/1', NavItemKey.Studio],
    ['/files', NavItemKey.Library],
    ['/files/skills', NavItemKey.Library],
    ['/team', NavItemKey.Team],
  ])('maps %s to %s', (pathname, expected) => {
    expect(getActiveNavItemKey(pathname)).toBe(expected);
  });

  it('maps the assistant entry page to the assistant item', () => {
    expect(getActiveNavItemKey(Routes.Assistant)).toBe(NavItemKey.Assistant);
  });

  it('highlights the assistant only on its own canvas explore page', () => {
    rememberBuiltinHomeCanvasId('c1');
    try {
      expect(
        getActiveNavItemKey(Routes.AgentExplore.replace(':id', 'c1')),
      ).toBe(NavItemKey.Assistant);
      expect(
        getActiveNavItemKey(Routes.AgentExplore.replace(':id', 'c2')),
      ).toBe(NavItemKey.Studio);
      expect(getActiveNavItemKey(`${Routes.Agent}/c1`)).toBe(NavItemKey.Studio);
    } finally {
      localStorage.removeItem('builtin-home-canvas-id');
    }
  });

  // The apps have no entry of their own, so their list page belongs to no item.
  it('activates nothing on the apps entry page', () => {
    expect(NavItems.some((item) => item.key === NavItemKey.Apps)).toBe(false);
    expect(getActiveNavItemKey(Routes.Apps)).toBeUndefined();
  });

  it('tells an app canvas apart from the assistant and the studio', () => {
    rememberBuiltinHomeCanvasId('home-1');
    rememberBuiltinAppCanvasIds(['app-1', 'app-2']);
    try {
      const explore = (canvasId: string) =>
        Routes.AgentExplore.replace(':id', canvasId);
      expect(getActiveNavItemKey(explore('app-2'))).toBe(NavItemKey.Apps);
      expect(getActiveNavItemKey(explore('home-1'))).toBe(NavItemKey.Assistant);
      expect(getActiveNavItemKey(explore('own-1'))).toBe(NavItemKey.Studio);
    } finally {
      localStorage.removeItem('builtin-app-canvas-ids');
      localStorage.removeItem('builtin-home-canvas-id');
    }
  });

  // An app opened through an old link was never listed in this browser.
  it('remembers an app canvas on its own, and only once', () => {
    localStorage.removeItem('builtin-app-canvas-ids');
    rememberBuiltinAppCanvasId('app-1');
    rememberBuiltinAppCanvasId('app-1');
    try {
      expect(
        JSON.parse(localStorage.getItem('builtin-app-canvas-ids') ?? '[]'),
      ).toEqual(['app-1']);
      expect(
        getActiveNavItemKey(Routes.AgentExplore.replace(':id', 'app-1')),
      ).toBe(NavItemKey.Apps);
    } finally {
      localStorage.removeItem('builtin-app-canvas-ids');
    }
  });

  it('forgets the built-in canvases of a team and tells what reads them', () => {
    rememberBuiltinHomeCanvasId('home-1');
    rememberBuiltinAppCanvasIds(['app-1']);
    const explore = (canvasId: string) =>
      Routes.AgentExplore.replace(':id', canvasId);
    const notified = jest.fn();
    const unsubscribe = subscribeBuiltinCanvasIds(notified);
    try {
      expect(getActiveNavItemKey(explore('app-1'))).toBe(NavItemKey.Apps);

      forgetBuiltinCanvasIds();

      expect(notified).toHaveBeenCalledTimes(1);
      expect(localStorage.getItem('builtin-home-canvas-id')).toBeNull();
      expect(localStorage.getItem('builtin-app-canvas-ids')).toBeNull();
      expect(getActiveNavItemKey(explore('app-1'))).toBe(NavItemKey.Studio);
      expect(getActiveNavItemKey(explore('home-1'))).toBe(NavItemKey.Studio);
    } finally {
      unsubscribe();
    }
  });

  it('leaves integrations children to the integrations group', () => {
    expect(getActiveNavItemKey('/integrations/model')).toBeUndefined();
    expect(getActiveNavItemKey('/integrations/mcp')).toBeUndefined();
  });

  it('activates nothing for profile and api settings', () => {
    expect(getActiveNavItemKey('/user-setting/profile')).toBeUndefined();
    expect(getActiveNavItemKey('/user-setting/api')).toBeUndefined();
  });
});

describe('getActiveIntegrationKey', () => {
  it.each([
    [`${Routes.Integrations}${Routes.Model}`, 'model'],
    [`${Routes.Integrations}${Routes.DataSource}`, 'data-source'],
    [
      `${Routes.Integrations}${Routes.DataSource}${Routes.DataSourceDetailPage}`,
      'data-source',
    ],
    [`${Routes.Integrations}${Routes.ChatChannel}`, 'chat-channel'],
    [`${Routes.Integrations}${Routes.Mcp}`, 'mcp'],
  ])('maps %s to %s', (pathname, expected) => {
    expect(getActiveIntegrationKey(pathname)).toBe(expected);
  });

  it('does not match non-integration routes', () => {
    expect(getActiveIntegrationKey('/team')).toBeUndefined();
    expect(getActiveIntegrationKey('/user-setting/profile')).toBeUndefined();
  });
});

describe('getActivePageTab', () => {
  it('returns the context group with the active tab', () => {
    expect(getActivePageTab('/datasets')).toEqual({
      group: expect.objectContaining({ key: NavItemKey.Context }),
      activePath: '/datasets',
    });
    expect(getActivePageTab('/memories')?.activePath).toBe('/memories');
  });

  it('returns the application group with the active tab', () => {
    expect(getActivePageTab('/chats')?.activePath).toBe('/chats');
    expect(getActivePageTab('/searches')?.activePath).toBe('/searches');
  });

  it('returns no group for pages outside tab groups', () => {
    expect(getActivePageTab('/agents')).toBeUndefined();
    expect(getActivePageTab('/dataset/files/1')).toBeUndefined();
    expect(getActivePageTab('/chat/1')).toBeUndefined();
    expect(getActivePageTab('/')).toBeUndefined();
  });
});

describe('module access in the sidebar', () => {
  const canUseExcept =
    (...denied: AccessModule[]) =>
    (module: AccessModule) =>
      !denied.includes(module);

  it('keeps every entry while nothing is denied, matching the first paint', () => {
    Object.values(NavItemKey).forEach((key) => {
      expect(isNavItemAvailable(key, () => true)).toBe(true);
    });
  });

  it('hides an entry once every module it leads to is denied', () => {
    expect(
      isNavItemAvailable(NavItemKey.Library, canUseExcept(AccessModule.File)),
    ).toBe(false);
  });

  it('always shows the assistant and studio entries', () => {
    expect(isNavItemAvailable(NavItemKey.Assistant, () => false)).toBe(true);
    expect(isNavItemAvailable(NavItemKey.Studio, () => false)).toBe(true);
  });

  it('keeps a group entry while one of its modules is still available', () => {
    expect(
      isNavItemAvailable(
        NavItemKey.Context,
        canUseExcept(AccessModule.Dataset),
      ),
    ).toBe(true);
    expect(
      isNavItemAvailable(
        NavItemKey.Context,
        canUseExcept(AccessModule.Dataset, AccessModule.Memory),
      ),
    ).toBe(false);
    expect(
      isNavItemAvailable(
        NavItemKey.Application,
        canUseExcept(AccessModule.Chat, AccessModule.Search),
      ),
    ).toBe(false);
  });

  it('never hides entries that belong to no module', () => {
    expect(isNavItemAvailable(NavItemKey.Home, () => false)).toBe(true);
    expect(isNavItemAvailable(NavItemKey.Team, () => false)).toBe(true);
  });

  it('hides the model integration entry with the model module', () => {
    expect(
      isIntegrationChildAvailable('model', canUseExcept(AccessModule.Model)),
    ).toBe(false);
    expect(isIntegrationChildAvailable('data-source', () => false)).toBe(true);
  });
});
