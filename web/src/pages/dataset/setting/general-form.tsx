import { AvatarNameDescription } from '@/components/avatar-name-description';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import PageRankFormField from '@/components/page-rank-form-field';
import { HanhaiMingweiFormItem } from '@/components/hanhai-mingwei-form';
import { LanguageTranslationMap } from '@/constants/common';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { useKnowledgeBaseContext } from '../contexts/knowledge-base-context';
import { EmbeddingModelItem } from './embedding-model-form-field';

export function GeneralForm() {
  const { t } = useTranslation();
  const { knowledgeBase } = useKnowledgeBaseContext();
  const resourceTenantId = knowledgeBase?.tenant_id;

  const languageOptions = useMemo(() => {
    return Object.keys(LanguageTranslationMap).map((x) => ({
      label: x,
      value: x,
    }));
  }, []);

  return (
    <>
      <AvatarNameDescription
        avatarField="avatar"
        descriptionPlaceholder={t('knowledgeConfiguration.datasetDescription')}
      />
      <div className="items-center">
        <HanhaiMingweiFormItem
          name="language"
          label={t('common.language')}
          horizontal={true}
        >
          <SelectWithSearch
            options={languageOptions}
            triggerClassName="w-full"
            testId="ds-settings-basic-language-select"
          ></SelectWithSearch>
        </HanhaiMingweiFormItem>
      </div>
      <EmbeddingModelItem
        isEdit={true}
        resourceTenantId={resourceTenantId}
      ></EmbeddingModelItem>
      <PageRankFormField></PageRankFormField>
    </>
  );
}
