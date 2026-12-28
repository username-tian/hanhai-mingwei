import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useEffect } from 'react';
import AddingUserModal from './add-user-modal';
import { useAddUser } from './hooks';

const mockAddTenantUser = jest.fn();

// The request is answered as the request hook answers it; the form and the
// hook that sends the invitation are the real ones.
jest.mock('@/hooks/use-user-setting-request', () => ({
  useAddTenantUser: () => ({
    addTenantUser: (email: string) => mockAddTenantUser(email),
    loading: false,
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-workspace-scope', () => ({
  useSwitchTeam: () => ({ switchTeam: jest.fn(), loading: false }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function InviteForm() {
  const {
    addingTenantModalVisible,
    hideAddingTenantModal,
    showAddingTenantModal,
    handleAddUserOk,
  } = useAddUser();

  useEffect(() => {
    showAddingTenantModal();
  }, [showAddingTenantModal]);

  return (
    <AddingUserModal
      visible={addingTenantModalVisible}
      hideModal={hideAddingTenantModal}
      onOk={handleAddUserOk}
    />
  );
}

function defer<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

const emailInput = () => screen.getByLabelText('setting.email');
const emailForm = () => emailInput().closest('form')!;

beforeEach(() => {
  jest.clearAllMocks();
});

it('sends the invitation once however many times the form is sent while the first is open', async () => {
  const answer = defer<number>();
  mockAddTenantUser.mockReturnValue(answer.promise);
  render(<InviteForm />);
  await screen.findByLabelText('setting.email');

  await act(async () => {
    fireEvent.change(emailInput(), {
      target: { value: 'member@example.com' },
    });
    fireEvent.submit(emailForm());
    fireEvent.submit(emailForm());
  });

  // The form stays open until the request is answered, so the Enter key can
  // send it a second time: nothing is sent for the second one.
  expect(mockAddTenantUser).toHaveBeenCalledTimes(1);
  expect(emailInput()).toBeInTheDocument();

  await act(async () => {
    answer.resolve(0);
  });

  await waitFor(() =>
    expect(screen.queryByLabelText('setting.email')).not.toBeInTheDocument(),
  );
  expect(mockAddTenantUser).toHaveBeenCalledTimes(1);
});

it('keeps the form after an address the server refused, and sends again', async () => {
  mockAddTenantUser.mockResolvedValueOnce(102).mockResolvedValueOnce(0);
  render(<InviteForm />);
  await screen.findByLabelText('setting.email');

  await act(async () => {
    fireEvent.change(emailInput(), {
      target: { value: 'member@example.com' },
    });
    fireEvent.submit(emailForm());
  });

  // Refused, for example because nobody has that address: the form stays.
  expect(emailInput()).toBeInTheDocument();

  await act(async () => {
    fireEvent.change(emailInput(), {
      target: { value: 'other@example.com' },
    });
    fireEvent.submit(emailForm());
  });

  expect(mockAddTenantUser).toHaveBeenCalledTimes(2);
  expect(mockAddTenantUser).toHaveBeenLastCalledWith('other@example.com');
  await waitFor(() =>
    expect(screen.queryByLabelText('setting.email')).not.toBeInTheDocument(),
  );
});

it('keeps the confirmation closed while an invitation is on its way', async () => {
  render(<AddingUserModal visible loading onOk={jest.fn()} />);

  expect(
    await screen.findByRole('button', { name: 'common.ok' }),
  ).toBeDisabled();
});

it('asks for an address when none was typed, in the words of the interface', async () => {
  mockAddTenantUser.mockResolvedValue(0);
  render(<InviteForm />);
  await screen.findByLabelText('setting.email');

  await act(async () => {
    fireEvent.submit(emailForm());
  });

  expect(mockAddTenantUser).not.toHaveBeenCalled();
  expect(screen.getByText('setting.inviteEmailRequired')).toBeInTheDocument();
});

it('refuses an address that is not one in the words of the interface', async () => {
  mockAddTenantUser.mockResolvedValue(0);
  render(<InviteForm />);
  await screen.findByLabelText('setting.email');

  await act(async () => {
    fireEvent.change(emailInput(), { target: { value: 'member' } });
    fireEvent.submit(emailForm());
  });

  expect(mockAddTenantUser).not.toHaveBeenCalled();
  expect(screen.getByText('setting.inviteEmailInvalid')).toBeInTheDocument();
});
