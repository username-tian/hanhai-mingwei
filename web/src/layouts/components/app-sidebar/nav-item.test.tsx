import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { LucidePlug } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Link, MemoryRouter, Navigate, Route, Routes, useLocation } from 'react-router';
import { CollapsibleNavGroup, NavItemLink } from './nav-item';
import { NavItemKey, NavItems, rememberBuiltinHomeCanvasId } from './navigation';
import { McpIcon, ModelIcon } from './nav-icons';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

let mockCollapsed = false;

beforeEach(() => {
  mockCollapsed = false;
});
jest.mock('./use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({ collapsed: mockCollapsed }),
}));

jest.mock('@/ee/hooks/use-visible-integration-children', () => ({
  useVisibleIntegrationChildren: (items: unknown[]) => items,
}));

jest.mock('@/hooks/use-module-access', () => ({
  useModuleAccess: () => ({ canUse: () => true }),
}));

const Children = [
  {
    key: 'model',
    path: '/integrations/model',
    labelKey: 'Model',
    icon: ModelIcon,
  },
  { key: 'mcp', path: '/integrations/mcp', labelKey: 'MCP', icon: McpIcon },
];

function renderGroup(initialPath: string) {
  return render(
    <MemoryRouter initialEntries={[initialPath]}>
      <TooltipProvider>
        <CollapsibleNavGroup
          id="integrations-nav-children"
          labelKey="Integrations"
          icon={LucidePlug}
          items={Children}
        />
        <Link to="/">Outside</Link>
        <Link to="/integrations/model">Model page</Link>
        <Link to="/integrations/mcp">MCP page</Link>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('CollapsibleNavGroup children', () => {
  it('renders each child with its own icon', () => {
    renderGroup('/integrations/model');

    expect(
      screen
        .getByRole('link', { name: 'MCP' })
        .querySelector('use[xlink\\:href="#icon-mcp"]'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'MCP' }).querySelector('svg'),
    ).toHaveClass('size-4', 'scale-[1.2]');
    expect(
      screen
        .getByRole('link', { name: 'Model' })
        .querySelector('use[xlink\\:href="#icon-models"]'),
    ).toBeInTheDocument();
  });

  it('aligns the child highlight with the parent icon when expanded', () => {
    renderGroup('/integrations/model');

    expect(document.getElementById('integrations-nav-children')).toHaveClass(
      'md:ps-2.5',
    );
  });

  it('shows only icons when the sidebar is collapsed', () => {
    mockCollapsed = true;
    renderGroup('/integrations/model');

    expect(
      screen
        .getByRole('link', { name: 'Model' })
        .querySelector('use[xlink\\:href="#icon-models"]'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'MCP' }).querySelector('use'),
    ).toBeInTheDocument();
    expect(
      document.getElementById('integrations-nav-children'),
    ).not.toHaveClass('md:ps-2.5');
  });
});

describe('CollapsibleNavGroup', () => {
  it('expands after navigating to another child even when manually collapsed', () => {
    renderGroup('/integrations/model');

    const group = screen.getByRole('button', { name: 'Integrations' });
    expect(group).toHaveAttribute('aria-expanded', 'true');

    fireEvent.click(group);
    expect(group).toHaveAttribute('aria-expanded', 'false');
    expect(screen.queryByRole('link', { name: 'MCP' })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('link', { name: 'MCP page' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('link', { name: 'MCP' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  it('expands when entering a child route and preserves expansion when leaving it', () => {
    renderGroup('/');

    const group = screen.getByRole('button', { name: 'Integrations' });
    expect(group).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(screen.getByRole('link', { name: 'Model page' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');

    fireEvent.click(screen.getByRole('link', { name: 'Outside' }));
    expect(group).toHaveAttribute('aria-expanded', 'true');
  });
});

function CurrentUrl() {
  const location = useLocation();
  return <div data-testid="nav-current-url">{location.pathname + location.search}</div>;
}

it('does not reopen or clear a conversation when the active assistant entry is clicked', () => {
  rememberBuiltinHomeCanvasId('repeat-test-home');
  const item = NavItems.find((item) => item.key === NavItemKey.Assistant)!;
  const current = '/agent/repeat-test-home/explore?sessionId=test-existing';
  render(
    <MemoryRouter initialEntries={[current]}>
      <TooltipProvider>
        <NavItemLink item={item} />
        <CurrentUrl />
      </TooltipProvider>
    </MemoryRouter>,
  );
  const link = screen.getByRole('link', { name: 'sidebar.assistant' });
  expect(link).toHaveAttribute('aria-current', 'page');
  fireEvent.click(link, { button: 0 });
  expect(screen.getByTestId('nav-current-url')).toHaveTextContent(current);
});

it('still opens Assistant from another workspace page', () => {
  const item = NavItems.find((item) => item.key === NavItemKey.Assistant)!;
  render(
    <MemoryRouter initialEntries={['/team']}>
      <TooltipProvider>
        <NavItemLink item={item} />
        <CurrentUrl />
      </TooltipProvider>
    </MemoryRouter>,
  );
  fireEvent.click(screen.getByRole('link', { name: 'sidebar.assistant' }), { button: 0 });
  expect(screen.getByTestId('nav-current-url')).toHaveTextContent(/^\/assistant$/);
});

// The entry page remembers the built-in canvas before it redirects there.
function AssistantEntry() {
  useEffect(() => {
    rememberBuiltinHomeCanvasId('typed-home');
  }, []);
  return <Navigate replace to="/agent/typed-home/explore" />;
}

function ConversationBeingTyped() {
  const [text, setText] = useState('');
  return (
    <textarea
      aria-label="composer"
      value={text}
      onChange={(event) => setText(event.target.value)}
    />
  );
}

it('keeps what is being typed in the assistant when its entry is clicked again', async () => {
  const item = NavItems.find((item) => item.key === NavItemKey.Assistant)!;
  render(
    <MemoryRouter initialEntries={['/team']}>
      <TooltipProvider>
        <NavItemLink item={item} />
        <Routes>
          <Route path="/team" element={<span>Team page</span>} />
          <Route path="/assistant" element={<AssistantEntry />} />
          <Route
            path="/agent/:id/explore"
            element={<ConversationBeingTyped />}
          />
        </Routes>
      </TooltipProvider>
    </MemoryRouter>,
  );
  const link = screen.getByRole('link', { name: 'sidebar.assistant' });

  // The first click enters the assistant; the second one changes nothing.
  expect(link).not.toHaveAttribute('aria-current');
  fireEvent.click(link, { button: 0 });
  const composer = await screen.findByLabelText('composer');
  expect(link).toHaveAttribute('aria-current', 'page');

  fireEvent.change(composer, { target: { value: '帮我总结这份制度' } });
  fireEvent.click(link, { button: 0 });

  expect(screen.getByLabelText('composer')).toHaveValue('帮我总结这份制度');
});
