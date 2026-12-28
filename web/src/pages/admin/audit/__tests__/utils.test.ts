import {
  buildAuditQueryParams,
  formatAuditDetailValue,
  getAuditCategoryKey,
  getAuditDetailSections,
  getAuditOperationKey,
  getAuditOperationText,
  getAuditResourceText,
  isAuditEventFailed,
  toRfc3339,
} from '../utils';

const EventBase = {
  api_path: '',
  http_method: '',
  operation: '',
  status_code: 0,
  error: '',
  resource_kind: '',
  resource_id: '',
};

describe('audit category labels', () => {
  it('maps every backend category to a translated label key', () => {
    expect(getAuditCategoryKey('request')).toBe(
      'admin.audit.categoryOptions.request',
    );
    expect(getAuditCategoryKey('authorization')).toBe(
      'admin.audit.categoryOptions.authorization',
    );
    expect(getAuditCategoryKey('model')).toBe(
      'admin.audit.categoryOptions.model',
    );
    expect(getAuditCategoryKey('document')).toBe(
      'admin.audit.categoryOptions.document',
    );
    expect(getAuditCategoryKey('admin')).toBe(
      'admin.audit.categoryOptions.admin',
    );
  });

  it('never falls back to the raw value for unknown or empty categories', () => {
    expect(getAuditCategoryKey('something-new')).toBe(
      'admin.audit.unknownCategory',
    );
    expect(getAuditCategoryKey('')).toBe('admin.audit.unknownCategory');
  });

  it('labels the known authorization operations and leaves others raw', () => {
    expect(getAuditOperationKey('grant.set')).toBe(
      'admin.audit.operationNames.grantSet',
    );
    expect(getAuditOperationKey('module_access.set')).toBe(
      'admin.audit.operationNames.moduleAccessSet',
    );
    expect(getAuditOperationKey('POST /api/v1/datasets')).toBe('');
  });
});

describe('formatAuditDetailValue', () => {
  it('formats empty values as an empty string', () => {
    expect(formatAuditDetailValue(null)).toBe('');
    expect(formatAuditDetailValue(undefined)).toBe('');
    expect(formatAuditDetailValue('')).toBe('');
  });

  it('pretty-prints objects and arrays as JSON', () => {
    expect(
      formatAuditDetailValue({ owner: ['admin'], editor: ['member'] }),
    ).toBe(
      '{\n  "owner": [\n    "admin"\n  ],\n  "editor": [\n    "member"\n  ]\n}',
    );
    expect(formatAuditDetailValue([1, 2])).toBe('[\n  1,\n  2\n]');
  });

  it('keeps scalars as text and preserves line breaks', () => {
    expect(formatAuditDetailValue('a\nb')).toBe('a\nb');
    expect(formatAuditDetailValue(0)).toBe('0');
    expect(formatAuditDetailValue(false)).toBe('false');
  });
});

