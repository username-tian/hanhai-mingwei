import { zodResolver } from '@hookform/resolvers/zod';
import { useCallback, useId, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { SelectWithSearch } from '@/components/originui/select-with-search';

import {
  InitialQuotaFormValues,
  QuotaFormValues,
  parseLimit,
} from '../model-usage/quota-utils';

const inputClass = 'mt-2 px-3 h-10 bg-bg-input border-border-button';

type Translate = (key: string) => string;

const limitSchema = (t: Translate) =>
  z.string().refine((value) => parseLimit(value) !== undefined, {
    message: t('admin.modelGateway.limitInvalid'),
  });

/**
 * What a quota has to be to be stored: a period the gateway counts, limits
 * that are 0 or more, and at least one of the two above zero.
 */
export const buildQuotaSchema = (t: Translate) =>
  z
    .object({
      tenantId: z.string(),
      userId: z.string(),
      modelId: z.string(),
      period: z.enum(['day', 'month']),
      maxTokens: limitSchema(t),
      maxCalls: limitSchema(t),
    })
    .superRefine((values, ctx) => {
      if (
        parseLimit(values.maxTokens) === 0 &&
        parseLimit(values.maxCalls) === 0
      ) {
        ctx.addIssue({
          code: z.ZodIssueCode.custom,
          path: ['maxCalls'],
          message: t('admin.modelGateway.limitRequired'),
        });
      }
    });

export type QuotaSchema = ReturnType<typeof buildQuotaSchema>;

interface ModelQuotaFormProps {
  id: string;
  form: ReturnType<typeof useForm<QuotaFormValues>>;
  onSubmit?: (data: QuotaFormValues) => void;
  /** A stored quota is told by its scope, so an existing one keeps it. */
  scopeLocked?: boolean;
}

export const ModelQuotaForm = ({
  id,
  form,
  onSubmit = () => {},
  scopeLocked = false,
}: ModelQuotaFormProps) => {
  const { t } = useTranslation();
  const periodSelectId = useId();

  const periodOptions = useMemo(
    () =>
      (['day', 'month'] as const).map((period) => ({
        label: t(`admin.modelGateway.periodOptions.${period}`),
        value: period,
      })),
    [t],
  );

  const renderScopeField = (name: 'tenantId' | 'userId' | 'modelId') => (
    <FormField
      control={form.control}
      name={name}
      render={({ field }) => (
        <FormItem>
          <FormLabel className="text-sm font-medium">
            {t(`admin.modelGateway.${name}`)}
          </FormLabel>
          <FormControl>
            <Input
              placeholder={t(`admin.modelGateway.placeholders.${name}`)}
              disabled={scopeLocked}
              className={inputClass}
              {...field}
            />
          </FormControl>
        </FormItem>
      )}
    />
  );

  return (
    <Form {...form}>
      <form
        id={id}
        onSubmit={form.handleSubmit(onSubmit)}
        className="space-y-6"
      >
        {scopeLocked && (
          <p className="text-sm text-text-secondary">
            {t('admin.modelGateway.scopeLockedHint')}
          </p>
        )}

        <div>
          <div className="mb-4 font-bold">{t('admin.modelGateway.scope')}</div>
          <div className="grid grid-cols-2 gap-4">
            {renderScopeField('tenantId')}
            {renderScopeField('userId')}
          </div>
          <div className="mt-6">{renderScopeField('modelId')}</div>

          <FormField
            control={form.control}
            name="period"
            render={({ field }) => (
              <FormItem className="mt-6">
                <FormLabel
                  className="text-sm font-medium"
                  htmlFor={periodSelectId}
                >
                  {t('admin.modelGateway.period')}
                </FormLabel>
                <SelectWithSearch
                  triggerId={periodSelectId}
                  triggerClassName="h-10 font-normal"
                  value={field.value}
                  onChange={field.onChange}
                  disabled={scopeLocked}
                  options={periodOptions}
                />
              </FormItem>
            )}
          />
        </div>

        <div>
          <div className="mb-4 font-bold">{t('admin.modelGateway.limits')}</div>
          <div className="grid grid-cols-2 gap-4">
            <FormField
              control={form.control}
              name="maxTokens"
              render={({ field }) => (
                <FormItem>
                  <FormLabel className="text-sm font-medium">
                    {t('admin.modelGateway.maxTokens')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      inputMode="numeric"
                      placeholder="0"
                      className={inputClass}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name="maxCalls"
              render={({ field }) => (
                <FormItem>
                  <FormLabel className="text-sm font-medium">
                    {t('admin.modelGateway.maxCalls')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      inputMode="numeric"
                      placeholder="0"
                      className={inputClass}
                      {...field}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
          <FormDescription className="mt-2">
            {t('admin.modelGateway.limitHint')}
          </FormDescription>
        </div>
      </form>
    </Form>
  );
};

// Export the form validation state for parent component
function useModelQuotaForm() {
  const { t } = useTranslation();
  const id = useId();

  const schema = useMemo(() => buildQuotaSchema((key) => t(key)), [t]);

  const form = useForm<QuotaFormValues>({
    defaultValues: InitialQuotaFormValues,
    resolver: zodResolver(schema),
  });

  const FormComponent = useCallback(
    (props: Partial<ModelQuotaFormProps>) => (
      <ModelQuotaForm id={id} form={form} {...props} />
    ),
    [id, form],
  );

  return {
    schema,
    id,
    form,
    FormComponent,
  };
}

export default useModelQuotaForm;
