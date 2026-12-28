import { Routes } from '@/routes';
import { AccessModule } from '@/utils/module-access';
import {
  LucideBotMessageSquare,
  LucideHome,
  LucideLayoutGrid,
  LucideLibraryBig,
  LucidePlug,
  LucideServer,
  LucideSparkles,
  LucideUserGroup,
} from 'lucide-react';
import { useMemo, useSyncExternalStore, type ComponentType } from 'react';
import { useLocation } from 'react-router';
import { ContextIcon, McpIcon, ModelIcon } from './nav-icons';

// Match on path-segment boundaries, not a loose substring, so e.g.
// "/user-setting/chat-channel" does not match the "/chat" prefix.
export function matchesPath(pathname: string, candidate: string) {
  return pathname === candidate || pathname.startsWith(`${candidate}/`);
}

// The built-in canvases (the home assistant and the apps) run on agent
// canvases, so the sidebar and the chat can only tell them apart from any
// other canvas by their ids, which are remembered here once known.
const BuiltinHomeCanvasIdStorageKey = 'builtin-home-canvas-id';
const BuiltinAppCanvasIdsStorageKey = 'builtin-app-canvas-ids';
const builtinCanvasIdListeners = new Set<() => void>();

function rememberInStorage(key: string, value: string) {
  if (localStorage.getItem(key) === value) {
    return;
  }
  localStorage.setItem(key, value);
  builtinCanvasIdListeners.forEach((notify) => notify());
}

export function rememberBuiltinHomeCanvasId(canvasId: string) {
  rememberInStorage(BuiltinHomeCanvasIdStorageKey, canvasId);
}

export function rememberBuiltinAppCanvasIds(canvasIds: string[]) {
  rememberInStorage(BuiltinAppCanvasIdsStorageKey, JSON.stringify(canvasIds));
}

export function rememberBuiltinAppCanvasId(canvasId: string) {
  const known = parseBuiltinAppCanvasIds(getBuiltinAppCanvasIdsSnapshot());
  if (known.includes(canvasId)) {
    return;
  }
  rememberInStorage(
    BuiltinAppCanvasIdsStorageKey,
    JSON.stringify([...known, canvasId]),
  );
}

// The built-in canvases are one set per team. Leaving a team forgets them, so
// no entry of the next team is matched against the previous team's canvases.
export function forgetBuiltinCanvasIds() {
  localStorage.removeItem(BuiltinHomeCanvasIdStorageKey);
  localStorage.removeItem(BuiltinAppCanvasIdsStorageKey);
  builtinCanvasIdListeners.forEach((notify) => notify());
}

export function subscribeBuiltinCanvasIds(listener: () => void) {
  builtinCanvasIdListeners.add(listener);
  return () => {
    builtinCanvasIdListeners.delete(listener);
  };
}

export function getBuiltinHomeCanvasIdSnapshot() {
  return localStorage.getItem(BuiltinHomeCanvasIdStorageKey);
}

export function getBuiltinAppCanvasIdsSnapshot() {
  return localStorage.getItem(BuiltinAppCanvasIdsStorageKey);
}

export function parseBuiltinAppCanvasIds(stored: string | null): string[] {
  try {
    const ids: unknown = JSON.parse(stored ?? '[]');
    return Array.isArray(ids)
      ? ids.filter((id): id is string => typeof id === 'string')
      : [];
  } catch {
    return [];
  }
}

// The apps have no entry of their own. Their key still names their canvases,
// so one of them is taken for neither the assistant nor the studio.
export enum NavItemKey {
  Assistant = 'assistant',
  Apps = 'apps',
  Home = 'home',
  Context = 'context',
  Application = 'application',
  Studio = 'studio',
  Library = 'library',
  Integrations = 'integrations',
  Team = 'team',
}

export type NavIcon = ComponentType<{ className?: string }>;

export interface NavItem {
  key: NavItemKey;
  path: string;
  labelKey: string;
  icon: NavIcon;
  // Path prefixes (besides the destination itself) that keep this item
  // highlighted, e.g. detail pages living outside the list route.
  activeAliases: string[];
}

export const NavItems: NavItem[] = [
  {
    key: NavItemKey.Assistant,
    path: Routes.Assistant,
    labelKey: 'sidebar.assistant',
    icon: LucideBotMessageSquare,
    activeAliases: [],
  },
  {
    key: NavItemKey.Home,
    path: Routes.Root,
    labelKey: 'header.home',
    icon: LucideHome,
    activeAliases: [],
  },
  {
    key: NavItemKey.Context,
    path: Routes.Datasets,
    labelKey: 'sidebar.context',
    icon: ContextIcon,
    activeAliases: [Routes.DatasetBase, Routes.Memories, Routes.Memory],
  },
  {
    key: NavItemKey.Application,
    path: Routes.Chats,
    labelKey: 'sidebar.application',
    icon: LucideLayoutGrid,
    activeAliases: [Routes.Chat, Routes.Searches, Routes.Search],
  },
  {
    key: NavItemKey.Studio,
    path: Routes.Agents,
    labelKey: 'sidebar.studio',
    icon: LucideSparkles,
    activeAliases: [
      Routes.AgentTemplates,
      Routes.Agent,
      Routes.Pipeline,
      Routes.AgentLogPage,
      Routes.CompilationTemplatesEditNext,
    ],
  },
  {
    key: NavItemKey.Library,
    path: Routes.Files,
    labelKey: 'sidebar.library',
    icon: LucideLibraryBig,
    activeAliases: [],
  },
  {
    key: NavItemKey.Team,
    path: Routes.Team,
    labelKey: 'sidebar.team',
    icon: LucideUserGroup,
    activeAliases: [],
  },
];

