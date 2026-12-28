import { useKnowledgeBaseContext } from '@/pages/dataset/contexts/knowledge-base-context';
import { canManageDataset, isDatasetWritable } from '@/utils/dataset-util';

// The community document API does not populate per-file masks. Inherit the
// dataset capability and keep any separate document restrictions in the table.
export function useDatasetEditButtonDisabled() {
  const { knowledgeBase } = useKnowledgeBaseContext();
  return !knowledgeBase || !isDatasetWritable(knowledgeBase);
}

export function useDatasetManageButtonDisabled() {
  const { knowledgeBase } = useKnowledgeBaseContext();
  return !canManageDataset(knowledgeBase?.operator_permission);
}
