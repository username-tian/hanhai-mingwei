import type { HanhaiMingweiNodeType } from '@/interfaces/database/agent';
import { PropsWithChildren } from 'react';

type ParserFormContentProps = PropsWithChildren<{
  node?: HanhaiMingweiNodeType;
}>;

export function ParserFormContent({ children }: ParserFormContentProps) {
  return children;
}