describe('getAuditDetailSections', () => {
  it('flags question and answer for a model call', () => {
    const sections = getAuditDetailSections('model', {
      question: '为什么',
      answer: '因为',
      tokens: 12,
    });
    expect(sections).toMatchObject({
      hasQuestion: true,
      hasAnswer: true,
      hasRequest: false,
      isAuthorization: false,
      hasDetail: true,
      otherFields: [{ key: 'tokens', value: 12 }],
    });
  });

  it('flags the request body for an API request', () => {
    const sections = getAuditDetailSections('request', {
      request: { name: 'kb' },
    });
    expect(sections.hasRequest).toBe(true);
    expect(sections.hasQuestion).toBe(false);
    expect(sections.otherFields).toEqual([]);
  });

  it('splits an authorization change into before/after and labelled fields', () => {
    const sections = getAuditDetailSections('authorization', {
      before: null,
      after: 'team',
      grantee_type: 'user',
      grantee_id: 'u1',
      scope: 'dataset',
      comment: 'ok',
      applicant: 'u2',
      approve: true,
      extra: 1,
    });
    expect(sections).toMatchObject({
      isAuthorization: true,
      hasQuestion: false,
      hasAnswer: false,
      hasRequest: false,
      before: null,
      after: 'team',
      authorizationFields: [
        { key: 'grantee_type', value: 'user' },
        { key: 'grantee_id', value: 'u1' },
        { key: 'scope', value: 'dataset' },
        { key: 'comment', value: 'ok' },
        { key: 'applicant', value: 'u2' },
        { key: 'approve', value: true },
      ],
      otherFields: [{ key: 'extra', value: 1 }],
    });
  });

  it('never treats authorization keys as question, answer or request', () => {
    const sections = getAuditDetailSections('authorization', {
      before: 'a',
      after: 'b',
      question: 'not shown',
      answer: 'not shown',
      request: 'not shown',
    });
    expect(sections.hasQuestion).toBe(false);
    expect(sections.hasAnswer).toBe(false);
    expect(sections.hasRequest).toBe(false);
    expect(sections.otherFields.map(({ key }) => key).sort()).toEqual([
      'answer',
      'question',
      'request',
    ]);
  });

  it('reports no detail for a null or empty detail', () => {
    expect(getAuditDetailSections('request', null)).toMatchObject({
      hasDetail: false,
      otherFields: [],
    });
    expect(getAuditDetailSections('request', {}).hasDetail).toBe(false);
  });
});

describe('buildAuditQueryParams', () => {
  const Filters = {
    from: '2026-01-01T08:00',
    to: '2026-01-31T23:59',
    userId: ' u1 ',
    tenantId: '',
    category: 'request',
    result: '',
    keyword: '  ',
    operation: ' grant.set ',
    resourceKind: '',
    resourceId: ' kb-1 ',
  };

  it('converts times to RFC 3339, trims text and drops empty filters', () => {
    const params = buildAuditQueryParams(Filters, { page: 2, pageSize: 20 });
    expect(params).toEqual({
      from: toRfc3339('2026-01-01T08:00'),
      to: toRfc3339('2026-01-31T23:59'),
      user_id: 'u1',
      category: 'request',
      operation: 'grant.set',
      resource_id: 'kb-1',
      page: 2,
      page_size: 20,
    });
    expect(Object.values(params).every((value) => value !== undefined)).toBe(
      true,
    );
  });

  it('omits pagination for the export', () => {
    const params = buildAuditQueryParams(Filters);
    expect(params).not.toHaveProperty('page');
    expect(params).not.toHaveProperty('page_size');
  });

  it('produces a valid RFC 3339 time accepted by the backend parser', () => {
    expect(toRfc3339('2026-01-01T00:00')).toBe(
      new Date(2026, 0, 1, 0, 0).toISOString(),
    );
    expect(toRfc3339('not a time')).toBe('');
    expect(toRfc3339('   ')).toBe('');
  });
});

describe('audit list cell text', () => {
  it('shows METHOD + path for API requests and the operation name otherwise', () => {
    expect(
      getAuditOperationText({
        ...EventBase,
        http_method: 'POST',
        api_path: '/api/v1/datasets',
        operation: 'ignored',
      }),
    ).toBe('POST /api/v1/datasets');
    expect(
      getAuditOperationText({ ...EventBase, operation: 'grant.set' }),
    ).toBe('grant.set');
  });

  it('joins resource kind and id, or nothing when both are empty', () => {
    expect(
      getAuditResourceText({
        ...EventBase,
        resource_kind: 'dataset',
        resource_id: 'd1',
      }),
    ).toBe('dataset / d1');
    expect(getAuditResourceText(EventBase)).toBe('');
  });

  it('treats 4xx/5xx or a recorded error as failed', () => {
    expect(isAuditEventFailed({ ...EventBase, status_code: 0 })).toBe(false);
    expect(isAuditEventFailed({ ...EventBase, status_code: 302 })).toBe(false);
    expect(isAuditEventFailed({ ...EventBase, status_code: 403 })).toBe(true);
    expect(isAuditEventFailed({ ...EventBase, error: 'boom' })).toBe(true);
  });
});
