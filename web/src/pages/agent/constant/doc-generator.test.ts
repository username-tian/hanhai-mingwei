import {
  DocGeneratorFormatOptions,
  DocGeneratorKind,
  DocGeneratorKindOptions,
  DocGeneratorOutputFormat,
  DocGeneratorPath,
  DocGeneratorPathOptions,
} from './doc-generator';
import {
  ExportFileType,
  ExportFileTypeOptions,
  NodeMap,
  Operator,
  RestrictedUpstreamMap,
  initialDocGeneratorValues,
} from './index';

// What the server reads of the Document Generator node.
const ServerFields = [
  'request',
  'content',
  'output_format',
  'path',
  'kind',
  'style',
  'filename',
  'template_file',
  'thinking',
  'outputs',
];

const values = (options: { value: string }[]) => options.map((x) => x.value);

describe('the Document Generator node', () => {
  it('starts with what the server reads, and nothing else', () => {
    expect(Object.keys(initialDocGeneratorValues).sort()).toEqual(
      [...ServerFields].sort(),
    );
    expect(initialDocGeneratorValues).toMatchObject({
      output_format: DocGeneratorOutputFormat.Auto,
      path: DocGeneratorPath.Template,
      kind: DocGeneratorKind.Auto,
      thinking: false,
    });
  });

  it('offers the formats a document is made in', () => {
    expect(values(DocGeneratorFormatOptions)).toEqual([
      'auto',
      'pdf',
      'docx',
      'pptx',
      'pptx-images',
      'txt',
      'markdown',
      'html',
      'template',
    ]);
    // Every format the node may be asked for is offered.
    expect(values(DocGeneratorFormatOptions)).toEqual(
      Object.values(DocGeneratorOutputFormat),
    );
  });

  // The server refuses a spreadsheet: nothing asks for one.
  it('offers no spreadsheet', () => {
    expect(Object.values(DocGeneratorOutputFormat)).not.toContain('xlsx');
    expect(Object.values(ExportFileType)).not.toContain('xlsx');
  });

  it('offers the formats a Message is exported as', () => {
    expect(values(ExportFileTypeOptions)).toEqual([
      'pdf',
      'html',
      'md',
      'docx',
      'pptx',
      'pptx-images',
      'txt',
    ]);
    expect(values(ExportFileTypeOptions)).toEqual(
      Object.values(ExportFileType),
    );
  });

  // The server names it so in each place; the file is named like any deck.
  it('names a deck of page pictures in each list of formats', () => {
    expect(DocGeneratorOutputFormat.PptxImages).toBe(ExportFileType.PPTXImages);
    expect(DocGeneratorOutputFormat.PptxImages).toBe('pptx-images');
  });

  it('offers the ways a layout comes, and slides or a document', () => {
    expect(values(DocGeneratorPathOptions)).toEqual([
      'template',
      'free',
      'markdown',
    ]);
    expect(values(DocGeneratorKindOptions)).toEqual(['', 'slides', 'document']);
  });

  it('names each option by a text the interface has', () => {
    [
      ...DocGeneratorFormatOptions,
      ...DocGeneratorPathOptions,
      ...DocGeneratorKindOptions,
      ...ExportFileTypeOptions,
    ].forEach((option) => {
      expect(option.label).toMatch(/^flow\./);
    });
  });
});

describe('the document tools of an agent', () => {
  const tools = [Operator.GenerateDocument, Operator.ReviseDocument] as const;

  it('are named as the server names them', () => {
    expect(tools).toEqual(['GenerateDocument', 'ReviseDocument']);
  });

  it('are nodes an agent runs, reached from the beginning', () => {
    tools.forEach((tool) => {
      expect(NodeMap[tool]).toBe('ragNode');
      expect(RestrictedUpstreamMap[tool]).toEqual([Operator.Begin]);
    });
  });

  it('are apart from the Document Generator node', () => {
    tools.forEach((tool) => {
      expect(tool).not.toBe(Operator.DocGenerator);
    });
  });
});
