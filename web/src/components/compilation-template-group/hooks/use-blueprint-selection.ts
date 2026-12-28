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

import { SelectWithSearchFlagOptionType } from '@/components/originui/select-with-search';
import {
  ICompilationTemplateBuiltin,
  ICompilationTemplateConfig,
  IWikiPreset,
} from '@/interfaces/database/compilation-template';
import { capitalize, lowerCase } from 'lodash';
import { useCallback, useMemo } from 'react';
import { UseFormReturn, useWatch } from 'react-hook-form';

import { FormSchemaType } from '../schema';

export const CustomBlueprintValue = '__custom__';

type UseBlueprintSelectionParams = {
  form: UseFormReturn<FormSchemaType>;
  selectedTemplateIndex: number;
  presets: IWikiPreset[];
  builtins: ICompilationTemplateBuiltin[];
};

const isSameBlueprintContent = (
  preset: IWikiPreset,
  instruction: string,
  example: string,
) =>
  preset.instruction.trim() === instruction.trim() &&
  preset.example.trim() === example.trim();

const builtinBlueprint = (config: ICompilationTemplateConfig | undefined) => ({
  instruction:
    typeof config?.instruction === 'string' ? config.instruction : '',
  example: typeof config?.example === 'string' ? config.example : '',
});

export function useBlueprintSelection({
  form,
  selectedTemplateIndex,
  presets,
  builtins,
}: UseBlueprintSelectionParams) {
  const kindPath = `templates.${selectedTemplateIndex}.kind` as const;
  const instructionPath =
    `templates.${selectedTemplateIndex}.config.instruction` as const;
  const examplePath =
    `templates.${selectedTemplateIndex}.config.example` as const;

  const kind = useWatch({
    control: form.control,
    name: kindPath,
  });
  const instruction = useWatch({
    control: form.control,
    name: instructionPath,
  });
  const example = useWatch({
    control: form.control,
    name: examplePath,
  });

  // The choice shown is the preset the two fields hold, and Custom for
  // anything else: it follows what was typed, not what was picked last.
  const selectedValue = useMemo(() => {
    const currentInstruction = String(instruction ?? '');
    const currentExample = String(example ?? '');
    if (!currentInstruction.trim() && !currentExample.trim()) {
      return CustomBlueprintValue;
    }
    return (
      presets.find((preset) =>
        isSameBlueprintContent(preset, currentInstruction, currentExample),
      )?.id ?? CustomBlueprintValue
    );
  }, [instruction, example, presets]);

  const options = useMemo<SelectWithSearchFlagOptionType[]>(
    () => [
      ...presets.map((preset) => ({
        label: capitalize(lowerCase(preset.id)),
        value: preset.id,
      })),
      { label: 'Custom', value: CustomBlueprintValue },
    ],
    [presets],
  );

  const handleSelect = useCallback(
    (value: string) => {
      if (value === selectedValue) return;
      const next =
        value === CustomBlueprintValue
          ? builtinBlueprint(
              builtins.find((template) => template.kind === kind)?.config,
            )
          : presets.find((item) => item.id === value);
      if (!next) return;
      form.setValue(instructionPath, next.instruction, {
        shouldValidate: false,
      });
      form.setValue(examplePath, next.example, {
        shouldValidate: false,
      });
    },
    [
      builtins,
      form,
      instructionPath,
      kind,
      examplePath,
      presets,
      selectedValue,
    ],
  );

  return {
    selectedValue,
    options,
    handleSelect,
    instructionPath,
    examplePath,
  };
}
