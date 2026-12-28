import { useTranslation } from 'react-i18next';

import CopyToClipboard from '@/components/copy-to-clipboard';
import { TruncatedText } from '@/components/truncated-text';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useFetchAuditArchives } from '@/hooks/use-admin-audit';
import { formatDate } from '@/utils/date';

const Columns = [
  { key: 'month', width: 'w-32' },
  { key: 'eventCount', width: 'w-28' },
  { key: 'firstSeq', width: 'w-28' },
  { key: 'lastSeq', width: 'w-28' },
  { key: 'contentHash', width: 'w-80' },
  { key: 'archivedAt', width: 'w-44' },
  { key: 'objectKey', width: 'w-80' },
];

function AuditArchiveList() {
  const { t } = useTranslation();
  const { data, isFetching } = useFetchAuditArchives();

  return (
    <div className="overflow-x-auto">
      <Table>
        <colgroup>
          {Columns.map(({ key, width }) => (
            <col key={key} className={width} />
          ))}
        </colgroup>
        <TableHeader>
          <TableRow>
            {Columns.map(({ key }) => (
              <TableHead key={key}>{t(`admin.audit.${key}`)}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {data?.items.length ? (
            data.items.map((archive) => (
              <TableRow key={archive.month}>
                <TableCell className="whitespace-nowrap">
                  {archive.month}
                </TableCell>
                <TableCell>{archive.event_count}</TableCell>
                <TableCell className="whitespace-nowrap">
                  {archive.first_seq}
                </TableCell>
                <TableCell className="whitespace-nowrap">
                  {archive.last_seq}
                </TableCell>
                <TableCell>
                  <div className="flex min-w-0 max-w-80 items-center gap-1">
                    <TruncatedText
                      as="span"
                      className="min-w-0 truncate font-mono text-xs"
                      tooltip={archive.content_sha256}
                    >
                      {archive.content_sha256}
                    </TruncatedText>
                    <CopyToClipboard
                      text={archive.content_sha256}
                      className="shrink-0"
                    />
                  </div>
                </TableCell>
                <TableCell className="whitespace-nowrap">
                  {formatDate(archive.archived_at) || '-'}
                </TableCell>
                <TableCell>
                  <TruncatedText
                    as="span"
                    className="block max-w-80 truncate font-mono text-xs"
                    tooltip={archive.object_key}
                  >
                    {archive.object_key}
                  </TruncatedText>
                </TableCell>
              </TableRow>
            ))
          ) : (
            <TableRow>
              <TableCell
                colSpan={Columns.length}
                className="h-24 text-center text-text-secondary"
              >
                {isFetching
                  ? t('common.loading')
                  : t('admin.audit.emptyArchives')}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
    </div>
  );
}

export default AuditArchiveList;
