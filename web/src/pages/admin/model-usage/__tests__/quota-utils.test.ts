import {
  InitialQuotaFormValues,
  getQuotaScope,
  parseLimit,
  quotaScopeKey,
  toQuotaFormValues,
  toQuotaPayload,
} from '../quota-utils';

const Quota: AdminService.ModelQuota = {
  id: 'q1',
  tenant_id: 'team-1',
  user_id: 'user-1',
  model_id: 'model-1',
  period: 'day',
  max_tokens: 100000,
  max_calls: 0,
};

describe('parseLimit', () => {
  it('reads empty and 0 as unlimited', () => {
    expect(parseLimit('')).toBe(0);
    expect(parseLimit('   ')).toBe(0);
    expect(parseLimit('0')).toBe(0);
  });

  it('reads a whole number', () => {
    expect(parseLimit(' 1000 ')).toBe(1000);
    expect(parseLimit('007')).toBe(7);
  });

  it('refuses what is not a whole number of 0 or more', () => {
    for (const value of ['-1', '1.5', 'abc', '1e5', '9007199254740992']) {
      expect(parseLimit(value)).toBeUndefined();
    }
  });
});

describe('quota payload', () => {
  it('names the scope trimmed and under the names the endpoint reads', () => {
    expect(
      toQuotaPayload({
        ...InitialQuotaFormValues,
        tenantId: ' team-1 ',
        userId: 'user-1',
        modelId: 'model-1',
        period: 'day',
        maxTokens: '1000',
        maxCalls: '0',
      }),
    ).toEqual({
      tenant_id: 'team-1',
      user_id: 'user-1',
      model_id: 'model-1',
      period: 'day',
      max_tokens: 1000,
      max_calls: 0,
    });
  });

  it('holds a team, one user of it, or everybody, and one model or every model', () => {
    expect(toQuotaPayload(InitialQuotaFormValues)).toEqual({
      tenant_id: '',
      user_id: '',
      model_id: '',
      period: 'month',
      max_tokens: 0,
      max_calls: 0,
    });
    expect(
      toQuotaPayload({
        ...InitialQuotaFormValues,
        tenantId: 'team-1',
        maxCalls: '50',
      }),
    ).toMatchObject({
      tenant_id: 'team-1',
      user_id: '',
      model_id: '',
      max_calls: 50,
    });
  });

  it('carries no id: a quota is told by the scope it names', () => {
    expect(toQuotaPayload(InitialQuotaFormValues)).not.toHaveProperty('id');
  });

  it('sends back a stored quota unchanged, apart from its id', () => {
    const scope: Partial<AdminService.ModelQuota> = { ...Quota };
    delete scope.id;
    expect(toQuotaPayload(toQuotaFormValues(Quota))).toEqual(scope);
  });
});

describe('quota scope', () => {
  it('lists the fields that tell a quota apart, in their order', () => {
    expect(getQuotaScope(Quota)).toEqual([
      { field: 'tenant_id', value: 'team-1' },
      { field: 'user_id', value: 'user-1' },
      { field: 'model_id', value: 'model-1' },
      { field: 'period', value: 'day' },
    ]);
  });

  it('names a scope whichever quota object carries it', () => {
    expect(quotaScopeKey(Quota)).toBe(
      quotaScopeKey(toQuotaPayload(toQuotaFormValues(Quota))),
    );
    expect(quotaScopeKey(Quota)).not.toBe(
      quotaScopeKey({ ...Quota, period: 'month' }),
    );
  });
});
