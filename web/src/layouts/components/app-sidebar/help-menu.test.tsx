import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, useLocation } from 'react-router';
import { HelpMenu } from './help-menu';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function LocationProbe() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname}</div>;
}

function renderHelpMenu() {
  return render(
    <MemoryRouter initialEntries={['/home']}>
      <HelpMenu />
      <LocationProbe />
    </MemoryRouter>,
  );
}

function openHelpMenu() {
  fireEvent.keyDown(screen.getByRole('button', { name: 'header.help' }), {
    key: 'ArrowDown',
  });
}

describe('HelpMenu', () => {
  it('routes the docs entry to the manual page', () => {
    renderHelpMenu();
    openHelpMenu();

    fireEvent.click(screen.getByText('sidebar.docs'));

    expect(screen.getByTestId('location')).toHaveTextContent('/manual');
  });

  it('always shows the fixed version', () => {
    renderHelpMenu();
    openHelpMenu();

    expect(screen.getByText('v1.0')).toBeInTheDocument();
  });

  it('has no community links', () => {
    renderHelpMenu();
    openHelpMenu();

    expect(screen.queryByText('header.discord')).toBeNull();
    expect(screen.queryByText('header.github')).toBeNull();
  });
});
