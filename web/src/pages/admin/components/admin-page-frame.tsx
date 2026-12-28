import Spotlight from '@/components/spotlight';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import type { ReactNode } from 'react';

export function AdminPageFrame({
  title,
  description,
  children,
}: {
  title: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <Card className="relative h-full min-w-0 overflow-hidden rounded-xl bg-transparent !shadow-none">
      <Spotlight />
      <div className="size-full min-w-0 overflow-x-hidden overflow-y-auto">
        <CardHeader as="header" className="p-5">
          <div className="flex min-h-10 items-center"><CardTitle as="h1">{title}</CardTitle></div>
          {description && <CardDescription>{description}</CardDescription>}
        </CardHeader>
        <CardContent className="min-w-0 p-5 pt-0">{children}</CardContent>
      </div>
    </Card>
  );
}