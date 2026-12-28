import i18n from '@/locales/config';
import { TooltipProvider } from '@/components/ui/tooltip';
import { TemplateCardLayout } from '@/constants/template-card';
import { fireEvent, render, screen } from '@testing-library/react';
import { TemplateCard } from './template-card';

// The button label follows the UI language (Chinese by default), so resolve
// the expected copy through i18n instead of pinning English text.
const useLabel = () => i18n.t('flow.useTemplate');

describe('TemplateCard', () => {
  it('anchors Use to the card bottom when the description is missing', () => {
    render(
      <TooltipProvider>
        <TemplateCard
          name="Template without description"
          onUse={jest.fn()}
          layout={TemplateCardLayout.FooterAction}
        />
      </TooltipProvider>,
    );

    const useButtonContainer = screen.getByRole('button', {
      name: useLabel(),
    }).parentElement;
    expect(useButtonContainer).toHaveClass('absolute', 'bottom-4');
    expect(useButtonContainer?.closest('article')).toHaveClass('relative');
  });

  it('clamps descriptions to three lines and shows overflow in a tooltip', async () => {
    const description =
      'A long template description that should use at most three lines and remain available in a tooltip.';
    render(
      <TooltipProvider>
        <TemplateCard
          name="Template"
          description={description}
          onUse={jest.fn()}
          layout={TemplateCardLayout.FooterAction}
        />
      </TooltipProvider>,
    );

    const descriptionElement = screen.getByText(description);
    expect(descriptionElement).toHaveClass('line-clamp-3');
    expect(descriptionElement).not.toHaveClass('min-h-18');

    const useButton = screen.getByRole('button', { name: useLabel() });
    expect(useButton).toHaveClass('h-8', 'w-28');

    const useButtonContainer = useButton.parentElement;
    expect(useButtonContainer).toHaveClass(
      'absolute',
      'bottom-4',
      'pointer-events-none',
    );
    expect(useButtonContainer?.closest('article')).toHaveClass('relative');
    expect(useButtonContainer).not.toHaveClass('pt-3');

    Object.defineProperty(descriptionElement, 'scrollHeight', {
      configurable: true,
      value: 160,
    });
    Object.defineProperty(descriptionElement, 'clientHeight', {
      configurable: true,
      value: 60,
    });
    fireEvent.focus(descriptionElement);

    expect(await screen.findByRole('tooltip')).toHaveTextContent(description);
  });
});
