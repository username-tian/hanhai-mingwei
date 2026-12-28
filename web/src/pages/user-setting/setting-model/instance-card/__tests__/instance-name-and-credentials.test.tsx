import {
  clearTypedCredentials,
  isValidInstanceName,
  SAVED_CREDENTIAL_MASK,
} from '../hooks';

jest.mock('@/components/dynamic-form', () => ({
  FormFieldType: new Proxy({}, { get: (_target, key) => String(key) }),
}));

jest.mock('@/hooks/use-llm-request', () => ({}));
jest.mock('@/hooks/common-hooks', () => ({
  useTranslate: () => ({ t: (key: string) => key }),
}));
jest.mock('../../provider-schema/hooks', () => ({
  useProviderFields: jest.fn(),
}));

describe('instance names the provider APIs accept', () => {
  it('accepts dots, as in glm5.3flash', () => {
    expect(isValidInstanceName('glm5.3flash')).toBe(true);
    expect(isValidInstanceName('GLM-5.3-Flash.内网')).toBe(true);
  });

  it('refuses what the server refuses', () => {
    for (const name of ['bad name', '.leading', 'trailing.', 'a..b', '']) {
      expect(isValidInstanceName(name)).toBe(false);
    }
    expect(isValidInstanceName('a'.repeat(129))).toBe(false);
    expect(isValidInstanceName('a'.repeat(128))).toBe(true);
  });
});

describe('credentials typed into a saved card', () => {
  const formRefOf = (values: Record<string, unknown>, resetField = jest.fn()) =>
    ({
      current: { getValues: () => values, form: { resetField } },
    }) as any;

  it('leave the form once saved, each back to what the server has for it', () => {
    const resetField = jest.fn();
    const values: Record<string, unknown> = {
      api_key: 'typed-key',
      bedrock_sk: 'typed-secret',
      // A setting that is not a secret, and the endpoint, stay as typed.
      api_version: '2024-01',
      base_url: 'https://example.com/v1',
    };

    clearTypedCredentials(formRefOf(values, resetField), { api_key: true });

    const reset = resetField.mock.calls.map(([name]) => name).sort();
    expect(reset).toEqual(['api_key', 'bedrock_sk']);
  });

  it('are left alone when they only show what is stored', () => {
    const resetField = jest.fn();
    const values = { api_key: SAVED_CREDENTIAL_MASK, bedrock_sk: '' };

    clearTypedCredentials(formRefOf(values, resetField), {
      api_key: true,
    });

    expect(resetField).not.toHaveBeenCalled();
  });

  it('cover a provider credential the server marks as stored', () => {
    const resetField = jest.fn();
    const values = { google_service_account_key: 'typed-json' };

    clearTypedCredentials(formRefOf(values, resetField), {
      google_service_account_key: true,
    });

    expect(resetField).toHaveBeenCalledWith('google_service_account_key');
  });
});
