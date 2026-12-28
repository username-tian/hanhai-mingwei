import { act, renderHook } from '@testing-library/react';
import { useSessionListCollapse } from '../use-session-list-collapse';

const StorageKey = 'hanhai-mingwei-explore-session-list-collapsed';

describe('useSessionListCollapse', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('shows the conversation list until the user hides it', () => {
    const { result } = renderHook(() => useSessionListCollapse());

    expect(result.current.collapsed).toBe(false);

    act(() => result.current.toggleCollapsed());

    expect(result.current.collapsed).toBe(true);
    expect(localStorage.getItem(StorageKey)).toBe('true');
  });

  it('brings the list back and forgets the hiding', () => {
    localStorage.setItem(StorageKey, 'true');
    const { result } = renderHook(() => useSessionListCollapse());

    expect(result.current.collapsed).toBe(true);

    act(() => result.current.toggleCollapsed());

    expect(result.current.collapsed).toBe(false);
    expect(localStorage.getItem(StorageKey)).toBe('false');
  });
});
