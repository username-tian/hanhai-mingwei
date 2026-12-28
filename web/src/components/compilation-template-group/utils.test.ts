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

import { DefaultTemplateValues } from './constant';
import type { TemplateSchemaType } from './schema';
import {
  buildFormFromLockedTemplate,
  sortSectionNames,
  transformDetailToForm,
  transformGroupDetailToForm,
  transformTemplateToPayload,
} from './utils';

describe('buildFormFromLockedTemplate', () => {
  it('preserves the selected builtin name, kind, and complete config', () => {
    const form = buildFormFromLockedTemplate({
      id: 'general',
      kind: 'general',
      display_name: 'General compilation',
      description: 'Compile a knowledge base',
      config: {
        global_rules: 'Keep the source meaning',
        entity: {
          description: 'Entities',
          fields: [{ type: 'string', description: 'Entity name' }],
        },
      },
    });

    expect(form.name).toBe('General compilation');
    expect(form.templates[0]).toMatchObject({
      name: 'General compilation',
      description: 'Compile a knowledge base',
      kind: 'general',
      config: {
        kind: 'general',
        global_rules: 'Keep the source meaning',
        entity: {
          fields: [{ type: 'string', description: 'Entity name' }],
        },
      },
    });
  });
});

describe('sortSectionNames', () => {
  it('prioritizes known sections and preserves remaining order and duplicates', () => {
    expect(
      sortSectionNames([
        'claim',
        'relation',
        'claim',
        'entity',
        'concept',
        'claim',
      ]),
    ).toEqual(['entity', 'relation', 'claim', 'claim', 'concept', 'claim']);
  });
});

describe('the instruction of a wiki template', () => {
  const wiki = (config: Record<string, unknown>) =>
    ({
      ...DefaultTemplateValues,
      name: '制度 Wiki',
      kind: 'wiki',
      config: { ...DefaultTemplateValues.config, kind: 'wiki', ...config },
    }) as TemplateSchemaType;

  // An instruction once saved empty left a hidden flag off, and whatever was
  // typed into the template after that was dropped by the next save.
  it('keeps an instruction typed into a template whose own was empty', () => {
    const reopened = transformDetailToForm({
      id: 'template-1',
      name: '制度 Wiki',
      description: '',
      kind: 'wiki',
      config: { kind: 'wiki', mode: 'entity', instruction: '', example: '' },
    });
    const typed: TemplateSchemaType = {
      ...reopened,
      config: { ...reopened.config, instruction: '每页先给一句定义' },
    };

    expect(transformTemplateToPayload(typed).config).toMatchObject({
      instruction: '每页先给一句定义',
      example: '',
    });
  });

  it('saves what the fields hold and reads the same back', () => {
    const payload = transformTemplateToPayload(
      wiki({
        mode: 'topic',
        example: '  页面示例  ',
        instruction: '  每页先给一句定义  ',
      }),
    );

    expect(payload.config).toMatchObject({
      mode: 'topic',
      instruction: '每页先给一句定义',
      example: '页面示例',
    });
    expect(payload.config).not.toHaveProperty('use_blueprint');

    const reopened = transformGroupDetailToForm({
      id: 'group-1',
      name: '制度 Wiki',
      templates: [
        {
          id: 'template-1',
          name: '制度 Wiki',
          description: '',
          kind: 'wiki',
          // A template saved by the old form still carries its flag.
          config: { ...payload.config, use_blueprint: false },
        },
      ],
    });

    expect(reopened.templates[0].config).toMatchObject({
      mode: 'topic',
      instruction: '每页先给一句定义',
      example: '页面示例',
    });
    expect(reopened.templates[0].config).not.toHaveProperty('use_blueprint');
  });

  it('carries the instruction of a built-in wiki into a new template', () => {
    const form = buildFormFromLockedTemplate({
      id: 'wiki',
      kind: 'wiki',
      display_name: 'Wiki',
      description: '',
      config: { kind: 'wiki', mode: 'entity', instruction: '内置指示' },
    });

    expect(form.templates[0].config).toMatchObject({
      kind: 'wiki',
      mode: 'entity',
      instruction: '内置指示',
      example: '',
    });
  });

  it('writes no instruction into a template of another kind', () => {
    const tree: TemplateSchemaType = {
      ...DefaultTemplateValues,
      name: '目录',
      kind: 'tree',
      config: {
        ...DefaultTemplateValues.config,
        kind: 'tree',
        instruction: '不该带出去',
      },
    };

    const saved = transformTemplateToPayload(tree).config;

    expect(saved).not.toHaveProperty('instruction');
  });
});
