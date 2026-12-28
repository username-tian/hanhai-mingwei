import { type Node } from '@xyflow/react';
import { useMemo } from 'react';
import {
  DocGeneratorKind,
  DocGeneratorOutputFormat,
  DocGeneratorPath,
} from '../../constant/doc-generator';
import { initialDocGeneratorValues } from '../../constant';

export const useValues = (node?: Node) => {
  const values = useMemo(() => {
    const nextValues = {
      ...initialDocGeneratorValues,
      ...(node?.data.form ?? {}),
    };

    // A canvas saved before the format list changed may name a format that
    // is not made any more; it starts from the default again.
    const oneOf = <T extends string>(allowed: readonly T[], value: unknown) =>
      (allowed as readonly string[]).includes(value as string)
        ? (value as T)
        : undefined;

    return {
      ...nextValues,
      output_format:
        oneOf(
          Object.values(DocGeneratorOutputFormat),
          nextValues.output_format,
        ) ?? initialDocGeneratorValues.output_format,
      path:
        oneOf(Object.values(DocGeneratorPath), nextValues.path) ??
        initialDocGeneratorValues.path,
      kind:
        oneOf(Object.values(DocGeneratorKind), nextValues.kind) ??
        initialDocGeneratorValues.kind,
      request: nextValues.request ?? '',
      template_file: nextValues.template_file ?? '',
      style: nextValues.style ?? '',
      thinking: nextValues.thinking === true,
      outputs: initialDocGeneratorValues.outputs,
    };
  }, [node?.data.form]);

  return values;
};
