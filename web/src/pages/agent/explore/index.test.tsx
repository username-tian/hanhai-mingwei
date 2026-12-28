import { fireEvent, render, screen } from '@testing-library/react';
import AgentExplore from './index';

const mockSetSessionId = jest.fn();
const mockToggleSessionList = jest.fn();
let mockSessionListCollapsed = false;

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchSessionManually: () => ({
    // The session on screen is the one that was asked for.
    fetchSessionManually: () => Promise.resolve({ id: 'session-1' }),
    data: undefined,
  }),
}));

jest.mock('./hooks/use-explore-url-params', () => ({
  useExploreUrlParams: () => ({
    sessionId: 'session-1',
    isNew: 'false',
    setSessionId: mockSetSessionId,
  }),
}));

jest.mock('./hooks/use-session-list-collapse', () => ({
  useSessionListCollapse: () => ({
    collapsed: mockSessionListCollapsed,
    toggleCollapsed: mockToggleSessionList,
  }),
}));

jest.mock('./components/session-chat', () => ({
  SessionChat: () => <div data-testid="session-chat" />,
}));

jest.mock('./components/session-list', () => ({
  SessionList: () => <div data-testid="session-list" />,
}));

jest.mock('./components/chat-toolbar', () => ({
  ChatToolbar: ({ onNewSession }: { onNewSession: () => void }) => (
    <button type="button" data-testid="chat-toolbar" onClick={onNewSession} />
  ),
}));

describe('AgentExplore conversation list', () => {
  beforeEach(() => {
    mockSessionListCollapsed = false;
    jest.clearAllMocks();
  });

  it('gives the conversation its full width once the list is hidden', () => {
    const { rerender } = render(<AgentExplore />);
    expect(screen.getByTestId('session-list')).toBeInTheDocument();

    mockSessionListCollapsed = true;
    rerender(<AgentExplore />);

    expect(screen.queryByTestId('session-list')).not.toBeInTheDocument();
    expect(screen.getByTestId('session-chat')).toBeInTheDocument();
  });

  it('starts a new conversation from the toolbar', () => {
    mockSessionListCollapsed = true;
    render(<AgentExplore />);

    fireEvent.click(screen.getByTestId('chat-toolbar'));

    expect(mockSetSessionId).toHaveBeenCalledWith('', true);
  });
});
