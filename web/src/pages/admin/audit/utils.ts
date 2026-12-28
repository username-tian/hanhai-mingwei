import dayjs from 'dayjs';

export type AuditFilters = {
  from: string;
  to: string;
  userId: string;
  tenantId: string;
  category: string;
  result: string;
  keyword: string;
  operation: string;
  resourceKind: string;
  resourceId: string;
};

// Fields of an authorization change that get their own labelled row; every
// other detail key falls into the generic "other detail" block.
export const AuditAuthorizationFields = [
  'grantee_type',
  'grantee_id',
  'scope',
  'comment',
  'applicant',
  'approve',
] as const;

// The five categories the backend emits; anything else still renders, as "Other".
export const AuditCategories = [
  'request',
  'authorization',
  'model',
  'document',
  'admin',
] as const;

// Unknown values (a newer backend, or empty) fall back to a generic label so
// the raw English value never reaches the user.
export const getAuditCategoryKey = (category: string) =>
  (AuditCategories as readonly string[]).includes(category)
    ? `admin.audit.categoryOptions.${category}`
    : 'admin.audit.unknownCategory';

// Formats a before/after (or any detail) value for display. null, undefined and
// '' are "empty"; objects become indented JSON; everything else is a string.
export const formatAuditDetailValue = (value: unknown): string => {
  if (value === null || value === undefined || value === '') {
    return '';
  }
  if (typeof value === 'object') {
    return JSON.stringify(value, null, 2);
  }
  return String(value);
};

export const isEmptyAuditDetailValue = (value: unknown) =>
  value === null || value === undefined || value === '';

// A before/after value is shown as a JSON tree when it is an object or an
// array; strings (even JSON-looking ones) are shown as text.
type AuditDetailBlock = {
  key: string;
  value: unknown;
};

export type AuditDetailSections = {
  hasQuestion: boolean;
  hasAnswer: boolean;
  hasRequest: boolean;
  isAuthorization: boolean;
  before: unknown;
  after: unknown;
  hasDetail: boolean;
  authorizationFields: AuditDetailBlock[];
  otherFields: AuditDetailBlock[];
};

const QuestionAnswerKeys = ['question', 'answer'] as const;
const RequestKeys = ['request'] as const;
const AuthorizationKeys = ['before', 'after'] as const;

export const getAuditDetailSections = (
  category: string,
  detail: Record<string, unknown> | null | undefined,
): AuditDetailSections => {
  const source = detail ?? {};
  const isAuthorization = category === 'authorization';
  const questionAnswerKeys = isAuthorization
    ? []
    : QuestionAnswerKeys.filter((key) => key in source);
  const requestKeys =
    isAuthorization || !('request' in source) ? [] : RequestKeys;
  const authorizationKeys = isAuthorization
    ? AuthorizationKeys.filter((key) => key in source)
    : [];
  const labelledKeys = isAuthorization
    ? AuditAuthorizationFields.filter((key) => key in source)
    : [];
  const managedKeys = [
    ...questionAnswerKeys,
    ...requestKeys,
    ...authorizationKeys,
    ...labelledKeys,
  ];

  return {
    hasQuestion: questionAnswerKeys.includes('question'),
    hasAnswer: questionAnswerKeys.includes('answer'),
    hasRequest: requestKeys.length > 0,
    isAuthorization,
    before: isAuthorization ? source.before : undefined,
    after: isAuthorization ? source.after : undefined,
    authorizationFields: labelledKeys.map((key) => ({
      key,
      value: source[key],
    })),
    hasDetail: managedKeys.length > 0,
    otherFields: Object.keys(source)
      .filter((key) => !(managedKeys as readonly string[]).includes(key))
      .map((key) => ({ key, value: source[key] })),
  };
};

// Operation codes of authorization changes that have a label; API requests and
// unknown codes return '' and are shown as they are.
const AuditOperationLabelKeys: Record<string, string> = {
  'grant.set': 'admin.audit.operationNames.grantSet',
  'grant.revoke': 'admin.audit.operationNames.grantRevoke',
  'publication.apply': 'admin.audit.operationNames.publicationApply',
  'publication.withdraw': 'admin.audit.operationNames.publicationWithdraw',
  'publication.decide': 'admin.audit.operationNames.publicationDecide',
  'module_access.set': 'admin.audit.operationNames.moduleAccessSet',
};

export const getAuditOperationKey = (operation: string) =>
  AuditOperationLabelKeys[operation] ?? '';

export const toRfc3339 = (localDateTime: string) => {
  const trimmed = localDateTime.trim();
  if (!trimmed) {
    return '';
  }
  const parsed = dayjs(trimmed);
  return parsed.isValid() ? parsed.toISOString() : '';
};

// Drops empty filters and the pagination keys, so the same object feeds both
// the list query and the export (which ignores pagination).
export const buildAuditQueryParams = (
  filters: AuditFilters,
  pagination?: { page: number; pageSize: number },
): AdminService.AuditListParams => {
  const text = (value: string) => value.trim();
  const params: AdminService.AuditListParams = {};
  const from = toRfc3339(filters.from);
  const to = toRfc3339(filters.to);
  if (from) {
    params.from = from;
  }
  if (to) {
    params.to = to;
  }
  if (text(filters.userId)) {
    params.user_id = text(filters.userId);
  }
  if (text(filters.tenantId)) {
    params.tenant_id = text(filters.tenantId);
  }
  if (text(filters.keyword)) {
    params.keyword = text(filters.keyword);
  }
  if (text(filters.operation)) {
    params.operation = text(filters.operation);
  }
  if (text(filters.resourceKind)) {
    params.resource_kind = text(filters.resourceKind);
  }
  if (text(filters.resourceId)) {
    params.resource_id = text(filters.resourceId);
  }
  if (filters.category) {
    params.category = filters.category;
  }
  if (filters.result) {
    params.result = filters.result;
  }
  if (pagination) {
    params.page = pagination.page;
    params.page_size = pagination.pageSize;
  }
  return params;
};

export const isAuditEventFailed = (
  event: Pick<AdminService.AuditEvent, 'status_code' | 'error'>,
) => event.status_code >= 400 || !!event.error;

// API requests read best as "METHOD /path"; other categories have no path and
// show their operation name.
export const getAuditOperationText = (
  event: Pick<
    AdminService.AuditEvent,
    'api_path' | 'http_method' | 'operation'
  >,
) =>
  event.api_path
    ? `${event.http_method} ${event.api_path}`.trim()
    : event.operation;

export const getAuditResourceText = (
  event: Pick<AdminService.AuditEvent, 'resource_kind' | 'resource_id'>,
) => [event.resource_kind, event.resource_id].filter(Boolean).join(' / ');
