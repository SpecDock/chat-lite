import { api } from '../../shared/api/client';
import type { ThemeDTO } from '../../shared/types';

export const THEME_TOKEN_KEYS = [
  'paper', 'raised', 'field', 'ink', 'inkSoft', 'hairline', 'fieldLine',
  'primary', 'primaryDeep', 'primaryForeground', 'primarySoft',
  'washRest', 'washHover', 'ring',
  'secondary', 'secondaryForeground',
  'accent', 'accentForeground',
  'destructive', 'destructiveText',
  'warning', 'warningForeground', 'warningText',
  'mediaDim', 'avatarBackdrop', 'radius',
] as const;

export type ThemeTokenKey = (typeof THEME_TOKEN_KEYS)[number];

const CACHE_KEY = 'chat-lite:theme';

function cssVarName(key: string) {
  return '--t-' + key.replace(/[A-Z]/g, char => '-' + char.toLowerCase());
}

export function applyThemeToDocument(theme: Pick<ThemeDTO, 'scheme' | 'tokens'> & { name?: string }) {
  const root = document.documentElement;
  for (const key of THEME_TOKEN_KEYS) {
    const value = theme.tokens?.[key];
    if (typeof value === 'string' && value.trim()) root.style.setProperty(cssVarName(key), value.trim());
  }
  const scheme = theme.scheme === 'dark' ? 'dark' : 'light';
  root.dataset.themeScheme = scheme;
  if (theme.name) root.dataset.themeName = theme.name;
  root.style.colorScheme = scheme;
  try {
    window.localStorage.setItem(CACHE_KEY, JSON.stringify({
      name: theme.name || '',
      scheme,
      tokens: Object.fromEntries(THEME_TOKEN_KEYS.map(key => [key, theme.tokens?.[key] || ''])),
    }));
  } catch {
    /* ignore unavailable storage */
  }
}

export function applyCachedTheme(): boolean {
  try {
    const raw = window.localStorage.getItem(CACHE_KEY);
    if (!raw) return false;
    const parsed = JSON.parse(raw) as { scheme?: string; tokens?: Record<string, string>; name?: string };
    if (!parsed.tokens || typeof parsed.tokens !== 'object') return false;
    applyThemeToDocument({
      scheme: parsed.scheme === 'dark' ? 'dark' : 'light',
      tokens: parsed.tokens,
      name: parsed.name,
    });
    return true;
  } catch {
    return false;
  }
}

let refreshing: Promise<void> | null = null;

export function refreshActiveTheme(): Promise<void> {
  if (refreshing) return refreshing;
  refreshing = api.activeTheme()
    .then(result => {
      if (result?.theme) applyThemeToDocument(result.theme);
    })
    .catch(() => undefined)
    .finally(() => {
      refreshing = null;
    });
  return refreshing;
}

export function previewTheme(theme: Pick<ThemeDTO, 'scheme' | 'tokens'>) {
  applyThemeToDocument(theme);
}
