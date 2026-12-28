import { fireEvent, render, screen } from '@testing-library/react';
import { ChatToolbar } from './chat-toolbar';

let mockNavigationCollapsed = false;
const mockToggleNavigation = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    collapsed: mockNavigationCollapsed,
    toggleCollapsed: mockToggleNavigation,
  }),
}));

const navigationToggle = () =>
  screen.getByTestId('agent-chat-navigation-toggle');
const sessionListToggle = () =>
  screen.getByTestId('agent-chat-sessions-toggle');

describe('ChatToolbar', () => {
  beforeEach(() => {
    mockNavigationCollapsed = false;
    jest.clearAllMocks();
  });

  it('collapses the product navigation from inside the conversation', () => {
    render(
      <ChatToolbar
        sessionListCollapsed={false}
        onToggleSessionList={jest.fn()}
        onNewSession={jest.fn()}
      />,
    );

    expect(navigationToggle()).toHaveAttribute(
      'aria-label',
      'sidebar.collapseSidebar',
    );
    fireEvent.click(navigationToggle());
    expect(mockToggleNavigation).toHaveBeenCalledTimes(1);
  });

  it('offers to bring the navigation back once it is collapsed', () => {
    const props = {
      sessionListCollapsed: false,
      onToggleSessionList: jest.fn(),
      onNewSession: jest.fn(),
    };
    const { rerender } = render(<ChatToolbar {...props} />);

    mockNavigationCollapsed = true;
    rerender(<ChatToolbar {...props} />);

    expect(navigationToggle()).toHaveAttribute(
      'aria-label',
      'sidebar.expandSidebar',
    );
  });

  it('hides the conversation list and offers to open it again', () => {
    const onToggleSessionList = jest.fn();
    const props = {
      sessionListCollapsed: true,
      onToggleSessionList,
      onNewSession: jest.fn(),
    };
    const { rerender } = render(<ChatToolbar {...props} />);

    expect(sessionListToggle()).toHaveAttribute(
      'aria-label',
      'explore.expandSessions',
    );
    fireEvent.click(sessionListToggle());
    expect(onToggleSessionList).toHaveBeenCalledTimes(1);

    rerender(<ChatToolbar {...props} sessionListCollapsed={false} />);
    expect(sessionListToggle()).toHaveAttribute(
      'aria-label',
      'explore.collapseSessions',
    );
  });

  it('starts a new conversation only while the list is hidden', () => {
    const onNewSession = jest.fn();
    const props = {
      sessionListCollapsed: true,
      onToggleSessionList: jest.fn(),
      onNewSession,
    };
    const { rerender } = render(<ChatToolbar {...props} />);

    fireEvent.click(screen.getByTestId('agent-chat-new-session'));
    expect(onNewSession).toHaveBeenCalledTimes(1);

    // The list has a button of its own while it is shown.
    rerender(<ChatToolbar {...props} sessionListCollapsed={false} />);
    expect(
      screen.queryByTestId('agent-chat-new-session'),
    ).not.toBeInTheDocument();
  });
});