export interface IntegrationChild {
  key: string;
  path: string;
  labelKey: string;
  icon: NavIcon;
  children?: Omit<IntegrationChild, 'children'>[];
}

// The gated modules each sidebar entry leads to. An entry stays visible as
// long as one of its modules is available, so "应用" survives when only one of
// chats or search apps is switched off. Entries missing here are never hidden;
// the assistant and studio entries are always shown.
const NavItemModules: Partial<Record<NavItemKey, AccessModule[]>> = {
  [NavItemKey.Context]: [AccessModule.Dataset, AccessModule.Memory],
  [NavItemKey.Application]: [AccessModule.Chat, AccessModule.Search],
  [NavItemKey.Library]: [AccessModule.File],
};

const IntegrationChildModules: Record<string, AccessModule[]> = {
  model: [AccessModule.Model],
};

function leadsToAvailableModule(
  modules: AccessModule[] | undefined,
  canUse: (module: AccessModule) => boolean,
) {
  return !modules || modules.some(canUse);
}

export function isNavItemAvailable(
  key: NavItemKey,
  canUse: (module: AccessModule) => boolean,
) {
  return leadsToAvailableModule(NavItemModules[key], canUse);
}

export function isIntegrationChildAvailable(
  key: string,
  canUse: (module: AccessModule) => boolean,
) {
  return leadsToAvailableModule(IntegrationChildModules[key], canUse);
}

export const IntegrationChildren: IntegrationChild[] = [
  {
    key: 'model',
    path: `${Routes.Integrations}${Routes.Model}`,
    labelKey: 'setting.model',
    icon: ModelIcon,
  },
  {
    key: 'data-source',
    path: `${Routes.Integrations}${Routes.DataSource}`,
    labelKey: 'setting.dataSources',
    icon: LucideServer,
  },
  {
    key: 'chat-channel',
    path: `${Routes.Integrations}${Routes.ChatChannel}`,
    labelKey: 'setting.chatChannels',
    icon: LucideBotMessageSquare,
  },
  {
    key: 'mcp',
    path: `${Routes.Integrations}${Routes.Mcp}`,
    labelKey: 'sidebar.mcp',
    icon: McpIcon,
  },
];

export const IntegrationsNavItem = {
  key: NavItemKey.Integrations,
  labelKey: 'sidebar.integrations',
  icon: LucidePlug,
};

// Page-level pill tabs rendered above the list pages of a sidebar group.
export interface PageTabGroup {
  key: NavItemKey.Context | NavItemKey.Application;
  tabs: { path: string; labelKey: string }[];
}

export const PageTabGroups: PageTabGroup[] = [
  {
    key: NavItemKey.Context,
    tabs: [
      { path: Routes.Datasets, labelKey: 'header.dataset' },
      { path: Routes.Memories, labelKey: 'header.memories' },
    ],
  },
  {
    key: NavItemKey.Application,
    tabs: [
      { path: Routes.Chats, labelKey: 'header.chat' },
      { path: Routes.Searches, labelKey: 'header.search' },
    ],
  },
];

export function getActiveNavItemKey(
  pathname: string,
  builtinHomeCanvasId = getBuiltinHomeCanvasIdSnapshot(),
  builtinAppCanvasIds = parseBuiltinAppCanvasIds(
    getBuiltinAppCanvasIdsSnapshot(),
  ),
): NavItemKey | undefined {
  const explorePathOf = (canvasId: string) =>
    Routes.AgentExplore.replace(':id', canvasId);
  if (builtinHomeCanvasId && matchesPath(pathname, explorePathOf(builtinHomeCanvasId))) {
    return NavItemKey.Assistant;
  }
  if (builtinAppCanvasIds.some((canvasId) => matchesPath(pathname, explorePathOf(canvasId)))) {
    return NavItemKey.Apps;
  }
  const item = NavItems.find(
    (x) =>
      (x.path === Routes.Root
        ? pathname === Routes.Root
        : matchesPath(pathname, x.path)) ||
      x.activeAliases.some((alias) => matchesPath(pathname, alias)),
  );
  return item?.key;
}

export function getActiveIntegrationKey(pathname: string): string | undefined {
  return IntegrationChildren.find((x) => matchesPath(pathname, x.path))?.key;
}

export function getActivePageTab(pathname: string) {
  const group = PageTabGroups.find((g) =>
    g.tabs.some((tab) => matchesPath(pathname, tab.path)),
  );
  if (!group) {
    return undefined;
  }
  const activeTab = group.tabs.find((tab) => matchesPath(pathname, tab.path));
  return { group, activePath: activeTab?.path ?? group.tabs[0].path };
}

export function useActiveNavigation() {
  const { pathname } = useLocation();
  // Re-evaluate once the built-in canvas ids become known.
  const builtinHomeCanvasId = useSyncExternalStore(
    subscribeBuiltinCanvasIds,
    getBuiltinHomeCanvasIdSnapshot,
  );
  const storedAppCanvasIds = useSyncExternalStore(
    subscribeBuiltinCanvasIds,
    getBuiltinAppCanvasIdsSnapshot,
  );
  const builtinAppCanvasIds = useMemo(
    () => parseBuiltinAppCanvasIds(storedAppCanvasIds),
    [storedAppCanvasIds],
  );

  return useMemo(
    () => ({
      activeNavKey: getActiveNavItemKey(
        pathname,
        builtinHomeCanvasId,
        builtinAppCanvasIds,
      ),
      activeIntegrationKey: getActiveIntegrationKey(pathname),
      pageTab: getActivePageTab(pathname),
    }),
    [pathname, builtinHomeCanvasId, builtinAppCanvasIds],
  );
}
