import { fireEvent, render, screen } from '@testing-library/react';

import { ModelVerificationSummary } from '../model-verification-summary';

// The mock spells a count out, so the numbers are asserted and not only the keys.
jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: Record<string, unknown>) =>
      options && 'count' in options ? `${key}:${options.count}` : key,
  }),
}));

describe('the verification summary of an instance', () => {
  it('counts each state in words', () => {
    render(
      <ModelVerificationSummary
        statuses={['success', 'success', 'idle', 'error', 'loading']}
        onVerifyAll={jest.fn()}
      />,
    );

    expect(screen.getByTestId('models-verification-verified')).toHaveTextContent(
      'setting.modelVerificationVerified:2',
    );
    expect(screen.getByTestId('models-verification-failed')).toHaveTextContent(
      'setting.modelVerificationFailed:1',
    );
    expect(
      screen.getByTestId('models-verification-unverified'),
    ).toHaveTextContent('setting.modelVerificationUnverified:1');
    expect(
      screen.getByTestId('models-verification-checking'),
    ).toHaveTextContent('setting.modelVerificationChecking:1');
  });

  it('verifies the added models from its button', () => {
    const onVerifyAll = jest.fn();
    render(
      <ModelVerificationSummary
        statuses={['idle']}
        onVerifyAll={onVerifyAll}
      />,
    );

    fireEvent.click(screen.getByTestId('models-verify-added'));

    expect(onVerifyAll).toHaveBeenCalledTimes(1);
  });

  it('offers no button to a viewer who may not verify', () => {
    render(<ModelVerificationSummary statuses={['success']} />);

    expect(screen.queryByTestId('models-verify-added')).toBeNull();
    expect(screen.getByTestId('models-verification-verified')).toBeInTheDocument();
  });

  it('says so when nothing is added yet', () => {
    render(<ModelVerificationSummary statuses={[]} onVerifyAll={jest.fn()} />);

    expect(screen.getByTestId('models-verification-summary')).toHaveTextContent(
      'setting.modelVerificationNone',
    );
    expect(screen.queryByTestId('models-verify-added')).toBeNull();
  });
});
