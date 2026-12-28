import { act, render, screen } from '@testing-library/react';
import { GeneratedDocumentPages } from '../generated-document-pages';

jest.mock(
  'react-i18next',
  () => require('../test-support/translate').zhTranslation,
);

jest.mock('@/components/image', () => ({
  useAuthenticatedImageUrl: jest.fn((url: string | null) => ({
    src: url ?? '',
    status: url ? 'ready' : 'loading',
  })),
}));

jest.mock('react-photo-view', () => ({
  PhotoProvider: ({ children }: { children?: React.ReactNode }) => children,
  PhotoView: ({ children }: { children?: React.ReactNode }) => children,
}));

const image = jest.requireMock('@/components/image');

const page = (index: number) => ({
  index,
  url: `/api/v1/generated-documents/doc-1/pages/${index}`,
});

type Watching = {
  target: Element;
  watcher: Watcher;
  report(isIntersecting: boolean): void;
};

// Stands in for the browser's watcher of the viewport: a test says what is
// in view.
let watching: Watching[] = [];
class Watcher {
  readonly root = null;
  readonly rootMargin = '';
  readonly thresholds = [];

  constructor(private readonly callback: IntersectionObserverCallback) {}

  observe(target: Element) {
    watching.push({
      target,
      watcher: this,
      report: (isIntersecting: boolean) => {
        this.callback(
          [{ isIntersecting, target } as IntersectionObserverEntry],
          this as unknown as IntersectionObserver,
        );
      },
    });
  }

  unobserve(target: Element) {
    watching = watching.filter((one) => one.target !== target);
  }

  disconnect() {
    watching = watching.filter((one) => one.watcher !== this);
  }

  takeRecords() {
    return [];
  }
}

const pagesAskedFor = () =>
  image.useAuthenticatedImageUrl.mock.calls
    .map(([url]: [string | null]) => url)
    .filter(Boolean);

// The pages being watched, in the order they are drawn.
const watchedPages = () => watching.map((one) => one.target);

// Says that what is watched has come into view.
const comeIntoView = (...targets: Array<Element | undefined>) =>
  act(() => {
    targets.forEach((target) =>
      watching.find((one) => one.target === target)?.report(true),
    );
  });

beforeEach(() => {
  watching = [];
  jest.clearAllMocks();
  image.useAuthenticatedImageUrl.mockImplementation((url: string | null) => ({
    src: url ?? '',
    status: url ? 'ready' : 'loading',
  }));
  global.IntersectionObserver =
    Watcher as unknown as typeof IntersectionObserver;
});

describe('GeneratedDocumentPages', () => {
  it('says of each page which it is', () => {
    render(<GeneratedDocumentPages pages={[page(1), page(2), page(3)]} />);

    // Nothing is in view yet, so no page is asked for.
    expect(pagesAskedFor()).toEqual([]);
    const [first, , third] = watchedPages();

    comeIntoView(first, third);

    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 3 页')).toBeInTheDocument();
    expect(screen.queryByAltText('第 2 页')).not.toBeInTheDocument();
  });

  it('asks for a page only once it is near the viewport', () => {
    render(<GeneratedDocumentPages pages={[page(1), page(2), page(3)]} />);

    expect(watchedPages()).toHaveLength(3);
    expect(pagesAskedFor()).toEqual([]);
    const [, second] = watchedPages();

    comeIntoView(second);

    expect(pagesAskedFor()).toEqual([
      '/api/v1/generated-documents/doc-1/pages/2',
    ]);
    expect(screen.getByAltText('第 2 页')).toBeInTheDocument();
  });

  it('keeps a page it has shown, and watches it no more', () => {
    render(<GeneratedDocumentPages pages={[page(1), page(2)]} />);
    const [first, second] = watchedPages();

    comeIntoView(first);

    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    // Asked for once: what was loaded for it is not taken away when it
    // leaves the viewport.
    expect(pagesAskedFor()).toEqual([
      '/api/v1/generated-documents/doc-1/pages/1',
    ]);
    expect(watchedPages()).toEqual([second]);
  });

  it('asks for every page at once where nothing can watch the viewport', () => {
    global.IntersectionObserver =
      undefined as unknown as typeof IntersectionObserver;

    render(<GeneratedDocumentPages pages={[page(1), page(2)]} />);

    expect(pagesAskedFor()).toEqual([
      '/api/v1/generated-documents/doc-1/pages/1',
      '/api/v1/generated-documents/doc-1/pages/2',
    ]);
    expect(screen.getByAltText('第 2 页')).toBeInTheDocument();
  });

  it('says of a page that could not be shown that it could not, and shows the others', () => {
    image.useAuthenticatedImageUrl.mockImplementation((url: string | null) => {
      const failed = url?.endsWith('/pages/2');
      return {
        src: failed ? '' : (url ?? ''),
        status: failed ? 'error' : 'ready',
      };
    });

    render(<GeneratedDocumentPages pages={[page(1), page(2), page(3)]} />);

    comeIntoView(...watchedPages());

    expect(screen.getByTitle('预览加载失败')).toBeInTheDocument();
    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 3 页')).toBeInTheDocument();
  });

  it('shows nothing of a document without pages', () => {
    const { container } = render(<GeneratedDocumentPages pages={[]} />);

    expect(container).toBeEmptyDOMElement();
  });

  // A page the document service could not take a picture of: nothing broken
  // is drawn in its place, and nothing is asked for it.
  it('leaves out a page that has no picture to show', () => {
    render(
      <GeneratedDocumentPages
        pages={[page(1), { index: 2, url: '' }, page(3)]}
      />,
    );

    comeIntoView(...watchedPages());

    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 3 页')).toBeInTheDocument();
    expect(screen.queryByAltText('第 2 页')).not.toBeInTheDocument();
    expect(screen.queryByTitle('预览加载失败')).not.toBeInTheDocument();
    expect(pagesAskedFor()).toEqual([
      '/api/v1/generated-documents/doc-1/pages/1',
      '/api/v1/generated-documents/doc-1/pages/3',
    ]);
  });

  it('shows nothing when no page has a picture', () => {
    const { container } = render(
      <GeneratedDocumentPages pages={[{ index: 1, url: '' }]} />,
    );

    expect(container).toBeEmptyDOMElement();
  });

  it('asks for a page that is added after the others were shown', () => {
    const { rerender } = render(<GeneratedDocumentPages pages={[page(1)]} />);

    comeIntoView(...watchedPages());
    rerender(<GeneratedDocumentPages pages={[page(1), page(2)]} />);
    comeIntoView(...watchedPages());

    expect(screen.getByAltText('第 1 页')).toBeInTheDocument();
    expect(screen.getByAltText('第 2 页')).toBeInTheDocument();
  });
});
