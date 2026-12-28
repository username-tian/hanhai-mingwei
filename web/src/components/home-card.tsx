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

import { HanhaiMingweiAvatar } from '@/components/hanhai-mingwei-avatar';
import { TruncatedText } from '@/components/truncated-text';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { formatDate } from '@/utils/date';
import { cn } from '@/lib/utils';
import { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';

interface IProps {
  data: {
    name: string;
    description?: string;
    avatar?: string;
    update_time?: string | number;
    release_time?: number;
  };
  onClick?: () => void;
  moreDropdown: React.ReactNode;
  sharedBadge?: ReactNode;
  icon?: React.ReactNode;
  testId?: string;
  extra?: ReactNode;
  descriptionClassName?: string;
  contentClassName?: string;
  className?: string;
}

function Time({ time }: { time: string | number | undefined }) {
  return <span className="truncate">{formatDate(time)}</span>;
}

export function HomeCard({
  data,
  onClick,
  moreDropdown,
  sharedBadge,
  icon,
  testId,
  extra,
  descriptionClassName,
  contentClassName,
  className,
}: IProps) {
  const { t } = useTranslation();

  return (
    <Card
      as="article"
      data-testid={testId}
      data-agent-name={data.name}
      onClick={(event) => {
        // A menu or a dialog opened from this card is drawn over the page:
        // outside the card in the document, inside it here. A click in it is
        // a click there, not one on the card.
        if (!event.currentTarget.contains(event.target as Node)) {
          return;
        }
        onClick?.();
      }}
      onKeyDown={(event) => {
        if (
          onClick &&
          event.target === event.currentTarget &&
          !event.repeat &&
          (event.key === 'Enter' || event.key === ' ')
        ) {
          event.preventDefault();
          onClick();
        }
      }}
      tabIndex={onClick ? 0 : undefined}
      className={cn(
        'rounded-xl px-2.5 py-4 flex gap-2 items-start group h-full w-full',
        onClick && 'hover:shadow-md cursor-pointer',
        className,
      )}
    >
      <div>
        <HanhaiMingweiAvatar
          className="w-[32px] h-[32px]"
          avatar={data.avatar}
          name={data.name}
        />
      </div>

      <div className="flex-1 w-0">
        <CardHeader
          as="header"
          className="p-0 flex-1 flex flex-row items-center gap-2 space-y-0"
        >
          <CardTitle className="flex-1 inline-flex w-0 me-auto">
            <TruncatedText
              as="h3"
              className="flex-1 truncate text-base font-bold leading-snug"
              testId="agent-name"
              tooltip={data.name}
            >
              {data.name}
            </TruncatedText>

            {icon}
          </CardTitle>

          <div>{moreDropdown}</div>
        </CardHeader>

        <CardContent className="p-0">
          {/* Fixed rows keep every card in a grid row the same height. */}
          <div
            className={cn('mt-1 flex min-w-0 flex-col gap-1', contentClassName)}
          >
            <TruncatedText
              className={cn(
                'min-h-6 whitespace-nowrap overflow-hidden text-ellipsis',
                descriptionClassName,
              )}
              tooltip={data.description}
            >
              {data.description}
            </TruncatedText>
            <div className="flex min-w-0 items-center gap-2">
              <div className="min-w-[30%] flex-1">{extra}</div>
              <div className="flex min-w-0 items-center gap-2 text-sm text-text-secondary">
                {data.update_time ? (
                  <Time time={data.update_time}></Time>
                ) : null}
                {data.release_time ? (
                  <span className="whitespace-nowrap truncate">
                    {t('flow.publishedAt')}: {formatDate(data.release_time)}
                  </span>
                ) : null}
              </div>
              {sharedBadge}
            </div>
          </div>
        </CardContent>
      </div>
    </Card>
  );
}
