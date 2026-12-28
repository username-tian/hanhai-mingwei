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

'use client';

import { zodResolver } from '@hookform/resolvers/zod';
import { useCallback, useEffect, useId, useMemo } from 'react';
import { useForm, useWatch } from 'react-hook-form';
import { z } from 'zod';

import { HanhaiMingweiFormItem } from '@/components/hanhai-mingwei-form';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Form,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
} from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import {
  MultiSelect,
  MultiSelectOptionType,
} from '@/components/ui/multi-select';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { Switch } from '@/components/ui/switch';
import { useCommonTranslation, useTranslate } from '@/hooks/common-hooks';
import { useModuleAccess } from '@/hooks/use-module-access';
import { useListTenantUser } from '@/hooks/use-user-setting-request';
import type { IProviderModelItem } from '@/interfaces/request/llm';

import {
  CapabilitySwitches,
  DefaultThinkingDialect,
  MaxContextLength,
  ThinkingDialects,
  buildAllowListPayload,
  buildCapabilityTagsPayload,
  type GatewayTagForm,
  type ModelGatewayChanges,
  parseContextLength,
  toGatewayTagForm,
  toGatewayTagFormOfCatalogItem,
} from '../../../model-gateway-settings';

type GatewayFormValues = GatewayTagForm & {
  /** The members picked. Undefined until the list is touched. */
  allowUsers?: string[];
};

interface ModelGatewayDialogProps {
  model: IProviderModelItem;
  /**
   * The model is being added: confirming adds it with the settings shown, and
   * cancelling leaves it unadded. The form then opens on what an add that
   * tags nothing ends with, and has something to confirm from the start.
   */
  creating?: boolean;
  /** True while the save is in flight. */
  loading: boolean;
  /** Receives what was changed; neither part is there when it was not. */
  onSubmit: (changes: ModelGatewayChanges) => void;
  onOpenChange: (open: boolean) => void;
}

const SectionTitleClass = 'text-sm font-semibold text-text-primary';
const SectionHintClass = 'text-xs text-text-secondary';

/**
 * A model's gateway settings, for the team's owner and admins: the capability
 * tags the model gateway reads, and the members allowed to use the model.
 *
 * The form opens on the model as the gateway resolves it. Only what is
 * changed is saved: a tag the form merely shows from the provider catalog
 * stays unset, and an allow list that was not touched is left as it is. For a
 * model being added there is nothing stored to leave alone: confirming is the
 * add itself.
 */
