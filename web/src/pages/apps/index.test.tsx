import { fireEvent, render, screen } from '@testing-library/react';
import {
  MemoryRouter,
  Route,
  Routes,
  useParams,
} from 'react-router';
import AppsPage from './index';

const mockApps = jest.fn();
const mockRefetch = jest.fn();
const mockPublish = jest.fn();
const mockPublishBuiltinApp = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/routes', () => ({
  Routes: { AgentExplore: '/agent/:id/explore' },
}));
jest.mock('@/components/ui/spin', () => ({ Spin: () => <span>Loading</span> }));
jest.mock('@/utils/date', () => ({
  formatDate: (time: number) => `date:${time}`,
}));
jest.mock('@/hooks/use-agent-request', () => ({
  useFetchBuiltinApps: () => mockApps(),
  usePublishBuiltinApp: () => mockPublish(),
}));
jest.mock('./builtin-app-versions', () => ({
  BuiltinAppVersions: () => <div data-testid="builtin-app-versions" />,
}));

// cardOf is the card of the app titled title.
function cardOf(title: string) {
  return screen.getByText(title).closest('li');
}

// One app the signed-in user may release, and one they may not.
function mockAppsForAReleaser() {
  mockApps.mockReturnValue({
    data: [
      {
        id: 'app-1',
        title: '制度问答',
        description: '依据制度原文回答',
        can_release: true,
      },
      { id: 'app-2', title: '资料总结', description: '提炼要点' },
    ],
    loading: false,
    refetch: mockRefetch,
  });
}

function Conversation() {
  const { id } = useParams();
  return <div data-testid="conversation">{id}</div>;
}

function renderAppsPage() {
  return render(
    <MemoryRouter initialEntries={['/apps']}>
      <Routes>
        <Route path="/apps" element={<AppsPage />} />
        <Route path="/agent/:id/explore" element={<Conversation />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe('AppsPage', () => {
  beforeEach(() => {
    mockApps.mockReset();
    mockRefetch.mockReset();
    mockPublish.mockReset();
    mockPublishBuiltinApp.mockReset();
    // By default nobody is releasing anything.
    mockPublish.mockReturnValue({
      releasing: false,
      publishBuiltinApp: mockPublishBuiltinApp,
    });
    localStorage.clear();
  });

  it('lists the built-in apps and opens one in its conversation', () => {
    mockApps.mockReturnValue({
      data: [
        { id: 'app-1', title: '制度问答', description: '依据制度原文回答' },
        { id: 'app-2', title: '资料总结', description: '提炼要点' },
      ],
      loading: false,
      refetch: mockRefetch,
    });
    renderAppsPage();

    expect(screen.getAllByTestId('builtin-app-card')).toHaveLength(2);
    expect(screen.getByText('制度问答')).toBeInTheDocument();
    // The apps' canvases are remembered, so they are not taken for the home
    // assistant once they are opened.
    expect(
      JSON.parse(localStorage.getItem('builtin-app-canvas-ids') ?? 'null'),
    ).toEqual(['app-1', 'app-2']);

    fireEvent.click(screen.getAllByTestId('builtin-app-start')[1]);

    expect(screen.getByTestId('conversation')).toHaveTextContent('app-2');
    expect(screen.queryByTestId('builtin-app-card')).toBeNull();
  });

  it('shows who may use each app and when it was published', () => {
    mockApps.mockReturnValue({
      data: [
        {
          id: 'app-1',
          title: '制度问答',
          description: '依据制度原文回答',
          permission: 'team',
          release_time: 1766100000000,
        },
        {
          id: 'app-2',
          title: '资料总结',
          description: '提炼要点',
          permission: 'team',
        },
        {
          id: 'app-3',
          title: '报告起草',
          description: '起草报告',
          permission: 'me',
        },
      ],
      loading: false,
      refetch: mockRefetch,
    });
    renderAppsPage();

    const access = screen.getAllByTestId('builtin-app-access');
    expect(access).toHaveLength(3);
    // The team grant is stated only for what the server reports as the team's.
    expect(access[0]).toHaveTextContent('apps.grantTeam');
    expect(access[1]).toHaveTextContent('apps.grantTeam');
    expect(access[2]).not.toHaveTextContent('apps.grantTeam');
    // Only an app with a published version carries its release time.
    expect(access[0]).toHaveTextContent(
      'flow.publishedAt: date:1766100000000',
    );
    expect(access[1]).not.toHaveTextContent('flow.publishedAt');
    expect(access[2]).not.toHaveTextContent('flow.publishedAt');
  });

  it('says so and offers a retry when the apps cannot be loaded', () => {
    mockApps.mockReturnValue({ data: [], loading: false, refetch: mockRefetch });
    renderAppsPage();

    expect(screen.getByText('apps.loadFailed')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'explore.home.retry' }));
    // Read again as the list is read, with nothing of the click handed over.
    expect(mockRefetch).toHaveBeenCalledWith();
  });

  it('offers the release action to whoever may release, and to nobody else', () => {
    mockAppsForAReleaser();
    renderAppsPage();

    const release = screen.getAllByTestId('builtin-app-release');
    expect(release).toHaveLength(1);
    expect(release[0]).toHaveTextContent('apps.release');
    // The action sits on the card of the app it releases.
    expect(cardOf('制度问答')).toContainElement(release[0]);
    expect(cardOf('资料总结')).not.toContainElement(release[0]);
    // Both apps still open in their conversation.
    expect(screen.getAllByTestId('builtin-app-start')).toHaveLength(2);
  });

  it('offers the version history to whoever may release, and to nobody else', () => {
    mockAppsForAReleaser();
    renderAppsPage();

    const history = screen.getAllByTestId('builtin-app-versions');
    expect(history).toHaveLength(1);
    expect(cardOf('制度问答')).toContainElement(history[0]);
    expect(cardOf('资料总结')).not.toContainElement(history[0]);
  });

  it('releases the app it was clicked for', () => {
    mockAppsForAReleaser();
    renderAppsPage();

    fireEvent.click(screen.getByTestId('builtin-app-release'));

    expect(mockPublishBuiltinApp).toHaveBeenCalledTimes(1);
    expect(mockPublishBuiltinApp).toHaveBeenCalledWith({ appId: 'app-1' });
  });

  it('keeps the release action busy until the server has answered', () => {
    mockAppsForAReleaser();
    mockPublish.mockReturnValue({
      releasing: true,
      publishBuiltinApp: mockPublishBuiltinApp,
    });
    renderAppsPage();

    const release = screen.getByTestId('builtin-app-release');
    expect(release).toBeDisabled();
    fireEvent.click(release);
    expect(mockPublishBuiltinApp).not.toHaveBeenCalled();
  });
});
