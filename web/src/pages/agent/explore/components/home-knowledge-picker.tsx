import { HanhaiMingweiAvatar } from '@/components/hanhai-mingwei-avatar';
import { TruncatedText } from '@/components/truncated-text';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { Spin } from '@/components/ui/spin';
import {
  useFetchDatasetsByIds,
  useFetchKnowledgeList,
} from '@/hooks/use-knowledge-request';
import { IDataset } from '@/interfaces/database/dataset';
import { cn } from '@/lib/utils';
import { getEmbeddingBaseName } from '@/utils/llm-util';
import { useDebounce } from 'ahooks';
import { LucideBookOpen, LucideSearch, LucideX } from 'lucide-react';
import { useEffect, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

// Badges shown before the remaining picks collapse into a "+N" count.
const MaxVisiblePicks = 3;

interface HomeKnowledgePickerProps {
  className?: string;
  value: string[];
  onChange: (ids: string[]) => void;
  disabled?: boolean;
}

export function HomeKnowledgePicker({
  className,
  value,
  onChange,
  disabled,
}: HomeKnowledgePickerProps) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [searchString, setSearchString] = useState('');
  const debouncedSearchString = useDebounce(searchString, { wait: 500 });
  // Only knowledge bases holding documents can be retrieved from.
  const { list, loading, handleScroll, hasNextPage } = useFetchKnowledgeList(
    true,
    debouncedSearchString,
  );
  // Datasets that have been picked, so their names stay available after the
  // list is searched or reloaded.
  const [picked, setPicked] = useState<Map<string, IDataset>>(() => new Map());
  // A selection made elsewhere, such as the one a reopened conversation
  // restores, is resolved by id. The lookup only returns what the user may
  // read, so it never names a knowledge base outside that.
  const unresolvedIds = useMemo(
    () => value.filter((id) => !picked.has(id)),
    [picked, value],
  );
  const { data: unresolvedDatasets, missingIds } =
    useFetchDatasetsByIds(unresolvedIds);
  const pickedList = useMemo(() => {
    const resolved = new Map(
      (unresolvedDatasets ?? []).map((item) => [item.id, item] as const),
    );
    return value
      .map((id) => picked.get(id) ?? resolved.get(id))
      .filter((item): item is IDataset => item !== undefined);
  }, [picked, unresolvedDatasets, value]);

  // A knowledge base the lookup leaves out was deleted, or the user's access
  // to it was withdrawn: it is neither shown nor sent.
  useEffect(() => {
    if (missingIds.length > 0) {
      onChange(value.filter((id) => !missingIds.includes(id)));
    }
  }, [missingIds, onChange, value]);
  // The picks are retrieved together, which only works while they share
  // one embedding model.
  const baseName = useMemo(() => {
    const first = pickedList[0];
    return first
      ? getEmbeddingBaseName(
          first.embedding_model_name || first.embedding_model,
        )
      : '';
  }, [pickedList]);

  const toggle = (item: IDataset, checked: boolean) => {
    setPicked((prev) => {
      const next = new Map(prev);
      if (checked) {
        next.set(item.id, item);
      } else {
        next.delete(item.id);
      }
      return next;
    });
    onChange(
      checked ? [...value, item.id] : value.filter((id) => id !== item.id),
    );
  };

  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button variant="outline" size="sm" className="h-9" disabled={disabled}>
            <LucideBookOpen />
            {t('explore.home.knowledge')}
            {value.length > 0 && (
              <span className="text-xs text-text-secondary">
                {value.length}
              </span>
            )}
          </Button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-72 p-2">
          <div className="relative">
            <LucideSearch className="absolute left-2 top-1/2 size-4 -translate-y-1/2 text-text-secondary" />
            <Input
              value={searchString}
              onChange={(event) => setSearchString(event.target.value)}
              placeholder={t('explore.home.knowledgePlaceholder')}
              className="pl-8"
            />
          </div>
          <div
            className="mt-2 max-h-64 overflow-auto"
            onScroll={hasNextPage ? handleScroll : undefined}
          >
            {list.length === 0 ? (
              <div className="flex justify-center py-6 text-sm text-text-secondary">
                {loading ? (
                  <Spin size="small" />
                ) : (
                  t('explore.home.knowledgeEmpty')
                )}
              </div>
            ) : (
              list.map((item) => {
                const checked = value.includes(item.id);
                const mismatched = baseName
                  ? getEmbeddingBaseName(
                      item.embedding_model_name || item.embedding_model,
                    ) !== baseName
                  : false;
                return (
                  <div
                    key={item.id}
                    className={cn(
                      'flex items-center gap-2 rounded-md px-2 py-1.5 text-sm',
                      mismatched ? 'opacity-50' : 'hover:bg-bg-card',
                    )}
                  >
                    <Checkbox
                      id={item.id}
                      checked={checked}
                      disabled={mismatched}
                      onCheckedChange={(next) => toggle(item, next === true)}
                    />
                    <label
                      htmlFor={item.id}
                      className="flex min-w-0 flex-1 cursor-pointer items-center gap-2"
                    >
                      <HanhaiMingweiAvatar
                        name={item.name}
                        avatar={item.avatar}
                        className="size-5"
                      />
                      <TruncatedText className="truncate" tooltip={item.name}>
                        {item.name}
                      </TruncatedText>
                    </label>
                  </div>
                );
              })
            )}
          </div>
        </PopoverContent>
      </Popover>
      {pickedList.slice(0, MaxVisiblePicks).map((item) => (
        <span
          key={item.id}
          className="flex items-center gap-1 rounded-md bg-bg-card px-2 py-1 text-xs text-text-secondary"
        >
          <TruncatedText className="max-w-40 truncate" tooltip={item.name}>
            {item.name}
          </TruncatedText>
          <button
            type="button"
            aria-label={t('common.remove')}
            disabled={disabled}
            className="text-text-secondary hover:text-text-primary disabled:cursor-not-allowed"
            onClick={() => toggle(item, false)}
          >
            <LucideX className="size-3" />
          </button>
        </span>
      ))}
      {pickedList.length > MaxVisiblePicks && (
        <span className="text-xs text-text-secondary">
          +{pickedList.length - MaxVisiblePicks}
        </span>
      )}
      {value.length > 0 && (
        <Button
          variant="ghost"
          size="sm"
          disabled={disabled}
          onClick={() => onChange([])}
        >
          {t('common.clear')}
        </Button>
      )}
    </div>
  );
}
