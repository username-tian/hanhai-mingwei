import { z } from 'zod';

import { AvatarUpload } from '@/components/avatar-upload';
import { HanhaiMingweiFormItem } from '@/components/hanhai-mingwei-form';
import { Form } from '@/components/ui/form';
import { SharingVisibilityField } from '@/components/sharing';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { SharingResourceKind } from '@/interfaces/database/sharing';
import { zodResolver } from '@hookform/resolvers/zod';
import { useCallback, useEffect } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

const formSchema = z.object({
  title: z.string().min(1, {}),
  avatar: z.string().optional().nullable(),
  description: z.string().optional().nullable(),
});

export type SettingFormSchemaType = z.infer<typeof formSchema>;

export const AgentSettingId = 'agentSettingId';

type SettingFormProps = {
  submit: (values: SettingFormSchemaType) => void;
  readOnly?: boolean;
};

export function SettingForm({ submit, readOnly = false }: SettingFormProps) {
  const { t } = useTranslation('translation', { keyPrefix: 'flow.settings' });
  const { data } = useFetchAgent();

  const form = useForm<SettingFormSchemaType>({
    resolver: zodResolver(formSchema),
    defaultValues: {
      title: '',
    },
  });

  useEffect(() => {
    form.reset({
      title: data?.title,
      description: data?.description,
      avatar: data.avatar,
    });
  }, [data, form]);

  const handleSubmit = useCallback(
    (values: SettingFormSchemaType) => {
      if (!readOnly) submit(values);
    },
    [readOnly, submit],
  );

  return (
    <Form {...form}>
      <form
        onSubmit={form.handleSubmit(handleSubmit)}
        className="space-y-8"
        id={AgentSettingId}
      >
        <HanhaiMingweiFormItem name="title" label={t('title')} horizontal>
          <Input disabled={readOnly} />
        </HanhaiMingweiFormItem>
        <HanhaiMingweiFormItem
          name="avatar"
          label={t('photo')}
          horizontal
          className="!items-start"
        >
          <AvatarUpload disabled={readOnly}></AvatarUpload>
        </HanhaiMingweiFormItem>
        <HanhaiMingweiFormItem
          name="description"
          label={t('description')}
          horizontal
          className="!items-start"
        >
          <Textarea rows={4} disabled={readOnly} />
        </HanhaiMingweiFormItem>

        {data?.id && (
          <SharingVisibilityField
            kind={SharingResourceKind.Canvas}
            id={data.id}
            source={data}
          />
        )}
      </form>
    </Form>
  );
}
