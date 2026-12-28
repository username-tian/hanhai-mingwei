import type { IntegrationChild } from '@/layouts/components/app-sidebar/navigation';

// This deployment exposes no integration entry points in the sidebar.
export function useVisibleIntegrationChildren(
  // oxlint-disable-next-line no-unused-vars
  _children: IntegrationChild[],
): IntegrationChild[] {
  return [];
}
