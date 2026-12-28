import type { IArtifactPage } from '@/interfaces/database/dataset';
import { renderHook } from '@testing-library/react';
import { useArtifactPermissions } from './use-artifact-permissions';

const page = (canEdit?: boolean): IArtifactPage => ({
  slug: 'place',
  title: 'Place',
  page_type: 'entity',
  content_md_rendered: '',
  summary: '',
  entity_names: [],
  outlinks: [],
  related_kb_pages: [],
  source_chunk_ids: [],
  source_doc_ids: [],
  can_edit: canEdit,
});

describe('useArtifactPermissions', () => {
  // A member who may only read the knowledge base had the page open for
  // editing, and lost the edit when the save was refused.
  it('shows a page the server would refuse to change as read-only', () => {
    const { result } = renderHook(() =>
      useArtifactPermissions(page(false), false),
    );

    expect(result.current.canEdit).toBe(false);
  });

  it('lets a page the server accepts changes to be edited', () => {
    const { result } = renderHook(() =>
      useArtifactPermissions(page(true), false),
    );

    expect(result.current.canEdit).toBe(true);
  });

  it('keeps a version view read-only whatever the page says', () => {
    const { result } = renderHook(() =>
      useArtifactPermissions(page(true), true),
    );

    expect(result.current.canEdit).toBe(false);
  });

  // A server that says nothing of it is not taken for a refusal.
  it('stays editable when the server says nothing, or nothing is read', () => {
    const unsaid: IArtifactPage = { ...page(true) };
    delete unsaid.can_edit;

    const { result } = renderHook(() => useArtifactPermissions(unsaid, false));
    const unread = renderHook(() => useArtifactPermissions(null, false));

    expect(result.current.canEdit).toBe(true);
    expect(unread.result.current.canEdit).toBe(true);
  });
});
