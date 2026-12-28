import { AgentCategory } from '@/constants/agent';
import { useAgentSidebarCollapse } from '@/hooks/use-agent-sidebar-collapse';
import { useSidebarCollapse } from '@/layouts/components/app-sidebar/use-sidebar-collapse';
import { cn } from '@/lib/utils';
import { useCallback, useEffect } from 'react';
import { Outlet, useParams } from 'react-router';
import { useFetchDataOnMount } from './hooks/use-fetch-data';
import { AgentSidebar } from './sidebar';

export default function AgentLayout() {
  const { id } = useParams();
  const { flowDetail } = useFetchDataOnMount();
  const { collapsed, setCollapsed } = useAgentSidebarCollapse();
  const { setCollapsed: setPrimarySidebarCollapsed } = useSidebarCollapse();
  // The built-in home assistant is a full-width chat surface: it has no
  // canvas navigation or run history to browse.
  const showSidebar =
    !!id &&
    flowDetail?.id === id &&
    flowDetail.canvas_category !== AgentCategory.BuiltinAgent;

  useEffect(() => {
    setCollapsed(false);
  }, [setCollapsed]);

  const collapsePrimarySidebar = useCallback(() => {
    setPrimarySidebarCollapsed(true);
  }, [setPrimarySidebarCollapsed]);

  const collapseSidebars = useCallback(() => {
    setCollapsed(true);
    collapsePrimarySidebar();
  }, [collapsePrimarySidebar, setCollapsed]);

  return (
    <article
      className={cn(
        'grid size-full grid-rows-1',
        collapsed || !showSidebar
          ? 'grid-cols-[minmax(0,1fr)]'
          : 'grid-cols-[auto_minmax(0,1fr)]',
      )}
    >
      {showSidebar && !collapsed && (
        <AgentSidebar
          title={flowDetail.title ?? ''}
          onCollapse={collapseSidebars}
          onMenuSelect={collapsePrimarySidebar}
        />
      )}
      <div className="min-h-0 min-w-0 pt-2.5">
        <Outlet />
      </div>
    </article>
  );
}
