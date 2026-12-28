import {
  GeneratedDocumentErrorKey,
  isModelGatewayMessage,
} from '@/utils/generated-document-error';
import { get } from 'lodash';
import enDictionary from '../en';
import zhDictionary from '../zh';

type Dictionary = Record<string, unknown>;

const flatten = (
  dictionary: Dictionary,
  base = '',
  keys = new Set<string>(),
) => {
  Object.entries(dictionary).forEach(([key, value]) => {
    const path = base ? `${base}.${key}` : key;
    if (value && typeof value === 'object') {
      flatten(value as Dictionary, path, keys);
    } else {
      keys.add(path);
    }
  });
  return keys;
};

const zh = flatten(zhDictionary.translation as Dictionary);
const en = flatten(enDictionary.translation as Dictionary);
const text = (dictionary: unknown, key: string) =>
  get(dictionary, key) as string;

// Every text of the document generation: its own, what the Document Generator
// node and the document tools of an agent are named by, and what a Message is
// exported as.
const keys = [...zh].filter(
  (key) =>
    key.startsWith('generatedDocument.') ||
    /^flow\.(docGenerator|generateDocument|reviseDocument|exportFileType)(?![a-z])/.test(
      key,
    ) ||
    key === 'flow.documents',
);

describe('the texts of the document generation', () => {
  it('are asked for by key, in each place the feature shows them', () => {
    expect(keys).toEqual(
      expect.arrayContaining([
        'generatedDocument.title',
        'generatedDocument.status.expired',
        'generatedDocument.error.alreadySaved',
        'generatedDocument.list.title',
        'flow.docGenerator',
        'flow.docGeneratorRequest',
        'flow.docGeneratorFormatPptxImages',
        'flow.exportFileTypePptxImages',
        'flow.generateDocument',
        'flow.reviseDocumentDescription',
      ]),
    );
  });

  it.each([
    ['Chinese', zh, zhDictionary.translation],
    ['English', en, enDictionary.translation],
  ])('are all said in %s', (_language, known, dictionary) => {
    keys.forEach((key) => {
      expect(known.has(key)).toBe(true);
      expect(text(dictionary, key)).not.toBe('');
    });
  });

  it('say the same things in Chinese and in English', () => {
    const english = [...en].filter((key) => keys.includes(key));
    expect(english.sort()).toEqual([...keys].sort());
  });

  it('are no longer asked for what the server no longer reads', () => {
    [
      'flow.fontSizeMin',
      'flow.contentRequired',
      'flow.contentPlaceholder',
      'flow.fontSize',
      'flow.addPageNumbers',
      'flow.addTimestamp',
      'flow.watermarkText',
      'flow.headerText',
      'flow.footerText',
    ].forEach((key) => {
      expect(zh.has(key)).toBe(false);
      expect(en.has(key)).toBe(false);
    });
  });
});

describe('the texts that are chosen by a value', () => {
  it.each([
    ['Chinese', zhDictionary.translation],
    ['English', enDictionary.translation],
  ])('name each state, format and failure in %s', (_language, dictionary) => {
    ['pending', 'running', 'ready', 'failed', 'expired', 'saved'].forEach(
      (status) => {
        expect(
          text(dictionary, `generatedDocument.status.${status}`),
        ).toBeTruthy();
      },
    );
    [
      'docx',
      'pptx',
      'pptx-images',
      'pdf',
      'markdown',
      'html',
      'txt',
      'template',
      'xlsx',
      'unknown',
    ].forEach((format) => {
      expect(
        text(dictionary, `generatedDocument.format.${format}`),
      ).toBeTruthy();
    });
    Object.values(GeneratedDocumentErrorKey).forEach((key) => {
      expect(text(dictionary, `generatedDocument.error.${key}`)).toBeTruthy();
    });
  });

  // The two decks are told apart by their names alone: their files are named
  // and typed alike.
  it.each([
    ['Chinese', zhDictionary.translation, 'PPT（图片版）'],
    ['English', enDictionary.translation, 'PowerPoint (images)'],
  ])(
    'names a deck of page pictures apart in %s',
    (_language, dictionary, name) => {
      expect(text(dictionary, 'generatedDocument.format.pptx-images')).toBe(
        name,
      );
      expect(text(dictionary, 'generatedDocument.format.pptx')).not.toBe(name);
      expect(text(dictionary, 'flow.docGeneratorFormatPptxImages')).toMatch(
        /图片版|\(images\)/,
      );
      expect(text(dictionary, 'flow.exportFileTypePptxImages')).toMatch(
        /图片版|\(images\)/,
      );
    },
  );

  it('name the document tools by the key the picker asks for', () => {
    // The picker names a tool after itself, starting in lower case, and says
    // of it what the text of `<name>Description` says.
    ['GenerateDocument', 'ReviseDocument'].forEach((tool) => {
      const name = `flow.${tool.charAt(0).toLowerCase()}${tool.slice(1)}`;
      [zhDictionary.translation, enDictionary.translation].forEach(
        (dictionary) => {
          expect(text(dictionary, name)).toBeTruthy();
          expect(text(dictionary, `${name}Description`)).toBeTruthy();
        },
      );
    });
  });
});

describe('isModelGatewayMessage', () => {
  it('is not said of the texts the interface says itself', () => {
    // A text of the interface is never mistaken for what the gateway said.
    [zhDictionary.translation, enDictionary.translation].forEach(
      (dictionary) => {
        Object.values(GeneratedDocumentErrorKey).forEach((key) => {
          expect(
            isModelGatewayMessage(
              text(dictionary, `generatedDocument.error.${key}`),
            ),
          ).toBe(false);
        });
      },
    );
  });
});
