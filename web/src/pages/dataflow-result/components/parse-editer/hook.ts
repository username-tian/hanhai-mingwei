import { useCallback, useRef, useState } from 'react';
import { IJsonContainerProps, IObjContainerProps } from './interface';

export const useParserInit = ({
  initialValue,
}: {
  initialValue:
    | IJsonContainerProps['initialValue']
    | IObjContainerProps['initialValue'];
}) => {
  // Edits belong to this parser result only. Switching documents must
  // never present the previous document's text, even for a single render.
  const [edit, setEdit] = useState<{ source: typeof initialValue; index: number }>();
  const setActiveEditIndex = useCallback((index?: number) => {
    setEdit(index === undefined ? undefined : { source: initialValue, index });
  }, [initialValue]);
  const editDivRef = useRef<HTMLDivElement>(null);

  return {
    content: initialValue,
    activeEditIndex: edit?.source === initialValue ? edit.index : undefined,
    setActiveEditIndex,
    editDivRef,
  };
};
