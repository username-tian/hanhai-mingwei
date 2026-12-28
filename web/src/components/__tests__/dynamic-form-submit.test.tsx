import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { createRef } from 'react';
import { DynamicForm, FilterFormField, FormFieldType } from '../dynamic-form';

jest.mock('../edit-tag', () => () => null);
jest.mock('../originui/select-with-search', () => ({
  SelectWithSearch: () => null,
}));
jest.mock('../ui/multi-select', () => ({ MultiSelect: () => null }));
jest.mock('../ui/segmented', () => ({ Segmented: () => null }));

it('sends only active fields through the same filter for a save button and a form submit', async () => {
  const submit = jest.fn();
  const save = jest.fn();
  const ref = createRef<import('../dynamic-form').DynamicFormRef>();
  const fields = [
    { name: 'service', label: 'Service', type: FormFieldType.Text },
    { name: 'settings.nested.name', label: 'Name', type: FormFieldType.Text },
    {
      name: 'old_field',
      label: 'Old field',
      type: FormFieldType.Text,
      shouldRender: (values: { service: string }) => values.service === 'old',
    },
    {
      name: FilterFormField + '_help',
      label: 'Help',
      type: FormFieldType.Text,
    },
    {
      name: '__section_title',
      label: 'Section',
      type: FormFieldType.Custom,
      renderSection: () => <span>Heading</span>,
    },
  ];
  const defaults = {
    service: 'old',
    settings: { nested: { name: 'pilot' } },
    old_field: 'synthetic',
    [FilterFormField + '_help']: 'help',
    __section_title: 'title',
  };
  const view = render(
    <DynamicForm.Root
      ref={ref}
      fields={fields}
      defaultValues={defaults}
      onSubmit={submit}
    >
      <DynamicForm.SavingButton submitFunc={save} buttonText="Save" />
    </DynamicForm.Root>,
  );
  expect(screen.getByText('Heading')).toBeInTheDocument();
  expect(screen.getByText('Old field')).toBeInTheDocument();
  const onChange = jest.fn();
  const unsubscribe = ref.current!.watch('service', onChange);
  fireEvent.change(screen.getByDisplayValue('old'), {
    target: { value: 'new' },
  });
  expect(onChange).toHaveBeenCalledWith('new');
  unsubscribe();
  await waitFor(() => expect(screen.queryByText('Old field')).toBeNull());
  const expected = { service: 'new', settings: { nested: { name: 'pilot' } } };
  expect(ref.current!.getFilteredValues()).toEqual(expected);
  fireEvent.click(screen.getByRole('button', { name: 'Save' }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expected));
  fireEvent.submit(view.container.querySelector('form')!);
  await waitFor(() => expect(submit).toHaveBeenCalledWith(expected));
});
