'use client';

import { HanhaiMingweiFormItem } from '@/components/hanhai-mingwei-form';
import { Input } from '@/components/ui/input';
import { Textarea } from '@/components/ui/textarea';
import { useTranslation } from 'react-i18next';

export function CreateDirectoryFormFields() {
  const { t } = useTranslation();

  return (
    <div className="space-y-4">
      <HanhaiMingweiFormItem
        name="name"
        label={t('common.name')}
        required
      >
        <Input placeholder={t('common.pleaseInput')} autoComplete="off" />
      </HanhaiMingweiFormItem>
      <HanhaiMingweiFormItem name="rule" label={t('knowledgeCompilation.directoryRule')}>
        <Textarea placeholder={t('common.pleaseInput')} />
      </HanhaiMingweiFormItem>
    </div>
  );
}
