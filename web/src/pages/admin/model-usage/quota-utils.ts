/**
 * Pure helpers of the model quotas: the scope a quota is told by, and the form
 * values that set one.
 *
 * What a quota has used is the server's to say: a listed quota carries it.
 */

/** The form's values. Limits are kept as typed: whole numbers, or empty. */
export type QuotaFormValues = {
  tenantId: string;
  userId: string;
  modelId: string;
  period: AdminService.ModelQuotaPeriod;
  maxTokens: string;
  maxCalls: string;
};

export const InitialQuotaFormValues: QuotaFormValues = {
  tenantId: '',
  userId: '',
  modelId: '',
  period: 'month',
  maxTokens: '',
  maxCalls: '',
};

/**
 * A limit as typed. Empty and 0 are both unlimited; the answer is undefined
 * when what was typed is not a whole number of 0 or more.
 */
export function parseLimit(value: string): number | undefined {
  const text = value.trim();
  if (!text) {
    return 0;
  }
  const number = Number(text);
  return /^\d+$/.test(text) && Number.isSafeInteger(number)
    ? number
    : undefined;
}

/** What the set-quota call sends for a form. An invalid limit counts as none. */
export function toQuotaPayload(
  values: QuotaFormValues,
): AdminService.ModelQuotaInput {
  return {
    tenant_id: values.tenantId.trim(),
    user_id: values.userId.trim(),
    model_id: values.modelId.trim(),
    period: values.period,
    max_tokens: parseLimit(values.maxTokens) ?? 0,
    max_calls: parseLimit(values.maxCalls) ?? 0,
  };
}

/** The form that edits a stored quota. */
export function toQuotaFormValues(
  quota: AdminService.ModelQuota,
): QuotaFormValues {
  return {
    tenantId: quota.tenant_id,
    userId: quota.user_id,
    modelId: quota.model_id,
    period: quota.period,
    maxTokens: String(quota.max_tokens),
    maxCalls: String(quota.max_calls),
  };
}

/** What tells a quota apart: the team, the user, the model and the period it names. */
export const QuotaScopeFields = [
  'tenant_id',
  'user_id',
  'model_id',
  'period',
] as const;

export type QuotaScopeField = (typeof QuotaScopeFields)[number];

export type QuotaScope = Pick<AdminService.ModelQuota, QuotaScopeField>;

export const getQuotaScope = (quota: QuotaScope) =>
  QuotaScopeFields.map((field) => ({ field, value: quota[field] }));

/** Names a scope, to tell whether a form would replace a stored quota. */
export function quotaScopeKey(scope: QuotaScope): string {
  return QuotaScopeFields.map((field) => scope[field]).join('|');
}
