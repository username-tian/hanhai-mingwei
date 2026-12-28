import { useCallback } from 'react';

export function useOpenDocument() {
  const openDocument = useCallback(() => {
    window.open(
      '/manual',
      '_blank',
    );
  }, []);

  return openDocument;
}
