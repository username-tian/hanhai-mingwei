import { fireEvent, render, screen } from '@testing-library/react';
import TenantTable from './tenant-table';
const mockSwitch = jest.fn();
const mockRetry = jest.fn();
let mockError = false;
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (k: string) => k }),
}));
jest.mock('@/components/hanhai-mingwei-avatar', () => ({
  HanhaiMingweiAvatar: () => null,
}));
jest.mock('../constants', () => ({ TenantRole: { Normal: 'normal' } }));
jest.mock('./hooks', () => ({
  useHandleAgreeTenant: () => ({ handleAgree: () => jest.fn() }),
  useHandleQuitUser: () => ({ handleQuitTenantUser: () => jest.fn() }),
}));
jest.mock('@/layouts/components/app-sidebar/use-workspace-scope', () => ({
  useSwitchTeam: () => ({ switchTeam: mockSwitch }),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { id: 'me' } }),
  useFetchTenantInfo: () => ({ data: { tenant_id: 'me' } }),
  useListTenant: () => ({
    isError: mockError,
    refetch: mockRetry,
    data: [
      { tenant_id: 'me', nickname: 'My workspace', role: 'owner', status: '1' },
      { tenant_id: 'public', public: true, role: 'normal', status: '1' },
      { tenant_id: 'invited', nickname: 'Invitation', status: '2' },
      { tenant_id: 'old', nickname: 'Departed', role: 'normal', status: '0' },
    ],
  }),
}));
it('only switches joined teams and reports failed switches', async () => {
  mockSwitch.mockResolvedValueOnce(false);
  render(<TenantTable searchTerm="" />);
  expect(screen.getByText('setting.membershipCurrent')).toBeInTheDocument();
  expect(screen.getByText('setting.agree')).toBeInTheDocument();
  expect(screen.queryByText('Departed')).toBeNull();
  expect(screen.queryByLabelText('setting.quit')).toBeNull();
  fireEvent.click(screen.getByText('setting.switchTeam'));
  expect(mockSwitch).toHaveBeenCalledWith('public');
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'setting.teamSwitchError',
  );
});
it('offers a retry on a failed list', () => {
  mockError = true;
  render(<TenantTable searchTerm="" />);
  fireEvent.click(screen.getByText('explore.home.retry'));
  expect(mockRetry).toHaveBeenCalled();
});
