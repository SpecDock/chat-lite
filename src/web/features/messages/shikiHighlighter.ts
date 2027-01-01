import { createHighlighterCore, type HighlighterCore, type LanguageRegistration, type ThemeRegistration } from 'shiki/core';
import { createOnigurumaEngine } from 'shiki/engine/oniguruma';

export const SHIKI_THEME_NAME = 'chat-lite-typora-light';
export const chatLiteTyporaLight: ThemeRegistration = {
  name: SHIKI_THEME_NAME,
  type: 'light',
  colors: {
    'editor.background': '#f7f7f7',
    'editor.foreground': '#292a2a',
  },
  settings: [
    { settings: { foreground: '#292a2a', background: '#f7f7f7' } },
    { scope: ['comment', 'punctuation.definition.comment'], settings: { foreground: '#92552d', fontStyle: 'italic' } },
    { scope: ['keyword', 'storage', 'storage.modifier', 'entity.name.tag'], settings: { foreground: '#7a007a' } },
    { scope: ['entity.name.type', 'entity.name.class', 'support.type', 'support.class'], settings: { foreground: '#0f6d65' } },
    { scope: ['entity.name.function', 'support.function', 'variable.function', 'meta.function-call'], settings: { foreground: '#1f6f5f' } },
    { scope: ['string', 'constant.other.symbol', 'markup.inline.raw'], settings: { foreground: '#174f78' } },
    { scope: ['constant.numeric', 'constant.language', 'support.constant'], settings: { foreground: '#006c73' } },
    { scope: ['keyword.operator', 'punctuation.accessor', 'punctuation.separator.key-value', 'punctuation.definition.tag', 'punctuation.definition.template-expression', 'meta.brace'], settings: { foreground: '#b4232f' } },
    { scope: ['variable', 'meta.object-literal.key', 'entity.other.attribute-name'], settings: { foreground: '#292a2a' } },
    { scope: ['invalid', 'invalid.illegal'], settings: { foreground: '#a61b29' } },
  ],
};

// 只打包常用语言：全量 235 种语言会生成约 240 个 chunk（9MB+ 构建产物），
// 常用语言覆盖绝大多数代码块，同时保持未收录语言回退为纯文本显示。
type LanguageModule = { default: LanguageRegistration[] };
const LANGUAGE_LOADERS: Record<string, () => Promise<LanguageModule>> = {
  bash: () => import('shiki/langs/bash.mjs'),
  c: () => import('shiki/langs/c.mjs'),
  cpp: () => import('shiki/langs/cpp.mjs'),
  csharp: () => import('shiki/langs/csharp.mjs'),
  css: () => import('shiki/langs/css.mjs'),
  dart: () => import('shiki/langs/dart.mjs'),
  diff: () => import('shiki/langs/diff.mjs'),
  dockerfile: () => import('shiki/langs/dockerfile.mjs'),
  go: () => import('shiki/langs/go.mjs'),
  graphql: () => import('shiki/langs/graphql.mjs'),
  html: () => import('shiki/langs/html.mjs'),
  ini: () => import('shiki/langs/ini.mjs'),
  java: () => import('shiki/langs/java.mjs'),
  javascript: () => import('shiki/langs/javascript.mjs'),
  json: () => import('shiki/langs/json.mjs'),
  jsx: () => import('shiki/langs/jsx.mjs'),
  kotlin: () => import('shiki/langs/kotlin.mjs'),
  less: () => import('shiki/langs/less.mjs'),
  lua: () => import('shiki/langs/lua.mjs'),
  makefile: () => import('shiki/langs/makefile.mjs'),
  markdown: () => import('shiki/langs/markdown.mjs'),
  nginx: () => import('shiki/langs/nginx.mjs'),
  'objective-c': () => import('shiki/langs/objective-c.mjs'),
  perl: () => import('shiki/langs/perl.mjs'),
  php: () => import('shiki/langs/php.mjs'),
  protobuf: () => import('shiki/langs/protobuf.mjs'),
  python: () => import('shiki/langs/python.mjs'),
  r: () => import('shiki/langs/r.mjs'),
  ruby: () => import('shiki/langs/ruby.mjs'),
  rust: () => import('shiki/langs/rust.mjs'),
  sass: () => import('shiki/langs/sass.mjs'),
  scala: () => import('shiki/langs/scala.mjs'),
  scss: () => import('shiki/langs/scss.mjs'),
  sql: () => import('shiki/langs/sql.mjs'),
  svelte: () => import('shiki/langs/svelte.mjs'),
  swift: () => import('shiki/langs/swift.mjs'),
  tex: () => import('shiki/langs/tex.mjs'),
  toml: () => import('shiki/langs/toml.mjs'),
  tsx: () => import('shiki/langs/tsx.mjs'),
  typescript: () => import('shiki/langs/typescript.mjs'),
  vue: () => import('shiki/langs/vue.mjs'),
  xml: () => import('shiki/langs/xml.mjs'),
  yaml: () => import('shiki/langs/yaml.mjs'),
  zig: () => import('shiki/langs/zig.mjs'),
};

