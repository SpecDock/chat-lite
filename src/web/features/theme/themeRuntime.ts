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
  'sidebar', 'sidebarForeground', 'sidebarForegroundMuted', 'sidebarBorder',
  'sidebarItem', 'sidebarItemHover', 'sidebarItemActive',
  'sidebarAccent', 'sidebarAccentForeground',
  'topbar', 'topbarForeground', 'topbarMuted',
  'assistantBubble', 'userBubble', 'userBubbleForeground',
  'overlay', 'success', 'link', 'codeBackground', 'codeForeground',
  'fontBody', 'fontDisplay', 'fontCode',
] as const;

export type ThemeTokenKey = (typeof THEME_TOKEN_KEYS)[number];

/** Free / open-source font families that themes may pick as their primary font. */
export const OPEN_SOURCE_FONTS = [
  'Inter', 'Roboto', 'Open Sans', 'Lato', 'Montserrat', 'Poppins', 'Nunito', 'Work Sans',
  'DM Sans', 'Manrope', 'Space Grotesk', 'IBM Plex Sans', 'Source Sans 3', 'Noto Sans',
  'Playfair Display', 'Merriweather', 'Lora', 'Libre Baskerville', 'Cormorant Garamond',
  'EB Garamond', 'Cinzel', 'DM Serif Display', 'Noto Serif', 'Source Serif 4',
  'JetBrains Mono', 'Fira Code', 'Source Code Pro', 'IBM Plex Mono', 'Roboto Mono',
  'Space Mono', 'Inconsolata', 'Ubuntu Mono', 'Noto Sans Mono',
  'Noto Sans SC', 'Noto Serif SC', 'ZCOOL XiaoWei', 'ZCOOL QingKe HuangYou', 'ZCOOL KuaiLe',
  'Ma Shan Zheng', 'Long Cang', 'Zhi Mang Xing', 'Liu Jian Mao Cao',
];

const OPEN_SOURCE_FONT_SET = new Set(OPEN_SOURCE_FONTS.map(name => name.toLowerCase()));
const FONT_TOKEN_KEYS = ['fontBody', 'fontDisplay', 'fontCode'] as const;
const loadedFontLinks = new Map<string, HTMLLinkElement>();

const CACHE_KEY = 'chat-lite:theme';

function cssVarName(key: string) {
  return '--t-' + key.replace(/[A-Z]/g, char => '-' + char.toLowerCase());
}

function primaryFontFamily(value: string | undefined) {
  if (!value) return '';
  const first = value.split(',')[0]?.trim().replace(/^["']|["']$/g, '').trim() || '';
  return first;
}

function ensureFontLoaded(family: string) {
  const key = family.toLowerCase();
  if (!OPEN_SOURCE_FONT_SET.has(key) || loadedFontLinks.has(key) || typeof document === 'undefined') return;
  const link = document.createElement('link');
  link.rel = 'stylesheet';
  link.dataset.themeFont = family;
  const query = encodeURIComponent(family).replace(/%20/g, '+');
  link.href = `https://fonts.googleapis.com/css2?family=${query}&display=swap`;
  let triedFallback = false;
  link.addEventListener('error', () => {
    if (triedFallback) return;
    triedFallback = true;
    // Mainland-friendly Google Fonts mirror fallback; if it also fails the CSS stack falls back to system fonts.
    link.href = `https://fonts.font.im/css?family=${query}`;
  });
  document.head.appendChild(link);
  loadedFontLinks.set(key, link);
}

function ensureThemeFonts(tokens?: Record<string, string>) {
  if (!tokens) return;
  for (const key of FONT_TOKEN_KEYS) {
    const family = primaryFontFamily(tokens[key]);
    if (family) ensureFontLoaded(family);
  }
}

export function applyThemeToDocument(theme: Pick<ThemeDTO, 'scheme' | 'tokens'> & { name?: string }) {
  const root = document.documentElement;
  const tokens = theme.tokens || {};
  for (const key of THEME_TOKEN_KEYS) {
    const value = tokens[key];
    if (typeof value === 'string' && value.trim()) root.style.setProperty(cssVarName(key), value.trim());
    else root.style.removeProperty(cssVarName(key));
  }
  ensureThemeFonts(tokens);
  const scheme = theme.scheme === 'dark' ? 'dark' : 'light';
  root.dataset.themeScheme = scheme;
  if (theme.name) root.dataset.themeName = theme.name;
  root.style.colorScheme = scheme;
  try {
    window.localStorage.setItem(CACHE_KEY, JSON.stringify({
      name: theme.name || '',
      scheme,
      tokens: Object.fromEntries(THEME_TOKEN_KEYS.map(key => [key, tokens[key] || ''])),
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
