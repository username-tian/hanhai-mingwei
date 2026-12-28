import { useTranslation } from 'react-i18next';
import { useNavigate, useParams } from 'react-router';

import {
  ChevronRight,
  LucideAlertTriangle,
  LucideArrowLeft,
} from 'lucide-react';

import CopyToClipboard from '@/components/copy-to-clipboard';
import Spotlight from '@/components/spotlight';
import { TruncatedText } from '@/components/truncated-text';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardHeader } from '@/components/ui/card';
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible';
import { useFetchAuditEvent } from '@/hooks/use-admin-audit';
import { Routes } from '@/routes';
import { formatDate } from '@/utils/date';

import {
  formatAuditDetailValue,
  getAuditCategoryKey,
  getAuditDetailSections,
  getAuditOperationKey,
  isEmptyAuditDetailValue,
} from './audit/utils';

// Auth method codes and their label keys; anything else shows the raw code.
const AuthViaLabelKeys: Record<string, string> = {
  session: 'admin.audit.authViaOptions.session',
  api_token: 'admin.audit.authViaOptions.apiToken',
};

const DetailLabelKeys: Record<string, string> = {
  grantee_type: 'admin.audit.granteeType',
  grantee_id: 'admin.audit.granteeId',
  scope: 'admin.audit.scope',
  comment: 'admin.audit.comment',
  applicant: 'admin.audit.applicant',
  approve: 'admin.audit.approve',
};

const DetailBlockClass =
  'max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-lg border border-border-button bg-bg-card p-3 text-sm';

function AuditField({
  label,
  value,
  copyable = false,
  copyText,
}: {
  label: string;
  value: string | undefined;
  copyable?: boolean;
  // What goes to the clipboard when it should differ from the displayed text.
  copyText?: string;
}) {
  return (
    <div className="flex min-w-0 items-center gap-2 border-b border-border-button py-2">
      <span className="w-28 shrink-0 truncate text-sm text-text-secondary">
        {label}
      </span>
      {value ? (
        <>
          <TruncatedText
            as="span"
            className="min-w-0 flex-1 truncate font-mono text-xs"
            tooltip={value}
          >
            {value}
          </TruncatedText>
          {copyable && (
            <CopyToClipboard text={copyText ?? value} className="shrink-0" />
          )}
        </>
      ) : (
        <span className="text-text-disabled">-</span>
      )}
    </div>
  );
}

// A before/after value: objects and arrays are pretty-printed JSON, plain
// strings are shown as they are.
function AuditChangeValue({ value }: { value: unknown }) {
  const { t } = useTranslation();
  if (isEmptyAuditDetailValue(value)) {
    return (
      <span className="text-text-disabled">{t('admin.audit.emptyValue')}</span>
    );
  }
  return (
    <pre className={DetailBlockClass}>{formatAuditDetailValue(value)}</pre>
  );
}

