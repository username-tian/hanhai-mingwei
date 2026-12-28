import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

const mockUseFilesSidebarExtraItems = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/ee/hooks/use-files-sidebar-extra-items', () => ({
  useFilesSidebarExtraItems: () => mockUseFilesSidebarExtraItems(),
}));

import { FilesSidebar } from './index';

function renderSidebar(initialEntry: string) {
  const onCollapse = jest.fn();
  const onMenuSelect = jest.fn();
  const result = render(
    <MemoryRouter initialEntries={[initialEntry]}>
      <TooltipProvider>
        <FilesSidebar onCollapse={onCollapse} onMenuSelect={onMenuSelect} />
      </TooltipProvider>
    </MemoryRouter>,
  );
  return { ...result, onCollapse, onMenuSelect };
}

describe('FilesSidebar', () => {
  beforeEach(() => {
    mockUseFilesSidebarExtraItems.mockReset().mockReturnValue([]);
  });

  it('keeps All files selected inside folders, above My documents', () => {
    const { onMenuSelect } = renderSidebar('/files?folderId=folder-1');

    expect(screen.getByText('sidebar.library')).toBeInTheDocument();
    const links = screen.getAllByRole('link');
    expect(links).toHaveLength(2);
    const allFiles = screen.getByRole('link', {
      name: 'fileManager.allFiles',
    });
    expect(allFiles).toHaveAttribute('href', '/files');
    expect(allFiles).toHaveAttribute('aria-current', 'page');
    const myDocuments = screen.getByRole('link', {
      name: 'generatedDocument.title',
    });
    expect(myDocuments).toHaveAttribute('href', '/files/my-documents');
    expect(myDocuments).not.toHaveAttribute('aria-current');

    fireEvent.click(allFiles);
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
  });

  it('marks My documents selected on its own route', () => {
    const { onMenuSelect } = renderSidebar('/files/my-documents');

    expect(
      screen.getByRole('link', { name: 'fileManager.allFiles' }),
    ).not.toHaveAttribute('aria-current');
    const myDocuments = screen.getByRole('link', {
      name: 'generatedDocument.title',
    });
    expect(myDocuments).toHaveAttribute('aria-current', 'page');

    fireEvent.click(myDocuments);
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
  });

  it('inserts extra items after the built-in entries with exclusive active state', () => {
    mockUseFilesSidebarExtraItems.mockReturnValue([
      {
        key: 'extra',
        icon: <span aria-hidden />,
        label: 'Extra item',
        active: true,
        to: '/files?extra=1',
      },
    ]);
    const { onMenuSelect } = renderSidebar('/files?extra=1');

    const links = screen.getAllByRole('link');
    expect(links).toHaveLength(3);
    expect(links[0]).toHaveTextContent('fileManager.allFiles');
    expect(links[0]).not.toHaveAttribute('aria-current');
    expect(links[1]).toHaveTextContent('generatedDocument.title');
    expect(links[1]).not.toHaveAttribute('aria-current');
    expect(links[2]).toHaveTextContent('Extra item');
    expect(links[2]).toHaveAttribute('aria-current', 'page');

    fireEvent.click(links[2]);
    expect(onMenuSelect).toHaveBeenCalledTimes(1);
  });

  it('does not mark All files active on the Skills route', () => {
    renderSidebar('/files/skills');

    expect(
      screen.getByRole('link', { name: 'fileManager.allFiles' }),
    ).not.toHaveAttribute('aria-current');
  });

  it('renders a working collapse control in the header', () => {
    const { onCollapse } = renderSidebar('/files');

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(onCollapse).toHaveBeenCalledTimes(1);
  });
});
