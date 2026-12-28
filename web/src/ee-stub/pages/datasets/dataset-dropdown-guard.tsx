import { IDataset } from '@/interfaces/database/dataset';
import { canManageDataset } from '@/utils/dataset-util';
import { ReactNode } from 'react';

type DatasetDropdownGuardProps = {
  dataset: IDataset;
  showPrivilegeModal(): void;
  manageItems: ReactNode;
  deleteItems: ReactNode;
};

export function shouldShowDatasetDropdown(dataset: IDataset) {
  return canManageDataset(dataset.operator_permission);
}

/**
 * Enterprise seam for the dataset dropdown. Open source has no collaborator
 * permissions, so every action the shared file provides is rendered as-is.
 */
export function DatasetDropdownGuard({
  manageItems,
  deleteItems,
}: DatasetDropdownGuardProps) {
  return (
    <>
      {manageItems}
      {deleteItems}
    </>
  );
}
