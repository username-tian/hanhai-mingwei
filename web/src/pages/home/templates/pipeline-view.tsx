import { CreateAgentDialog } from '@/components/agent-creation/create-agent-dialog';
import { FormSchemaType } from '@/components/agent-creation/create-agent-form';
import { useCopyBuiltinPipeline } from '@/components/agent-creation/hooks/use-copy-builtin-pipeline';
import { TemplateCard } from '@/components/template-card';
import { FlowType } from '@/constants/agent';
import { TemplateCardLayout } from '@/constants/template-card';
import { useFetchBuiltinPipelines } from '@/hooks/use-agent-request';
import { IBuiltinPipeline } from '@/interfaces/database/agent';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { TemplateGrid } from './template-grid';

function PipelineTemplateCard({
  template,
  onUse,
}: {
  template: IBuiltinPipeline;
  onUse: (template: IBuiltinPipeline) => void;
}) {
  const { t } = useTranslation();
  const handleUse = useCallback(() => {
    onUse(template);
  }, [onUse, template]);

  // The API always returns English; localized text overrides it by id.
  const title = t(`flow.builtinPipeline.${template.id}.title`, {
    defaultValue: template.title,
  });
  const description = t(`flow.builtinPipeline.${template.id}.description`, {
    defaultValue: template.description,
  });

  return (
    <TemplateCard
      name={title}
      description={description}
      onUse={handleUse}
      layout={TemplateCardLayout.FooterAction}
    />
  );
}

export function PipelineView() {
  const { data, loading } = useFetchBuiltinPipelines();
  const { copy, copying } = useCopyBuiltinPipeline();
  const [selectedPipeline, setSelectedPipeline] = useState<IBuiltinPipeline>();
  const templates = data.canvas;

  const showCreateDialog = useCallback((template: IBuiltinPipeline) => {
    setSelectedPipeline(template);
  }, []);

  const hideCreateDialog = useCallback(() => {
    setSelectedPipeline(undefined);
  }, []);

  const handleCreate = useCallback(
    async (payload: FormSchemaType) => {
      if (!selectedPipeline) return;
      const result = await copy({
        id: selectedPipeline.id,
        title: selectedPipeline.title,
        name: payload.name,
      });
      if (result) {
        hideCreateDialog();
      }
    },
    [copy, hideCreateDialog, selectedPipeline],
  );

  return (
    <>
      <TemplateGrid loading={loading} isEmpty={templates.length === 0}>
        {templates.map((template) => (
          <PipelineTemplateCard
            key={template.id}
            template={template}
            onUse={showCreateDialog}
          />
        ))}
      </TemplateGrid>

      {selectedPipeline && (
        <CreateAgentDialog
          loading={copying}
          visible
          hideModal={hideCreateDialog}
          selectedType={FlowType.Flow}
          onOk={handleCreate}
        />
      )}
    </>
  );
}
