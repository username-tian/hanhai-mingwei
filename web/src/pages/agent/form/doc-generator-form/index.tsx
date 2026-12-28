import { HanhaiMingweiFormItem } from '@/components/hanhai-mingwei-form';
import { FormContainer } from '@/components/form-container';
import { Form } from '@/components/ui/form';
import { Input } from '@/components/ui/input';
import { SelectWithSearch } from '@/components/originui/select-with-search';
import { SwitchFormField } from '@/components/switch-form-field';
import { zodResolver } from '@hookform/resolvers/zod';
import i18n from '@/locales/config';
import { memo, useMemo } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslation } from 'react-i18next';
import { z } from 'zod';
import {
  DocGeneratorFormatOptions,
  DocGeneratorKind,
  DocGeneratorKindOptions,
  DocGeneratorOutputFormat,
  DocGeneratorPath,
  DocGeneratorPathOptions,
} from '../../constant/doc-generator';
import { INextOperatorForm } from '../../interface';
import { FormWrapper } from '../components/form-wrapper';
import { Output, transferOutputs } from '../components/output';
import { PromptEditor } from '../components/prompt-editor';
import { useValues } from './use-values';
import { useWatchFormChange } from './use-watch-form-change';

// What the server reads of the node. One of the request and the content is
// needed: with a request a model writes the document from the content, and
// with content alone the content is the document and is only laid out.
const DocGeneratorFormSchema = z
  .object({
    request: z.string(),
    content: z.string(),
    output_format: z.nativeEnum(DocGeneratorOutputFormat),
    path: z.nativeEnum(DocGeneratorPath),
    kind: z.nativeEnum(DocGeneratorKind),
    filename: z.string(),
    template_file: z.string(),
    style: z.string(),
    thinking: z.boolean(),
    outputs: z.record(z.any()),
  })
  .superRefine((values, ctx) => {
    if (!values.request.trim() && !values.content.trim()) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['content'],
        message: i18n.t('flow.docGeneratorContentRequired'),
      });
    }
    // A template is filled, so the uploaded file to fill must be named.
    if (
      values.output_format === DocGeneratorOutputFormat.Template &&
      !values.template_file.trim()
    ) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['template_file'],
        message: i18n.t('flow.docGeneratorTemplateRequired'),
      });
    }
  });

type DocGeneratorFormValues = z.infer<typeof DocGeneratorFormSchema>;

function DocGeneratorForm({ node }: INextOperatorForm) {
  const { t } = useTranslation();
  const values = useValues(node);

  const form = useForm<DocGeneratorFormValues>({
    defaultValues: values,
    resolver: zodResolver(DocGeneratorFormSchema),
  });

  const outputFormat = form.watch('output_format');
  // A template is filled as it is: it has neither a layout path nor a kind.
  const isTemplate = outputFormat === DocGeneratorOutputFormat.Template;

  const outputList = useMemo(() => {
    return transferOutputs(values.outputs);
  }, [values.outputs]);

  const formatOptions = useMemo(
    () =>
      DocGeneratorFormatOptions.map((option) => ({
        label: t(option.label),
        value: option.value,
      })),
    [t],
  );

  const pathOptions = useMemo(
    () =>
      DocGeneratorPathOptions.map((option) => ({
        label: t(option.label),
        value: option.value,
      })),
    [t],
  );

  const kindOptions = useMemo(
    () =>
      DocGeneratorKindOptions.map((option) => ({
        label: t(option.label),
        value: option.value,
      })),
    [t],
  );

  useWatchFormChange(node?.id, form);

  return (
    <Form {...form}>
      <FormWrapper>
        <FormContainer>
          <HanhaiMingweiFormItem
            label={t('flow.docGeneratorRequest')}
            name="request"
            tooltip={t('flow.docGeneratorRequestTip')}
          >
            <PromptEditor
              showToolbar={true}
              placeholder={t('flow.docGeneratorRequestPlaceholder')}
            ></PromptEditor>
          </HanhaiMingweiFormItem>

          <HanhaiMingweiFormItem
            label={t('flow.content')}
            name="content"
            tooltip={
              isTemplate
                ? t('flow.docGeneratorTemplateContentTip')
                : t('flow.docGeneratorContentTip')
            }
          >
            <PromptEditor
              showToolbar={true}
              placeholder={
                isTemplate
                  ? t('flow.docGeneratorTemplateContentPlaceholder')
                  : t('flow.docGeneratorContentPlaceholder')
              }
            ></PromptEditor>
          </HanhaiMingweiFormItem>

          <HanhaiMingweiFormItem
            label={t('flow.outputFormat')}
            name="output_format"
          >
            <SelectWithSearch
              options={formatOptions}
              allowClear={false}
            ></SelectWithSearch>
          </HanhaiMingweiFormItem>

          <HanhaiMingweiFormItem label={t('flow.filename')} name="filename">
            <Input placeholder={t('flow.filenamePlaceholder')}></Input>
          </HanhaiMingweiFormItem>

          {isTemplate ? (
            <HanhaiMingweiFormItem
              label={t('flow.docGeneratorTemplateFile')}
              name="template_file"
              tooltip={t('flow.docGeneratorTemplateFileTip')}
            >
              <Input
                placeholder={t('flow.docGeneratorTemplateFilePlaceholder')}
              ></Input>
            </HanhaiMingweiFormItem>
          ) : (
            <>
              <HanhaiMingweiFormItem
                label={t('flow.docGeneratorPath')}
                name="path"
                tooltip={t('flow.docGeneratorPathTip')}
              >
                <SelectWithSearch options={pathOptions}></SelectWithSearch>
              </HanhaiMingweiFormItem>

              <HanhaiMingweiFormItem
                label={t('flow.docGeneratorKind')}
                name="kind"
              >
                <SelectWithSearch options={kindOptions}></SelectWithSearch>
              </HanhaiMingweiFormItem>
            </>
          )}

          <HanhaiMingweiFormItem
            label={t('flow.docGeneratorStyle')}
            name="style"
          >
            <Input placeholder={t('flow.docGeneratorStylePlaceholder')}></Input>
          </HanhaiMingweiFormItem>

          <SwitchFormField
            vertical={false}
            label={t('flow.docGeneratorThinking')}
            tooltip={t('flow.docGeneratorThinkingTip')}
            name="thinking"
          />
        </FormContainer>
      </FormWrapper>
      <div className="p-5">
        <Output list={outputList} isFormRequired></Output>
      </div>
    </Form>
  );
}

export default memo(DocGeneratorForm);
