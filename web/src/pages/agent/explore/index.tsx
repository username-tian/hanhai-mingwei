import { PageFrame } from '@/components/page-frame';
import { useFetchSessionManually } from '@/hooks/use-agent-request';
import { useCallback, useEffect, useState } from 'react';
import { ChatToolbar } from './components/chat-toolbar';
import { SessionChat } from './components/session-chat';
import { SessionList } from './components/session-list';
import { useExploreUrlParams } from './hooks/use-explore-url-params';
import { useSessionListCollapse } from './hooks/use-session-list-collapse';

export default function AgentExplore() {
  const { sessionId, isNew, setSessionId } = useExploreUrlParams();
  const { fetchSessionManually, data: session } = useFetchSessionManually();
  const {
    collapsed: sessionListCollapsed,
    toggleCollapsed: toggleSessionList,
  } = useSessionListCollapse();

  const [failedId, setFailedId] = useState<string>();
  const [historyRetry, setHistoryRetry] = useState(0);
  const retryHistory = useCallback(() => setHistoryRetry((n) => n + 1), []);

  useEffect(() => {
    if (!sessionId || isNew === 'true' || session?.id === sessionId) {
      return;
    }
    let cancelled = false;
    setFailedId(undefined);
    fetchSessionManually(sessionId).then(
      (result) => {
        if (!cancelled && result?.id !== sessionId) {
          setFailedId(sessionId);
        }
      },
      () => {
        if (!cancelled) {
          setFailedId(sessionId);
        }
      },
    );
    return () => {
      cancelled = true;
    };
  }, [sessionId, isNew, session?.id, fetchSessionManually, setFailedId, historyRetry]);

  const handleSessionSelect = useCallback(
    (id: string, isNew?: boolean) => {
      setSessionId(id, isNew);
    },
    [setSessionId],
  );

  const handleNewSession = useCallback(() => {
    setSessionId('', true);
  }, [setSessionId]);

  return (
    <PageFrame>
      <ChatToolbar
        sessionListCollapsed={sessionListCollapsed}
        onToggleSessionList={toggleSessionList}
        onNewSession={handleNewSession}
      />
      <section className="flex min-h-0 flex-1">
        {!sessionListCollapsed && (
          <SessionList
            selectedSessionId={sessionId}
            onSelectSession={handleSessionSelect}
          />
        )}

        <div className="min-h-0 min-w-0 flex-1">
          <SessionChat
            session={session?.id === sessionId ? session : undefined}
            sessionLoadFailed={!!sessionId && failedId === sessionId}
            onRetrySession={retryHistory}
          />
        </div>
      </section>
    </PageFrame>
  );
}
