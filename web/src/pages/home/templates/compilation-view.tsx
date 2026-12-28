import { CreateCompilationTemplateGroupDialog } from '@/components/create-compilation-template-group-dialog';
import { TemplateCard } from '@/components/template-card';
import { TemplateCardLayout } from '@/constants/template-card';
import { useNavigatePage } from '@/hooks/logic-hooks/navigate-hooks';
import { useFetchBuiltinCompilationTemplates } from '@/hooks/use-compilation-template-request';
import {
  ICompilationTemplateBuiltin,
  ICompilationTemplateGroup,
} from '@/interfaces/database/compilation-template';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { TemplateGrid } from './template-grid';

function CompilationTemplateCard({
  template,
  onUse,
}: {
  template: ICompilationTemplateBuiltin;
  onUse: (template: ICompilationTemplateBuiltin) => void;
}) {
  const { t } = useTranslation();
  const handleUse = useCallback(() => {
    onUse(template);
  }, [onUse, template]);

  // The API always returns English; localized text overrides it by kind.
  const title = t(`flow.builtinCompilation.${template.kind}.title`, {
    defaultValue: template.display_name,
  });
  const description = t(
    `flow.builtinCompilation.${template.kind}.description`,
    {
      defaultValue: template.description,
    },
  );

  return (
    <TemplateCard
      name={title}
      description={description}
      onUse={handleUse}
      layout={TemplateCardLayout.FooterAction}
    />
  );
}

export function CompilationView() {
  const { data, loading } = useFetchBuiltinCompilationTemplates();
  const { navigateToCompilationEditor } = useNavigatePage();
  const [selectedTemplate, setSelectedTemplate] =
    useState<ICompilationTemplateBuiltin>();
  const templates = data;

  const showCreateDialog = useCallback(
    (template: ICompilationTemplateBuiltin) => {
      setSelectedTemplate(template);
    },
    [],
  );

  const hideCreateDialog = useCallback(() => {
    setSelectedTemplate(undefined);
  }, []);

  const handleOpenChange = useCallback(
    (open: boolean) => {
      if (!open) {
        hideCreateDialog();
      }
    },
    [hideCreateDialog],
  );

  const handleCreated = useCallback(
    (group: ICompilationTemplateGroup) => {
      hideCreateDialog();
      navigateToCompilationEditor(group.id);
    },
    [hideCreateDialog, navigateToCompilationEditor],
  );

  return (
    <>
      <TemplateGrid loading={loading} isEmpty={templates.length === 0}>
        {templates.map((template) => (
          <CompilationTemplateCard
            key={template.id}
            template={template}
            onUse={showCreateDialog}
          />
        ))}
      </TemplateGrid>

      {selectedTemplate && (
        <CreateCompilationTemplateGroupDialog
          key={selectedTemplate.id}
          open
          onOpenChange={handleOpenChange}
          onCreated={handleCreated}
          lockedTemplate={selectedTemplate}
        />
      )}
    </>
  );
}