export function ModelGatewayDialog({
  model,
  creating = false,
  loading,
  onSubmit,
  onOpenChange,
}: ModelGatewayDialogProps) {
  const { t } = useTranslate('setting');
  const { t: tc } = useCommonTranslation();
  const { tenantId } = useModuleAccess();
  const { data: tenantUsers } = useListTenantUser(tenantId ?? '', true);
  const formId = useId();
  const dialectSelectId = useId();

  const initial = useMemo(
    () =>
      creating ? toGatewayTagFormOfCatalogItem(model) : toGatewayTagForm(model),
    [model, creating],
  );
  const storedAllowUsers = useMemo(
    () => model.allow_users ?? [],
    [model.allow_users],
  );

  const schema = useMemo(
    () =>
      z.object({
        vision: z.boolean(),
        tools: z.boolean(),
        local: z.boolean(),
        thinking: z.boolean(),
        contextLength: z
          .string()
          .refine((value) => parseContextLength(value) !== undefined, {
            message: t('gatewayContextLengthInvalid', {
              max: MaxContextLength,
            }),
          }),
        thinkingDialect: z.string(),
        allowUsers: z.array(z.string()).optional(),
      }),
    [t],
  );

  const form = useForm<GatewayFormValues>({
    resolver: zodResolver(schema),
    defaultValues: { ...initial, allowUsers: undefined },
  });

  // Another model, or the same one after a save: the form opens on it again.
  useEffect(() => {
    form.reset({ ...initial, allowUsers: undefined });
  }, [form, initial]);

  // The form holds every field from the values it opens with, so what is
  // watched is a whole form.
  const values = useWatch({ control: form.control }) as GatewayFormValues;
  const extra = buildCapabilityTagsPayload(initial, values);
  const allowUsers = buildAllowListPayload(storedAllowUsers, values.allowUsers);
  const unchanged = extra === undefined && allowUsers === undefined;

  const handleSubmit = useCallback(
    (next: GatewayFormValues) => {
      const nextExtra = buildCapabilityTagsPayload(initial, next);
      const nextAllowUsers = buildAllowListPayload(
        storedAllowUsers,
        next.allowUsers,
      );
      if (
        !creating &&
        nextExtra === undefined &&
        nextAllowUsers === undefined
      ) {
        return;
      }
      onSubmit({
        ...(nextExtra ? { extra: nextExtra } : {}),
        ...(nextAllowUsers ? { allowUsers: nextAllowUsers } : {}),
      });
    },
    [creating, initial, storedAllowUsers, onSubmit],
  );

  const handleCancel = useCallback(() => onOpenChange(false), [onOpenChange]);

  const memberOptions = useMemo<MultiSelectOptionType[]>(
    () =>
      tenantUsers
        .filter((user) => user.user_id)
        .map((user) => ({
          label: user.nickname || user.email,
          value: user.user_id,
        })),
    [tenantUsers],
  );

  const dialectOptions = useMemo(
    () =>
      [DefaultThinkingDialect, ...ThinkingDialects].map((dialect) => ({
        label: t(`gatewayThinkingDialects.${dialect || 'default'}`),
        value: dialect,
      })),
    [t],
  );

  const selectedUsers = values.allowUsers ?? storedAllowUsers;
  const restricted = selectedUsers.length > 0;
  const hasUnknownUsers = selectedUsers.some(
    (userId) => !memberOptions.some((option) => option.value === userId),
  );

  return (
    <Dialog open onOpenChange={onOpenChange}>
      <DialogContent
        className="max-w-2xl max-h-[85vh] overflow-y-auto"
        onClick={(e) => e.stopPropagation()}
      >
        <DialogHeader>
          <DialogTitle>
            <span className="block truncate" data-testid="gateway-dialog-title">
              {t(creating ? 'gatewayCreateTitle' : 'gatewayTitle', {
                model: model.name,
              })}
            </span>
          </DialogTitle>
          <DialogDescription data-testid="gateway-dialog-description">
            {t(creating ? 'gatewayCreateDescription' : 'gatewayDescription')}
          </DialogDescription>
        </DialogHeader>

        <Form {...form}>
          <form
            id={formId}
            onSubmit={form.handleSubmit(handleSubmit)}
            className="space-y-6"
          >
            <section className="space-y-4" data-testid="gateway-capabilities">
              <div>
                <div className={SectionTitleClass}>
                  {t('gatewayCapabilities')}
                </div>
                <p className={SectionHintClass}>
                  {t('gatewayCapabilitiesHint')}
                </p>
              </div>

              <div className="grid grid-cols-2 gap-x-8">
                {CapabilitySwitches.map((name) => (
                  <HanhaiMingweiFormItem
                    key={name}
                    name={name}
                    horizontal
                    label={t(`gatewayCapability.${name}`)}
                    tooltip={
                      name === 'thinking'
                        ? t('gatewayCapabilityThinkingTip')
                        : undefined
                    }
                    className="py-1"
                  >
                    {(field) => (
                      <Switch
                        data-testid={`gateway-switch-${name}`}
                        checked={field.value}
                        onCheckedChange={field.onChange}
                      />
                    )}
                  </HanhaiMingweiFormItem>
                ))}
              </div>

              <HanhaiMingweiFormItem
                name="contextLength"
                label={t('gatewayContextLength')}
                className="max-w-xs"
              >
                <Input
                  inputMode="numeric"
                  placeholder={t('gatewayContextLengthPlaceholder')}
                  data-testid="gateway-context-length"
                />
              </HanhaiMingweiFormItem>

              {/* The select names its own trigger, so the label can point
                  at it: the shared item labels by its own generated id. */}
              <FormField
                control={form.control}
                name="thinkingDialect"
                render={({ field }) => (
                  <FormItem>
                    <FormLabel htmlFor={dialectSelectId}>
                      {t('gatewayThinkingDialect')}
                    </FormLabel>
                    <SelectWithSearch
                      triggerId={dialectSelectId}
                      value={field.value}
                      onChange={field.onChange}
                      options={dialectOptions}
                    />
                    <FormDescription>
                      {t(
                        `gatewayThinkingDialectHints.${field.value || 'default'}`,
                      )}
                    </FormDescription>
                  </FormItem>
                )}
              />
            </section>

            <section className="space-y-3" data-testid="gateway-allow-list">
              <div>
                <div className={SectionTitleClass}>{t('gatewayAllowList')}</div>
                <p className={SectionHintClass}>{t('gatewayAllowListHint')}</p>
              </div>

              <HanhaiMingweiFormItem name="allowUsers">
                {(field) => (
                  <MultiSelect
                    variant="inverted"
                    maxCount={100}
                    aria-label={t('gatewayAllowList')}
                    placeholder={t('gatewayAllowListPlaceholder')}
                    value={field.value ?? storedAllowUsers}
                    onValueChange={field.onChange}
                    options={memberOptions}
                  />
                )}
              </HanhaiMingweiFormItem>

              <div className="flex flex-wrap items-center gap-2">
                {restricted ? (
                  <Badge
                    variant="secondary"
                    className="text-state-warning"
                    data-testid="gateway-allow-list-restricted"
                  >
                    {t('gatewayAllowListRestricted')}
                  </Badge>
                ) : (
                  <span
                    className={SectionHintClass}
                    data-testid="gateway-allow-list-everyone"
                  >
                    {t('gatewayAllowListEveryone')}
                  </span>
                )}
                {hasUnknownUsers && (
                  <span className="text-xs text-state-warning">
                    {t('gatewayAllowListUnknown')}
                  </span>
                )}
              </div>
            </section>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={handleCancel}
                disabled={loading}
              >
                {tc('cancel')}
              </Button>
              <Button
                type="submit"
                loading={loading}
                disabled={loading || (!creating && unchanged)}
                data-testid="gateway-save"
              >
                {tc('confirm')}
              </Button>
            </DialogFooter>
          </form>
        </Form>
      </DialogContent>
    </Dialog>
  );
}

export default ModelGatewayDialog;
