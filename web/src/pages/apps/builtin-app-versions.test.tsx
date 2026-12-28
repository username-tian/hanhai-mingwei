import { fireEvent, render, screen } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { BuiltinAppVersions } from './builtin-app-versions';

const mockVersions = jest.fn();
const mockRollback = jest.fn();
const mockRollbackBuiltinApp = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/utils/date', () => ({
  formatDate: (time: number) => `date:${time}`,
}));
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchCanvasVersionList: (id: string) => mockVersions(id),
  useRollbackBuiltinApp: () => mockRollback(),
}));

// One built-in app, whose team's app runs the older of its two releases.
const App = {
  id: 'app-1',
  title: '制度问答',
  description: '',
  permission: 'team',
  can_release: true,
  active_version_id: 'version-old',
};
const Releases = [
  {
    id: 'version-new',
    title: '制度问答_new',
    release: true,
    create_time: 2000,
  },
  {
    id: 'version-old',
    title: '制度问答_old',
    release: true,
    create_time: 1000,
  },
];

function renderHistory() {
  return render(
    <TooltipProvider>
      <BuiltinAppVersions app={App} />
    </TooltipProvider>,
  );
}

// openHistory opens the history and reports the rows it listed.
function openHistory() {
  renderHistory();
  fireEvent.click(screen.getByTestId('builtin-app-versions-toggle'));
  return screen.getAllByTestId('builtin-app-version');
}

beforeEach(() => {
  jest.clearAllMocks();
  mockVersions.mockReturnValue({
    data: Releases,
    loading: false,
    isError: false,
  });
  mockRollback.mockReturnValue({
    rollingBack: false,
    rollbackBuiltinApp: mockRollbackBuiltinApp,
  });
});

describe('BuiltinAppVersions', () => {
  it('reads nothing until the history is opened', () => {
    renderHistory();

    expect(mockVersions).not.toHaveBeenCalled();
    expect(screen.queryByTestId('builtin-app-version-list')).toBeNull();
    fireEvent.click(screen.getByTestId('builtin-app-versions-toggle'));
    expect(mockVersions).toHaveBeenCalledWith('app-1');
    expect(screen.getAllByTestId('builtin-app-version')).toHaveLength(2);
  });

  it('marks the version the app runs and offers a rollback from the others', () => {
    const rows = openHistory();

    const current = screen.getAllByTestId('builtin-app-version-active');
    expect(current).toHaveLength(1);
    expect(current[0]).toHaveTextContent('apps.currentVersion');
    expect(rows[1]).toContainElement(current[0]);
    const rollbacks = screen.getAllByTestId('builtin-app-rollback');
    expect(rollbacks).toHaveLength(1);
    expect(rows[0]).toContainElement(rollbacks[0]);
    // Each row says when its version was released.
    expect(rows[0]).toHaveTextContent('date:2000');
    expect(rows[1]).toHaveTextContent('date:1000');
  });

  it('rolls the app back to the version picked once that is confirmed', () => {
    openHistory();

    fireEvent.click(screen.getByTestId('builtin-app-rollback'));
    // Opening the confirmation sends nothing.
    expect(mockRollbackBuiltinApp).not.toHaveBeenCalled();
    expect(screen.getByTestId('builtin-app-rollback-confirm')).toHaveTextContent(
      'apps.rollbackTitle',
    );
    fireEvent.click(screen.getByTestId('builtin-app-rollback-confirm-btn'));

    expect(mockRollbackBuiltinApp).toHaveBeenCalledTimes(1);
    expect(mockRollbackBuiltinApp).toHaveBeenCalledWith({
      appId: 'app-1',
      versionId: 'version-new',
    });
  });

  it('rolls nothing back when the confirmation is dismissed', () => {
    openHistory();

    fireEvent.click(screen.getByTestId('builtin-app-rollback'));
    fireEvent.click(screen.getByTestId('confirm-delete-dialog-cancel-btn'));

    expect(mockRollbackBuiltinApp).not.toHaveBeenCalled();
  });

  it('keeps the rollback busy until the server has answered', () => {
    mockRollback.mockReturnValue({
      rollingBack: true,
      rollbackBuiltinApp: mockRollbackBuiltinApp,
    });
    openHistory();

    const rollback = screen.getByTestId('builtin-app-rollback');
    expect(rollback).toBeDisabled();
    fireEvent.click(rollback);
    expect(screen.queryByTestId('builtin-app-rollback-confirm')).toBeNull();
  });

  it('says when the history could not be loaded', () => {
    mockVersions.mockReturnValue({
      data: undefined,
      loading: false,
      isError: true,
    });
    renderHistory();
    fireEvent.click(screen.getByTestId('builtin-app-versions-toggle'));

    expect(screen.getByTestId('builtin-app-versions-failed')).toHaveTextContent(
      'apps.versionHistoryFailed',
    );
  });

  it('says when the app has no released version', () => {
    mockVersions.mockReturnValue({
      data: [],
      loading: false,
      isError: false,
    });
    renderHistory();
    fireEvent.click(screen.getByTestId('builtin-app-versions-toggle'));

    expect(screen.getByTestId('builtin-app-versions-empty')).toHaveTextContent(
      'apps.versionHistoryEmpty',
    );
  });
});
