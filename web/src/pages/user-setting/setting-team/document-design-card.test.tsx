import { fireEvent, render, screen } from '@testing-library/react';
import request from '@/utils/next-request';
import { DocumentDesignCard } from './document-design-card';

jest.mock('@/utils/next-request', () => ({
  __esModule: true,
  default: { get: jest.fn(), put: jest.fn() },
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
const preset = { theme: 'navy', fonts: 'sans', primary: '', accent: '' };
const response = (id: string, values = preset) => ({
  data: { code: 0, data: { tenant_id: id, ...values } },
});
const get = request.get as jest.Mock;
const put = request.put as jest.Mock;
beforeEach(() => {
  jest.resetAllMocks();
});
function open() {
  render(<DocumentDesignCard tenantId="a" />);
  expect(get).not.toHaveBeenCalled();
  fireEvent.click(screen.getByText('documentDesign.title'));
}
it('keeps an owner draft on a failed save and confirms only a matching reply', async () => {
  get.mockResolvedValue(response('a'));
  const edited = { ...preset, theme: 'dark' };
  put
    .mockResolvedValueOnce(response('b', edited))
    .mockResolvedValueOnce(response('a', edited));
  open();
  const theme = await screen.findByRole('combobox', {
    name: /documentDesign.theme/,
  });
  fireEvent.change(theme, { target: { value: 'dark' } });
  const save = screen.getByText('documentDesign.save');
  fireEvent.click(save);
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'documentDesign.saveFailed',
  );
  expect(theme).toHaveValue('dark');
  expect(put).toHaveBeenCalledWith('/api/v1/tenants/a/document-design', edited);
  fireEvent.click(save);
  expect(await screen.findByText('documentDesign.saved')).toBeVisible();
});
it('requires a successful read for this team before saving', async () => {
  get.mockResolvedValueOnce(response('b')).mockResolvedValueOnce(response('a'));
  open();
  fireEvent.click(await screen.findByText('documentDesign.retry'));
  expect(await screen.findByText('documentDesign.save')).toBeEnabled();
  expect(put).not.toHaveBeenCalled();
});
it('rejects identical colors and restores options without a write', async () => {
  get.mockResolvedValue(response('a'));
  open();
  fireEvent.click(await screen.findByRole('checkbox'));
  fireEvent.change(screen.getByLabelText(/documentDesign.accent/), {
    target: { value: '#1d4ed8' },
  });
  expect(screen.getByText('documentDesign.save')).toBeDisabled();
  fireEvent.click(screen.getByText('documentDesign.reset'));
  expect(screen.getByRole('checkbox')).not.toBeChecked();
  expect(screen.getByText('documentDesign.save')).toBeEnabled();
  expect(put).not.toHaveBeenCalled();
});
