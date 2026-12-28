import type { IArtifactPage } from '@/interfaces/database/dataset';

export function useArtifactPermissions(
  page: IArtifactPage | null | undefined,
  isVersionView: boolean,
) {
  // The server says on each page whether a change of it would be accepted. One
  // it would refuse is shown read-only rather than taking an edit it cannot save.
  return { canEdit: !isVersionView && page?.can_edit !== false };
}