function AdminAuditDetail() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { seq } = useParams();
  const { data: event, isError } = useFetchAuditEvent(seq);

  const sections = getAuditDetailSections(event?.category ?? '', event?.detail);

  const handleBack = () => navigate(Routes.AdminAudit);

  const getAuthViaLabel = (authVia: string) => {
    if (!authVia) {
      return t('admin.audit.authViaOptions.none');
    }
    const labelKey = AuthViaLabelKeys[authVia];
    return labelKey ? t(labelKey) : authVia;
  };

  const getCategoryLabel = (category: string) =>
    t(getAuditCategoryKey(category));

  const getOperationLabel = (operation: string) => {
    const labelKey = getAuditOperationKey(operation);
    return labelKey ? t(labelKey) : operation;
  };

  const fields = event
    ? [
        {
          label: t('admin.audit.fields.eventId'),
          value: event.event_id,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.time'),
          value: formatDate(event.time),
        },
        { label: t('admin.audit.fields.seq'), value: String(event.seq) },
        {
          label: t('admin.audit.fields.userId'),
          value: event.user_id,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.tenantId'),
          value: event.tenant_id,
          copyable: true,
        },
        { label: t('admin.audit.fields.role'), value: event.role },
        { label: t('admin.audit.fields.ip'), value: event.ip },
        {
          label: t('admin.audit.fields.userAgent'),
          value: event.user_agent,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.authVia'),
          value: getAuthViaLabel(event.auth_via),
        },
        {
          label: t('admin.audit.fields.category'),
          value: getCategoryLabel(event.category),
        },
        {
          label: t('admin.audit.fields.operation'),
          value: getOperationLabel(event.operation),
          copyable: true,
          copyText: event.operation,
        },
        {
          label: t('admin.audit.fields.apiPath'),
          value: event.api_path,
          copyable: true,
        },
        { label: t('admin.audit.fields.httpMethod'), value: event.http_method },
        {
          label: t('admin.audit.fields.statusCode'),
          value: String(event.status_code),
        },
        {
          label: t('admin.audit.fields.error'),
          value: event.error,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.duration'),
          value: `${event.duration_ms} ms`,
        },
        {
          label: t('admin.audit.fields.requestId'),
          value: event.request_id,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.sessionId'),
          value: event.session_id,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.resourceKind'),
          value: event.resource_kind,
        },
        {
          label: t('admin.audit.fields.resourceId'),
          value: event.resource_id,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.prevHash'),
          value: event.prev_hash,
          copyable: true,
        },
        {
          label: t('admin.audit.fields.hash'),
          value: event.hash,
          copyable: true,
        },
      ]
    : [];

  return (
    <section className="size-full px-10 py-5 flex flex-col">
      <nav className="mb-5">
        <Button
          variant="outline"
          className="h-10 px-3 dark:bg-bg-input dark:border-border-button"
          onClick={handleBack}
        >
          <LucideArrowLeft />
          <span>{t('admin.back')}</span>
        </Button>
      </nav>

      <Card className="!shadow-none relative h-0 basis-0 grow flex flex-col bg-transparent border-0.5 border-border-button overflow-hidden">
        <Spotlight />

        {event && (
          <div className="min-h-0 flex-1 space-y-6 overflow-y-auto p-6">
            <section className="flex flex-wrap items-center gap-3">
              <h2 className="text-base font-semibold">
                {t('admin.audit.detailTitle')} #{event.seq}
              </h2>
              {event.incomplete && (
                <Badge variant="destructive">
                  <LucideAlertTriangle className="size-[1em] mr-1" />
                  {t('admin.audit.incomplete')}
                </Badge>
              )}
            </section>

            <section className="grid grid-cols-1 gap-x-10 lg:grid-cols-2">
              <div>
                {fields.slice(0, 11).map((field) => (
                  <AuditField key={field.label} {...field} />
                ))}
              </div>
              <div>
                {fields.slice(11).map((field) => (
                  <AuditField key={field.label} {...field} />
                ))}
              </div>
            </section>

            {sections.hasQuestion && (
              <section className="space-y-2">
                <div className="text-sm text-text-secondary">
                  {t('admin.audit.question')}
                </div>
                <pre className={DetailBlockClass}>
                  {formatAuditDetailValue(event.detail?.question)}
                </pre>
              </section>
            )}

            {sections.hasAnswer && (
              <section className="space-y-2">
                <div className="text-sm text-text-secondary">
                  {t('admin.audit.answer')}
                </div>
                <pre className={DetailBlockClass}>
                  {formatAuditDetailValue(event.detail?.answer)}
                </pre>
              </section>
            )}

            {sections.hasRequest && (
              <section>
                <Collapsible>
                  <CollapsibleTrigger asChild className="group">
                    <Button variant="outline" className="h-10">
                      <ChevronRight className="transition-transform duration-200 group-data-[state=open]:rotate-90" />
                      {t('admin.audit.request')}
                    </Button>
                  </CollapsibleTrigger>
                  <CollapsibleContent className="pt-2">
                    <pre className={DetailBlockClass}>
                      {formatAuditDetailValue(event.detail?.request)}
                    </pre>
                  </CollapsibleContent>
                </Collapsible>
              </section>
            )}

            {sections.isAuthorization && (
              <section className="space-y-4">
                <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                  <div className="min-w-0 space-y-2">
                    <div className="text-sm text-text-secondary">
                      {t('admin.audit.before')}
                    </div>
                    <AuditChangeValue value={sections.before} />
                  </div>
                  <div className="min-w-0 space-y-2">
                    <div className="text-sm text-text-secondary">
                      {t('admin.audit.after')}
                    </div>
                    <AuditChangeValue value={sections.after} />
                  </div>
                </div>

                {sections.authorizationFields.length > 0 && (
                  <div className="grid grid-cols-1 gap-x-10 lg:grid-cols-2">
                    {sections.authorizationFields.map(({ key, value }) => (
                      <AuditField
                        key={key}
                        label={t(DetailLabelKeys[key])}
                        value={
                          typeof value === 'boolean'
                            ? t(value ? 'admin.yes' : 'admin.no')
                            : formatAuditDetailValue(value)
                        }
                        copyable={key === 'grantee_id' || key === 'applicant'}
                      />
                    ))}
                  </div>
                )}
              </section>
            )}

            {sections.otherFields.length > 0 && (
              <section>
                <div className="mb-2 text-sm text-text-secondary">
                  {t('admin.audit.otherDetail')}
                </div>
                <div className="space-y-2">
                  {sections.otherFields.map(({ key, value }) => (
                    <AuditField
                      key={key}
                      label={key}
                      value={formatAuditDetailValue(value)}
                    />
                  ))}
                </div>
              </section>
            )}

            {!event.incomplete && !sections.hasDetail && (
              <div className="text-sm text-text-secondary">
                {t('admin.audit.noDetail')}
              </div>
            )}
          </div>
        )}

        {!event && (
          <CardHeader className="text-sm text-text-secondary">
            {isError ? t('admin.audit.loadFailed') : t('common.loading')}
          </CardHeader>
        )}
      </Card>
    </section>
  );
}

export default AdminAuditDetail;
