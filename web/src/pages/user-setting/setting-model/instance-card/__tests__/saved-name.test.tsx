import { fireEvent, render, screen } from '@testing-library/react';
import { SavedModeCard } from '../components/saved-mode-card';

jest.mock('../models-section', () => ({ ModelsSection: () => null }));
jest.mock('@/components/dynamic-form', () => ({
  DynamicForm: { Root: jest.requireActual('react').forwardRef(() => null) },
}));
jest.mock('@/components/confirm-delete-dialog', () => ({
  ConfirmDeleteDialog: () => null,
}));
jest.mock('../components/instance-save-button', () => ({
  InstanceSaveButton: () => <button>save</button>,
}));
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function makeProps() {
  return {
    instanceName: 'local',
    editedInstanceName: 'local',
    draftName: 'provider-default',
    providerName: 'local',
    formFields: [],
    formDefaultValues: {},
    formRef: {
      current: {
        submit: jest.fn(),
        isDirty: jest.fn(),
        getValues: jest.fn(),
        getFilteredValues: jest.fn(),
        reset: jest.fn(),
        trigger: jest.fn(),
        watch: jest.fn(),
        watchDirty: jest.fn(),
        updateFieldType: jest.fn(),
        onFieldUpdate: jest.fn(),
      },
    },
    handleSave: jest.fn(),
    handleVerify: jest.fn(),
    handleDelete: jest.fn(),
    saving: false,
    handleInstanceModelsEdited: jest.fn(),
    onRename: jest.fn(),
    canManage: true,
    instanceDetailsLoaded: true,
    modelInfoRef: { current: [] },
    onInstanceModelsStatusChange: jest.fn(),
    instance: {
      id: 'a',
      instance_name: 'local',
      provider_id: 'local',
      region: '',
      status: '1',
    },
    open: true,
    setOpen: jest.fn(),
    verification: { verified: 0, failed: 0, unverified: 1 },
  };
}

it('requires a loaded, manageable card and discards edits when permission changes', () => {
  const props = makeProps();
  const view = render(
    <SavedModeCard {...props} instanceDetailsLoaded={false} />,
  );
  const label = () => screen.getByTestId('instance-name-static');
  expect(label()).toHaveTextContent('local');
  fireEvent.doubleClick(label());
  expect(screen.queryByRole('textbox')).toBeNull();
  view.rerender(<SavedModeCard {...props} />);
  fireEvent.doubleClick(label());
  fireEvent.change(screen.getByRole('textbox'), {
    target: { value: 'edited' },
  });
  view.rerender(<SavedModeCard {...props} canManage={false} />);
  fireEvent.doubleClick(label());
  expect(screen.queryByRole('textbox')).toBeNull();
  expect(screen.queryByText('save')).toBeNull();
  expect(props.onRename).not.toHaveBeenCalled();
  view.rerender(<SavedModeCard {...props} />);
  expect(label()).toHaveTextContent('local');
});

it('keeps the invalid name for correction and stages a valid rename without saving automatically', () => {
  const props = makeProps();
  render(<SavedModeCard {...props} />);
  fireEvent.keyDown(screen.getByTestId('instance-name-static'), { key: 'F2' });
  const input = screen.getByRole('textbox');
  fireEvent.change(input, { target: { value: 'glm..flash' } });
  fireEvent.keyDown(input, { key: 'Enter' });
  expect(screen.getByRole('alert')).toBeInTheDocument();
  expect(props.onRename).not.toHaveBeenCalled();
  fireEvent.change(input, { target: { value: 'glm5.3flash' } });
  fireEvent.keyDown(input, { key: 'Enter' });
  expect(props.onRename).toHaveBeenCalledWith('glm5.3flash');
  expect(props.handleSave).not.toHaveBeenCalled();
});
