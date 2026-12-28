import { useEffect } from 'react';
import {
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react';

import {
  InitialQuotaFormValues,
  toQuotaFormValues,
  toQuotaPayload,
} from '../model-usage/quota-utils';
import useModelQuotaForm, { ModelQuotaForm } from './model-quota-form';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const Quota: AdminService.ModelQuota = {
  id: 'q1',
  tenant_id: 'team-1',
  user_id: 'user-1',
  model_id: 'model-1',
  period: 'day',
  max_tokens: 100000,
  max_calls: 0,
};

// The form and the hook that drives it have to live in one tree: a validation
// message is shown by the form re-rendering on the hook's state.
const FormInTree = ({
  onSubmit,
  scopeLocked = false,
  initial,
}: {
  onSubmit: (values: Record<string, string>) => void;
  scopeLocked?: boolean;
  initial?: AdminService.ModelQuota;
}) => {
  const { id, form } = useModelQuotaForm();
  const loadInitial = () => {
    if (initial) {
      form.reset(toQuotaFormValues(initial));
    }
  };
  useEffect(loadInitial, [form, initial]);
  return (
    <ModelQuotaForm
      id={id}
      form={form}
      onSubmit={onSubmit}
      scopeLocked={scopeLocked}
    />
  );
};

// A rendered form, and the submit it reports to.
const renderForm = ({
  scopeLocked = false,
  initial,
}: { scopeLocked?: boolean; initial?: AdminService.ModelQuota } = {}) => {
  const onSubmit = jest.fn();
  render(
    <FormInTree
      onSubmit={onSubmit}
      scopeLocked={scopeLocked}
      initial={initial}
    />,
  );
  return onSubmit;
};

const setField = (label: string, value: string) =>
  fireEvent.change(screen.getByLabelText(label), { target: { value } });

const submitForm = () => fireEvent.submit(document.querySelector('form')!);

const tenantQuota = {
  tenant_id: 'team-1',
  user_id: '',
  model_id: '',
  period: 'month',
  max_tokens: 1000,
  max_calls: 0,
};

it('submits the scope and the limits as typed', async () => {
  const onSubmit = renderForm();

  setField('admin.modelGateway.tenantId', ' team-1 ');
  setField('admin.modelGateway.modelId', 'model-1');
  setField('admin.modelGateway.maxTokens', ' 1000 ');
  setField('admin.modelGateway.maxCalls', '0');
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(onSubmit.mock.calls[0][0]).toEqual({
    ...InitialQuotaFormValues,
    tenantId: ' team-1 ',
    modelId: 'model-1',
    maxTokens: ' 1000 ',
    maxCalls: '0',
  });
  expect(toQuotaPayload(onSubmit.mock.calls[0][0])).toEqual({
    ...tenantQuota,
    model_id: 'model-1',
  });
});

it('leaves the scope open when nothing is typed', async () => {
  const onSubmit = renderForm();

  setField('admin.modelGateway.maxCalls', '50');
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(toQuotaPayload(onSubmit.mock.calls[0][0])).toEqual({
    ...tenantQuota,
    tenant_id: '',
    max_tokens: 0,
    max_calls: 50,
  });
});

it('carries a stored quota and sends back the scope it names', async () => {
  const onSubmit = renderForm({ scopeLocked: true, initial: Quota });

  await screen.findByLabelText('admin.modelGateway.tenantId');
  // Only the limits can change.
  setField('admin.modelGateway.maxCalls', '20');
  submitForm();

  await waitFor(() => expect(onSubmit).toHaveBeenCalledTimes(1));
  expect(toQuotaPayload(onSubmit.mock.calls[0][0])).toEqual({
    tenant_id: 'team-1',
    user_id: 'user-1',
    model_id: 'model-1',
    period: 'day',
    max_tokens: 100000,
    max_calls: 20,
  });
});

it('keeps the scope of a stored quota', async () => {
  renderForm({ scopeLocked: true, initial: Quota });

  for (const label of [
    'admin.modelGateway.tenantId',
    'admin.modelGateway.userId',
    'admin.modelGateway.modelId',
  ]) {
    expect(await screen.findByLabelText(label)).toBeDisabled();
  }
  expect(
    screen.getByRole('combobox', { name: 'admin.modelGateway.period' }),
  ).toBeDisabled();
  expect(
    screen.getByText('admin.modelGateway.scopeLockedHint'),
  ).toBeInTheDocument();
  expect(screen.getByLabelText('admin.modelGateway.maxCalls')).toBeEnabled();
});

it('leaves the scope of a new quota open', () => {
  renderForm();

  expect(screen.getByLabelText('admin.modelGateway.tenantId')).toBeEnabled();
  expect(
    screen.queryByText('admin.modelGateway.scopeLockedHint'),
  ).not.toBeInTheDocument();
});

it('refuses a quota that limits nothing, and says so under the limits', async () => {
  const onSubmit = renderForm();

  submitForm();

  await screen.findByText('admin.modelGateway.limitRequired');
  expect(onSubmit).not.toHaveBeenCalled();
});

it('refuses a limit that is not a whole number of 0 or more', async () => {
  const onSubmit = renderForm();

  setField('admin.modelGateway.maxTokens', '-5');
  setField('admin.modelGateway.maxCalls', '20');
  submitForm();

  await screen.findByText('admin.modelGateway.limitInvalid');
  expect(onSubmit).not.toHaveBeenCalled();
});

it('reads an empty limit, 0 and a whole number, and refuses the rest', () => {
  const { result } = renderHook(() => useModelQuotaForm());
  const withTokens = { ...InitialQuotaFormValues, maxTokens: '100' };

  for (const maxCalls of ['', '0', ' 0 ', '20', ' 20 ']) {
    expect(
      result.current.schema.safeParse({ ...withTokens, maxCalls }),
    ).toMatchObject({ success: true });
  }
  for (const maxCalls of ['-1', '1.5', 'abc', '1e5', '9007199254740992']) {
    expect(
      result.current.schema.safeParse({ ...withTokens, maxCalls }),
    ).toMatchObject({ success: false });
  }
});
