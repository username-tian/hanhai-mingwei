import { fireEvent, render, screen, within } from '@testing-library/react';
import { ModuleAccessSettings } from './module-access-matrix';

let mockIsOwner = false;
const mockSave = jest.fn();
jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({
    tenantId: 'synthetic-tenant',
    rules: {},
    isOwner: mockIsOwner,
  }),
  useSaveModuleAccess: () => ({ saveModuleAccess: mockSave, loading: false }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/ui/message', () => ({ success: jest.fn() }));

test('ordinary members cannot see the settings entry', () => {
  mockIsOwner = false;
  render(<ModuleAccessSettings />);
  expect(screen.queryByTestId('team-module-access-trigger')).not.toBeInTheDocument();
  expect(screen.queryByTestId('module-access-matrix')).not.toBeInTheDocument();
});

test('the owner opens settings deliberately without writing by default', () => {
  mockIsOwner = true;
  render(<ModuleAccessSettings />);
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  fireEvent.click(screen.getByTestId('team-module-access-trigger'));
  const dialog = screen.getByRole('dialog');
  expect(within(dialog).getAllByRole('columnheader')).toHaveLength(4);
  expect(within(dialog).getByRole('button', { name: 'moduleAccess.save' })).toBeDisabled();
  expect(mockSave).not.toHaveBeenCalled();
});
