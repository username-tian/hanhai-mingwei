import { fireEvent, render, screen } from '@testing-library/react';
import dayjs from 'dayjs';
import { ComponentProps } from 'react';
import { createPortal } from 'react-dom';
import { TooltipProvider } from '@/components/ui/tooltip';
import { HomeCard } from './home-card';

const update_time = 1700000000000;
const release_time = 1700000001000;

function renderRows(
  data: Partial<ComponentProps<typeof HomeCard>['data']> = {},
) {
  render(
    <TooltipProvider>
      <HomeCard
        data={{ name: '知识库', update_time, release_time, ...data }}
        moreDropdown={<span>more</span>}
        extra={<span>2 个文件</span>}
      />
    </TooltipProvider>,
  );
  const content = screen.getByTestId('agent-name').closest('header')!
    .nextElementSibling!.firstElementChild!;
  return Array.from(content.children);
}

describe('HomeCard', () => {
  it('lays out title, description and meta on fixed rows', () => {
    const rows = renderRows({ description: '团队共享资料' });

    expect(screen.getByTestId('agent-name')).toHaveTextContent('知识库');
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent('团队共享资料');
    // extra, update time and the release label share one meta row.
    expect(rows[1]).toHaveTextContent('2 个文件');
    expect(rows[1]).toHaveTextContent(
      dayjs(update_time).format('YYYY-MM-DD HH:mm:ss'),
    );
    expect(rows[1]).toHaveTextContent(
      `flow.publishedAt: ${dayjs(release_time).format('YYYY-MM-DD HH:mm:ss')}`,
    );
  });

  it('keeps the description row when the description is empty', () => {
    const rows = renderRows();

    expect(rows).toHaveLength(2);
    expect(rows[0]).toBeEmptyDOMElement();
    expect(rows[0]).toHaveClass('min-h-6');
    expect(rows[1]).toHaveTextContent('2 个文件');
  });
});

test('opens a focused card with Enter or Space without handling child controls', () => {
  const onClick = jest.fn();
  render(
    <TooltipProvider>
      <HomeCard
        data={{ name: 'Knowledge base' }}
        onClick={onClick}
        moreDropdown={<button type="button">Actions</button>}
      />
    </TooltipProvider>,
  );
  const card = screen.getByRole('article');
  fireEvent.keyDown(card, { key: 'Enter' });
  fireEvent.keyDown(card, { key: ' ' });
  fireEvent.keyDown(card, { key: 'Enter', repeat: true });
  fireEvent.keyDown(screen.getByRole('button', { name: 'Actions' }), { key: 'Enter' });
  expect(onClick).toHaveBeenCalledTimes(2);
});

// A dialog or a menu opened from the card is drawn outside it in the document
// (a portal) but is inside it in the component tree, so its clicks reach the
// card's handler. Such a click must not open the card.
test('does not open the card from a click inside a dialog opened from it', () => {
  const onClick = jest.fn();
  function SharingDialog() {
    return createPortal(
      <div role="dialog">
        <button type="button">发布范围</button>
      </div>,
      document.body,
    );
  }
  render(
    <TooltipProvider>
      <HomeCard
        data={{ name: 'Knowledge base' }}
        onClick={onClick}
        moreDropdown={<SharingDialog />}
      />
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole('button', { name: '发布范围' }));
  expect(onClick).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('article'));
  expect(onClick).toHaveBeenCalledTimes(1);
});