const LANGUAGE_ALIAS_GROUPS: Record<string, string[]> = {
  bash: ['sh', 'shell', 'zsh', 'shellscript'],
  cpp: ['cc', 'c++', 'cxx', 'hpp'],
  csharp: ['cs', 'c#'],
  diff: ['patch'],
  dockerfile: ['docker'],
  go: ['golang'],
  graphql: ['gql'],
  html: ['htm'],
  ini: ['cfg', 'conf'],
  javascript: ['js', 'mjs', 'cjs'],
  kotlin: ['kt', 'kts'],
  makefile: ['mk'],
  markdown: ['md'],
  'objective-c': ['objc', 'objectivec', 'mm'],
  perl: ['pl'],
  protobuf: ['proto'],
  python: ['py', 'python3'],
  ruby: ['rb'],
  rust: ['rs'],
  tex: ['latex'],
  tsx: ['tsx'],
  typescript: ['ts', 'mts', 'cts'],
  xml: ['svg', 'xhtml', 'plist'],
  yaml: ['yml'],
};

const manualAliases: Record<string, string> = {
  js: 'javascript',
  jsx: 'jsx',
  ts: 'typescript',
  tsx: 'tsx',
  sh: 'bash',
  shell: 'bash',
  bash: 'bash',
  zsh: 'bash',
  cc: 'cpp',
  'c++': 'cpp',
  cpp: 'cpp',
  cs: 'csharp',
  'c#': 'csharp',
  csharp: 'csharp',
  py: 'python',
  rb: 'ruby',
  yml: 'yaml',
  md: 'markdown',
  text: 'plaintext',
  txt: 'plaintext',
  plain: 'plaintext',
  plaintext: 'plaintext',
};

const aliases = new Map<string, string>();
for (const [id, names] of Object.entries(LANGUAGE_ALIAS_GROUPS)) {
  aliases.set(id.toLowerCase(), id);
  for (const alias of names) aliases.set(alias.toLowerCase(), id);
}
for (const [alias, language] of Object.entries(manualAliases)) aliases.set(alias, language);

export type ResolvedShikiLanguage = {
  id: string;
  known: boolean;
  label: string;
};

export function resolveShikiLanguage(language?: string): ResolvedShikiLanguage {
  const requested = String(language || '').trim().toLowerCase().replace(/^language-/, '');
  const id = aliases.get(requested) || '';
  const known = Boolean(id) && id in LANGUAGE_LOADERS;
  return { id: known ? id : 'plaintext', known, label: known ? id.toUpperCase() : 'TEXT' };
}

let highlighterPromise: Promise<HighlighterCore> | undefined;
const languagePromises = new Map<string, Promise<HighlighterCore>>();

export function getShikiHighlighter() {
  if (!highlighterPromise) {
    highlighterPromise = createHighlighterCore({
      themes: [chatLiteTyporaLight],
      langs: [],
      engine: createOnigurumaEngine(import('shiki/wasm')),
    });
  }
  return highlighterPromise;
}

export function loadShikiLanguage(language?: string): Promise<{ highlighter: HighlighterCore; language: ResolvedShikiLanguage } | null> {
  const resolved = resolveShikiLanguage(language);
  if (!resolved.known) return Promise.resolve(null);

  const loader = LANGUAGE_LOADERS[resolved.id];
  let loading = languagePromises.get(resolved.id);
  if (!loading) {
    loading = getShikiHighlighter().then(async highlighter => {
      if (!highlighter.getLoadedLanguages().includes(resolved.id)) {
        const module = await loader();
        await highlighter.loadLanguage(module.default);
      }
      return highlighter;
    });
    languagePromises.set(resolved.id, loading);
  }
  return loading.then(highlighter => ({ highlighter, language: resolved }));
}
