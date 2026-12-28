/**
 * Design tokens for the built-in themes. Every theme drives both the slide deck
 * and the document page so one style looks consistent across formats.
 */
import type { ThemeId } from './constants.js';

export interface Theme {
  readonly label: string;
  readonly vars: Readonly<Record<string, string>>;
}

/**
 * Design tokens for the built-in themes. Every theme drives both the slide deck
 * and the document page so one style looks consistent across formats.
 *
 * Besides the page's colours a theme names a third accent, so that cards side by
 * side need not all be one colour, and the three discs of a slide cover: a large
 * one a little off the cover's own colour, a bright one and a dark one. Each is
 * one flat solid colour, never a translucent one, so the editable PowerPoint
 * draws it with a shape of its own and it looks the same there.
 */
export const themes: Readonly<Record<ThemeId, Theme>> = {
  navy: {
    label: '深蓝商务',
    vars: {
      bg: '#ffffff',
      fg: '#1f2937',
      muted: '#6b7280',
      accent: '#1e3a8a',
      'accent-2': '#2563eb',
      'accent-3': '#0f766e',
      'on-accent': '#ffffff',
      card: '#f3f6fb',
      line: '#dbe3ef',
      coverBg: '#1e3a8a',
      coverFg: '#ffffff',
      coverMuted: '#c7d2fe',
      coverArt: '#2747a0',
      coverArt2: '#2563eb',
      coverArt3: '#16296b',
    },
  },
  dark: {
    label: '深色科技',
    vars: {
      bg: '#0f172a',
      fg: '#e5e7eb',
      muted: '#94a3b8',
      accent: '#22d3ee',
      'accent-2': '#818cf8',
      'accent-3': '#34d399',
      'on-accent': '#05262b',
      card: '#1e293b',
      line: '#334155',
      coverBg: '#020617',
      coverFg: '#ffffff',
      coverMuted: '#a5b4fc',
      coverArt: '#131f47',
      coverArt2: '#1fbed6',
      coverArt3: '#2a3780',
    },
  },
  fresh: {
    label: '浅色清新',
    vars: {
      bg: '#fffdf8',
      fg: '#292524',
      muted: '#78716c',
      accent: '#0f766e',
      'accent-2': '#ea580c',
      'accent-3': '#2563eb',
      'on-accent': '#ffffff',
      card: '#f0fdfa',
      line: '#ccfbf1',
      coverBg: '#0f766e',
      coverFg: '#ffffff',
      coverMuted: '#ccfbf1',
      coverArt: '#17857c',
      coverArt2: '#ea580c',
      coverArt3: '#3d9992',
    },
  },
};

export const themeNames: ThemeId[] = ['navy', 'dark', 'fresh'];

export const themeLabel = (id: ThemeId): string => themes[id].label;
