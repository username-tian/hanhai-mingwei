import { act, fireEvent, render, screen } from '@testing-library/react';
import request from '@/utils/next-request';
import { CompileDefaultsCard } from './compile-defaults-card';

jest.mock('@/utils/next-request', () => ({
  __esModule: true,
  default: { get: jest.fn(), put: jest.fn() },
}));
jest.mock('@/utils/api', () => ({
  __esModule: true,
  default: { compilationTemplateGroups: 'templates' },
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

const endpoint = '/api/v1/tenants/t1/knowledge-compile-defaults';
const response = (data: unknown) => ({ data: { code: 0, data } });
let defaults: Record<string, unknown>;
beforeEach(() => {
  jest.resetAllMocks();
  defaults = { graph: { disabled: true } };
  (request.get as jest.Mock).mockImplementation(async (url) =>
    url === 'templates'
      ? response({
          groups: [
            {
              templates: [
                { id: 'w', kind: 'wiki', name: 'Topics' },
                { id: 'g', kind: 'knowledge_graph', name: 'Graph' },
              ],
            },
          ],
        })
      : response({ tenant_id: 't1', defaults }),
  );
  (request.put as jest.Mock).mockImplementation(async (_url, body) => {
    defaults = body.defaults;
    return response({});
  });
});
async function choose() {
  render(<CompileDefaultsCard tenantId="t1" isOwner />);
  await screen.findByText('Topics');
  fireEvent.click(screen.getByTestId('compile-defaults-adopt'));
  await act(async () => {
    fireEvent.click(screen.getByTestId('compile-defaults-save'));
  });
}
it('keeps explicit opt-outs and confirms the current team by reading back its settings', async () => {
  await choose();
  expect(await screen.findByText('compileSetup.confirmed')).toBeVisible();
  expect(request.put).toHaveBeenCalledWith(endpoint, {
    defaults: { graph: { disabled: true }, wiki: { template_id: 'w' } },
  });
});
it('does not call an unchanged readback a success', async () => {
  (request.put as jest.Mock).mockResolvedValueOnce(response({}));
  await choose();
  expect(await screen.findByText('compileSetup.unverified')).toBeVisible();
  expect(screen.getByTestId('compile-defaults-wiki')).toHaveValue('w');
});
it('keeps unsaved choices on a failed request', async () => {
  (request.put as jest.Mock).mockRejectedValueOnce(Error('offline'));
  await choose();
  expect(await screen.findByText('compileSetup.uncertain')).toBeVisible();
  await act(async () => {
    fireEvent.click(screen.getByTestId('compile-defaults-save'));
  });
  expect(await screen.findByText('compileSetup.confirmed')).toBeVisible();
});
it('rejects a response from a previous team and lets the owner retry', async () => {
  (request.get as jest.Mock).mockResolvedValueOnce(
    response({ tenant_id: 'another', defaults: {} }),
  );
  render(<CompileDefaultsCard tenantId="t1" isOwner />);
  fireEvent.click(await screen.findByText('knowledgeCompilation.retryQuery'));
  expect(await screen.findByTestId('compile-defaults-graph')).toHaveValue(
    'off',
  );
});
it('makes settings read only for a member', async () => {
  render(<CompileDefaultsCard tenantId="t1" isOwner={false} />);
  expect(await screen.findByText('compileSetup.off')).toBeVisible();
  expect(screen.queryByRole('combobox')).toBeNull();
  expect(screen.queryByTestId('compile-defaults-save')).toBeNull();
});

const builtins = {
  wiki: 'b1',
  tree: 'b2',
  page_index: 'b3',
  graph: 'b4',
  mind_map: 'b5',
};
it('shows all five active without a template group, a save, or an owner visit', async () => {
  defaults = Object.fromEntries(
    Object.entries(builtins).map(([k, id]) => [k, { template_id: id }]),
  );
  (request.get as jest.Mock).mockImplementation(async (url) =>
    url === 'templates'
      ? response({ groups: [] })
      : response({ tenant_id: 't1', defaults, builtins }),
  );
  const { unmount } = render(<CompileDefaultsCard tenantId="t1" isOwner />);
  expect(await screen.findByText('compileSetup.automatic')).toBeVisible();
  for (const [k, id] of Object.entries(builtins))
    expect(screen.getByTestId('compile-defaults-' + k)).toHaveValue(id);
  expect(screen.queryByText('compileSetup.missing')).toBeNull();
  expect(screen.queryByTestId('compile-defaults-adopt')).toBeNull();
  expect(screen.getByTestId('compile-defaults-save')).toBeDisabled();
  fireEvent.change(screen.getByTestId('compile-defaults-graph'), {
    target: { value: 'off' },
  });
  expect(screen.queryByText('compileSetup.automatic')).toBeNull();
  expect(screen.getByTestId('compile-defaults-save')).toBeEnabled();
  unmount();
  render(<CompileDefaultsCard tenantId="t1" isOwner={false} />);
  expect(await screen.findAllByText('compileSetup.builtin')).toHaveLength(5);
  expect(request.put).not.toHaveBeenCalled();
});
it('fills missing slots without replacing manual or disabled entries', async () => {
  defaults = { wiki: { template_id: 'manual' }, graph: { disabled: true } };
  (request.get as jest.Mock).mockImplementation(async (url) =>
    url === 'templates'
      ? response({
          groups: [
            { templates: [{ id: 'manual', name: 'Custom', kind: 'wiki' }] },
          ],
        })
      : response({ tenant_id: 't1', defaults, builtins }),
  );
  render(<CompileDefaultsCard tenantId="t1" isOwner />);
  fireEvent.click(await screen.findByText('compileSetup.fill'));
  fireEvent.click(screen.getByTestId('compile-defaults-save'));
  expect(await screen.findByText('compileSetup.confirmed')).toBeVisible();
  expect(request.put).toHaveBeenCalledWith(endpoint, {
    defaults: {
      wiki: { template_id: 'manual' },
      graph: { disabled: true },
      tree: { template_id: 'b2' },
      page_index: { template_id: 'b3' },
      mind_map: { template_id: 'b5' },
    },
  });
});
