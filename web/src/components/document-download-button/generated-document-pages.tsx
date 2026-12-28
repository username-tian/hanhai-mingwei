/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { useAuthenticatedImageUrl } from '@/components/image';
import { Skeleton } from '@/components/ui/skeleton';
import { GeneratedDocumentPage } from '@/interfaces/database/generated-document';
import { cn } from '@/lib/utils';
import { ImageOff } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { PhotoProvider, PhotoView } from 'react-photo-view';

interface GeneratedDocumentPagesProps {
  pages: GeneratedDocumentPage[];
  /** `slides` pages are wide, a document's are tall. */
  kind?: string;
  /** Smaller thumbnails: the card sits under a chat message. */
  compact?: boolean;
  /** `strip` scrolls sideways under a message; `grid` wraps, for a preview
   *  that has the page to itself. */
  layout?: 'strip' | 'grid';
}

// A page is asked for this far outside the strip, so that scrolling it does
// not show empty boxes; a page never scrolled to is never asked for.
const LazyMargin = '400px';

// Slides are 16:9 and a text document's pages are A4, when the document
// service did not measure them.
const SlideAspect = '16 / 9';
const DocumentAspect = '210 / 297';

/** Whether an element has been in the viewport yet. It stays true once it has
 *  been: what was loaded for it should not be taken away when it scrolls out.
 *  Where nothing can observe the viewport every element counts as seen. */
function useOnceVisible<T extends Element>(margin: string) {
  const ref = useRef<T>(null);
  const [seen, setSeen] = useState(
    () => typeof IntersectionObserver === 'undefined',
  );

  useEffect(() => {
    const element = ref.current;
    if (seen || !element || typeof IntersectionObserver === 'undefined') {
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setSeen(true);
          observer.disconnect();
        }
      },
      { rootMargin: margin },
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [margin, seen]);

  return { ref, seen };
}

function PageThumbnail({
  page,
  isSlide,
  className,
}: {
  page: GeneratedDocumentPage;
  isSlide: boolean;
  className?: string;
}) {
  const { t } = useTranslation();
  const { ref, seen } = useOnceVisible<HTMLDivElement>(LazyMargin);
  const { src, status } = useAuthenticatedImageUrl(seen ? page.url : null);
  const aspectRatio =
    page.width && page.height
      ? `${page.width} / ${page.height}`
      : isSlide
        ? SlideAspect
        : DocumentAspect;
  // A thumbnail is as wide as its box and keeps the page's proportions.
  const boxClassName = cn(
    'relative min-w-0 overflow-hidden rounded-md border border-border-normal bg-bg-paper',
    className,
  );
  const style = { aspectRatio };
  const label = t('generatedDocument.pageNumber', { page: page.index });

  if (!seen || status === 'loading') {
    return (
      <div ref={ref} className={boxClassName} style={style}>
        <Skeleton className="size-full" />
      </div>
    );
  }

  if (status === 'error' || !src) {
    return (
      <div
        ref={ref}
        className={cn(
          boxClassName,
          'flex items-center justify-center text-text-disabled',
        )}
        style={style}
        title={t('generatedDocument.previewFailed')}
      >
        <ImageOff className="size-5" />
      </div>
    );
  }

  return (
    <PhotoView src={src}>
      <div ref={ref} className={boxClassName} style={style} title={label}>
        <img
          src={src}
          alt={label}
          className="size-full cursor-zoom-in object-cover"
        />
      </div>
    </PhotoView>
  );
}

/** The pages of a finished document as thumbnails, each read from the preview
 *  route when it comes near the viewport, and zoomable on click. A page the
 *  document service could not take a picture of has no image to show: it is
 *  left out, and nothing broken is drawn in its place. */
export function GeneratedDocumentPages({
  pages,
  kind,
  compact = false,
  layout = 'strip',
}: GeneratedDocumentPagesProps) {
  const shown = pages.filter((page) => page.url);
  if (shown.length === 0) {
    return null;
  }
  const isSlide = kind === 'slides';

  return (
    <PhotoProvider>
      <div
        className={cn(
          layout === 'grid'
            ? 'grid grid-cols-2 gap-3 sm:grid-cols-3'
            : 'flex gap-2 overflow-x-auto pb-1',
        )}
        data-testid="generated-document-pages"
      >
        {shown.map((page) => (
          <PageThumbnail
            key={page.index}
            page={page}
            isSlide={isSlide}
            className={
              layout === 'grid'
                ? 'w-full'
                : cn('shrink-0', compact ? 'h-28' : 'h-48')
            }
          />
        ))}
      </div>
    </PhotoProvider>
  );
}
