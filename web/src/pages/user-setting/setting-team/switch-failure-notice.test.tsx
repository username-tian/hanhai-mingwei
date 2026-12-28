import { fireEvent, render, screen } from '@testing-library/react';
import SwitchFailureNotice from './switch-failure-notice';

// The name of the team is put into the sentence, as the interface does.
jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: { name?: string }) =>
      options?.name ? `${key}:${options.name}` : key,
  }),
}));

test('names the team that was made and offers the switch alone', () => {
  const onRetry = jest.fn();
  render(
    <SwitchFailureNotice
      team={{ tenantId: 'team-new', name: '市场组' }}
      switching={false}
      onRetry={onRetry}
    />,
  );

  expect(screen.getByTestId('team-switch-failure')).toHaveTextContent(
    'setting.teamMadeNotSwitched:市场组',
  );
  fireEvent.click(
    screen.getByRole('button', { name: 'setting.retrySwitchTeam' }),
  );
  expect(onRetry).toHaveBeenCalledTimes(1);
});

test('a long name wraps inside the notice, and the switch is not sent twice at once', () => {
  const onRetry = jest.fn();
  render(
    <SwitchFailureNotice
      team={{ tenantId: 'team-new', name: '很长的团队名称'.repeat(30) }}
      switching
      onRetry={onRetry}
    />,
  );

  const notice = screen.getByTestId('team-switch-failure');
  expect(notice).toHaveTextContent('setting.teamMadeNotSwitched:');
  const name = screen.getByText(/setting\.teamMadeNotSwitched:/);
  expect(name.className).toContain('break-all');
  expect(name.className).toContain('min-w-0');
  const retry = screen.getByRole('button', { name: 'setting.retrySwitchTeam' });
  // The name gives way; the button does not.
  expect(retry.className).toContain('shrink-0');
  expect(retry).toBeDisabled();
  fireEvent.click(retry);
  expect(onRetry).not.toHaveBeenCalled();
});
