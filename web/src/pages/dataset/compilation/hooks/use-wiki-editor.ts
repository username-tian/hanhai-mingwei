import { useCallback, useState } from 'react';

type UseWikiEditorParams = {
  content: string;
  pageKey: string;
  saving: boolean;
};

export function useWikiEditor({
  content,
  pageKey,
  saving,
}: UseWikiEditorParams) {
  const [draft, setDraft] = useState<{ pageKey: string; text: string } | null>(
    null,
  );
  const editedContent = draft?.pageKey === pageKey ? draft.text : content;

  // A save refreshes the query while the user may already be writing again.
  // Acknowledge only the text actually returned for this page.
  if (
    draft &&
    (draft.pageKey !== pageKey || (!saving && draft.text === content))
  ) {
    setDraft(null);
  }

  const handleContentChange = useCallback(
    (text: string) => {
      setDraft(!saving && text === content ? null : { pageKey, text });
    },
    [content, pageKey, saving],
  );

  const handleCancelEdit = useCallback(() => setDraft(null), []);

  return {
    editedContent,
    isDirty: editedContent !== content,
    handleContentChange,
    handleCancelEdit,
  };
}
