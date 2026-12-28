import { useLocalStorageState } from 'ahooks';
import { useCallback } from 'react';

const SessionListCollapsedStorageKey =
  'hanhai-mingwei-explore-session-list-collapsed';

// The user's own choice for the assistant's conversation list, kept for the
// next visit.
export function useSessionListCollapse() {
  const [collapsed, setCollapsed] = useLocalStorageState<boolean>(
    SessionListCollapsedStorageKey,
    { defaultValue: false },
  );

  const toggleCollapsed = useCallback(() => {
    setCollapsed((previous) => !previous);
  }, [setCollapsed]);

  return { collapsed, toggleCollapsed };
}
