import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { useEffect } from 'react';
import CreatingTeamModal from './create-team-modal';
import { useCreateTeam } from './hooks';

const mockCreateTenant = jest.fn();
const mockSwitchTeam = jest.fn();

// The requests are answered as the request hooks answer them; the form and
// the hook that makes the team are the real ones.
jest.mock('@/hooks/use-user-setting-request', () => ({
  useCreateTenant: () => ({
    createTenant: (name: string) => mockCreateTenant(name),
    loading: false,
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-workspace-scope', () => ({
  useSwitchTeam: () => ({
    switchTeam: (tenantId: string) => mockSwitchTeam(tenantId),
    loading: false,
  }),
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function TeamForm() {
  const {
    creatingTeamModalVisible,
    hideCreatingTeamModal,
    showCreatingTeamModal,
    handleCreateTeamOk,
  } = useCreateTeam();

  useEffect(() => {
    showCreatingTeamModal();
  }, [showCreatingTeamModal]);

  return (
    <CreatingTeamModal
      visible={creatingTeamModalVisible}
      hideModal={hideCreatingTeamModal}
      onOk={handleCreateTeamOk}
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

const nameInput = () => screen.getByLabelText('setting.teamName');
const nameForm = () => nameInput().closest('form')!;

beforeEach(() => {
  jest.clearAllMocks();
});

it('makes the team once however many times the form is sent while the first making is open', async () => {
  const answer = defer<{ made: true; team: { tenant_id: string } }>();
  mockCreateTenant.mockReturnValue(answer.promise);
  mockSwitchTeam.mockResolvedValue(true);
  render(<TeamForm />);
  await screen.findByLabelText('setting.teamName');

  await act(async () => {
    fireEvent.change(nameInput(), { target: { value: '市场组' } });
    fireEvent.submit(nameForm());
    fireEvent.submit(nameForm());
  });

  // The form stays open until the request is answered, so the Enter key can
  // send it a second time: nothing is made for the second sending.
  expect(mockCreateTenant).toHaveBeenCalledTimes(1);
  expect(nameInput()).toBeInTheDocument();

  await act(async () => {
    answer.resolve({ made: true, team: { tenant_id: 'team-new' } });
  });

  await waitFor(() =>
    expect(screen.queryByLabelText('setting.teamName')).not.toBeInTheDocument(),
  );
  expect(mockCreateTenant).toHaveBeenCalledTimes(1);
  expect(mockSwitchTeam).toHaveBeenCalledTimes(1);
});

it('takes a corrected name after the server refused the first one', async () => {
  mockCreateTenant
    .mockResolvedValueOnce({ made: false, answered: true })
    .mockResolvedValueOnce({ made: true, team: { tenant_id: 'team-new' } });
  mockSwitchTeam.mockResolvedValue(true);
  render(<TeamForm />);
  await screen.findByLabelText('setting.teamName');

  await act(async () => {
    fireEvent.change(nameInput(), { target: { value: '市场组' } });
    fireEvent.submit(nameForm());
  });

  // Refused: the form stays for the name to be corrected.
  expect(nameInput()).toBeInTheDocument();
  expect(mockSwitchTeam).not.toHaveBeenCalled();

  await act(async () => {
    fireEvent.change(nameInput(), { target: { value: '市场二组' } });
    fireEvent.submit(nameForm());
  });

  expect(mockCreateTenant).toHaveBeenCalledTimes(2);
  expect(mockCreateTenant).toHaveBeenLastCalledWith('市场二组');
  expect(mockSwitchTeam).toHaveBeenCalledTimes(1);
});

it('does not send a name that is blank or spaces only', async () => {
  mockCreateTenant.mockResolvedValue({ made: false, answered: true });
  render(<TeamForm />);
  await screen.findByLabelText('setting.teamName');

  await act(async () => {
    fireEvent.change(nameInput(), { target: { value: '   ' } });
    fireEvent.submit(nameForm());
  });

  expect(mockCreateTenant).not.toHaveBeenCalled();
  expect(screen.getByText('setting.teamNameRequired')).toBeInTheDocument();
});
