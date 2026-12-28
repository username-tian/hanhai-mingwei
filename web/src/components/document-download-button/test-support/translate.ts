import { get } from 'lodash';
import enDictionary from '@/locales/en';
import zhDictionary from '@/locales/zh';

type Dictionary = Record<string, unknown>;

// Says a text the way the interface does, from one of its dictionaries: a
// key that is not in the dictionary is said as its key, so that a missing
// one shows in what a test reads. The interface's own setup asks the module
// for its plugin; it is given one that does nothing.
function over(dictionary: Dictionary) {
  const t = (key: string, options?: Record<string, unknown>) => {
    const template = get(dictionary, key);
    return typeof template === 'string'
      ? template.replace(
          /\{\{(\w+)\}\}/g,
          (_, name: string) => `${options?.[name] ?? ''}`,
        )
      : key;
  };
  return {
    useTranslation: () => ({ t }),
    t,
    initReactI18next: { type: '3rdParty', init: () => {} },
  };
}

export const zhTranslation = over(zhDictionary.translation);
export const enTranslation = over(enDictionary.translation);
