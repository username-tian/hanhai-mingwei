import i18n from '@/locales/config';
import { render, screen } from '@testing-library/react';
import { TemplateGrid } from './template-grid';

jest.mock('@/components/ui/skeleton', () => ({
  CardSkeleton: () => <div data-testid="card-skeleton" />,
}));

// The status text follows the UI language (Chinese by default), so resolve
// the expected copy through i18n instead of pinning English text.
const loadingText = () => i18n.t('home.loading');
const emptyText = () => i18n.t('home.noTemplates');

describe('TemplateGrid', () => {
  it('uses equal-height rows without an extra bottom spacer row', () => {
    const { container } = render(
      <TemplateGrid loading={false} isEmpty={false}>
        <div>Template card</div>
      </TemplateGrid>,
    );

    const grid = container.firstElementChild;
    expect(grid).toHaveClass('auto-rows-fr');
    expect(grid?.childElementCount).toBe(1);
  });

  it('shows card skeletons instead of the empty state while loading', () => {
    render(
      <TemplateGrid loading isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getAllByTestId('card-skeleton')).toHaveLength(6);
    expect(screen.getByRole('status')).toHaveTextContent(loadingText());
    expect(screen.queryByText(emptyText())).not.toBeInTheDocument();
    expect(screen.queryByText('Template card')).not.toBeInTheDocument();
  });

  it('shows the empty state only after loading finishes', () => {
    render(
      <TemplateGrid loading={false} isEmpty>
        <div>Template card</div>
      </TemplateGrid>,
    );

    expect(screen.getByRole('status')).toHaveTextContent(emptyText());
    expect(screen.queryByTestId('card-skeleton')).not.toBeInTheDocument();
  });
});
