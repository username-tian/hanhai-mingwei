import { Button } from '@/components/ui/button';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import {
  LucidePanelLeftClose,
  LucidePanelLeftOpen,
  LucidePanelRightClose,
  LucidePanelRightOpen,
  LucideSquarePen,
} from 'lucide-react';
import { useTranslation } from 'react-i18next';

interface ChatToolbarProps {
  sessionListCollapsed: boolean;
  onToggleSessionList: () => void;
  onNewSession: () => void;
}

export function ChatToolbar({
  sessionListCollapsed,
  onToggleSessionList,
  onNewSession,
}: ChatToolbarProps) {
  const { t } = useTranslation();
  const { collapsed: navigationCollapsed, toggleCollapsed } =
    useSidebarCollapse();
  const navigationLabel = navigationCollapsed
    ? t('sidebar.expandSidebar')
    : t('sidebar.collapseSidebar');
  const sessionListLabel = sessionListCollapsed
    ? t('explore.expandSessions')
    : t('explore.collapseSessions');

  return (
    <div
      className="flex h-11 shrink-0 items-center gap-1 px-3"
      data-testid="agent-chat-toolbar"
    >
      <Button
        variant="ghost"
        size="icon"
        className="max-md:hidden"
        aria-label={navigationLabel}
        title={navigationLabel}
        onClick={toggleCollapsed}
        data-testid="agent-chat-navigation-toggle"
      >
        {navigationCollapsed ? (
          <LucidePanelLeftOpen className="size-4" />
        ) : (
          <LucidePanelLeftClose className="size-4" />
        )}
      </Button>

      <Button
        variant="ghost"
        size="icon"
        aria-label={sessionListLabel}
        title={sessionListLabel}
        onClick={onToggleSessionList}
        data-testid="agent-chat-sessions-toggle"
      >
        {sessionListCollapsed ? (
          <LucidePanelRightOpen className="size-4" />
        ) : (
          <LucidePanelRightClose className="size-4" />
        )}
      </Button>
      {sessionListCollapsed && (
        <Button
          variant="ghost"
          size="sm"
          className="gap-1"
          onClick={onNewSession}
          data-testid="agent-chat-new-session"
        >
          <LucideSquarePen className="size-4" />
          {t('chat.newConversation')}
        </Button>
      )}
    </div>
  );
}
