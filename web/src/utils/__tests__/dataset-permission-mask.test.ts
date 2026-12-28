import { useDatasetEditButtonDisabled } from '@/ee/hooks/logic-hooks/use-permission';
import { shouldShowDatasetDropdown } from '@/ee/pages/datasets/dataset-dropdown-guard';
import { renderHook } from '@testing-library/react';

type Dataset = import('@/interfaces/database/dataset').IDataset;
let mockDataset: Dataset | null = null;
jest.mock('@/pages/dataset/contexts/knowledge-base-context', () => ({
  useKnowledgeBaseContext: () => ({ knowledgeBase: mockDataset }),
}));

it.each([
  [0, false, false],
  [1, false, false],
  [3, true, false],
  [7, true, true],
  [8, true, true],
] as const)('separates content changes from management for %i', (mask, edit, manage) => {
  mockDataset = { operator_permission: mask } as Dataset;
  const { result } = renderHook(() => useDatasetEditButtonDisabled());
  expect(result.current).toBe(!edit);
  expect(shouldShowDatasetDropdown(mockDataset)).toBe(manage);
});

it('disables writes while loading or after losing the grant', () => {
  mockDataset = { operator_permission: 8 } as Dataset;
  const { result, rerender } = renderHook(() => useDatasetEditButtonDisabled());
  expect(result.current).toBe(false);
  mockDataset = null;
  rerender();
  expect(result.current).toBe(true);
  mockDataset = { operator_permission: 1 } as Dataset;
  rerender();
  expect(result.current).toBe(true);
});
