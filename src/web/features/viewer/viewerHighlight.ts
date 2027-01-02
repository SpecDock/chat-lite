import { loadShikiLanguage, SHIKI_THEME_NAME } from '../messages/shikiHighlighter';

/**
 * Highlight a complete code block and return the inner HTML of the generated
 * <code> element so it can be dropped into the viewer's themed <pre> shell.
 * Returns null when the language is unavailable or highlighting fails.
 */
const VIEWER_HIGHLIGHT_MAX_CHARS = 30000;

export async function highlightToInnerHtml(code: string, language: string): Promise<string | null> {
  const requested = language.trim();
  if (!requested) return null;
  // 大文件高亮会生成海量 span，阻塞主线程并拖慢滚动，直接回退为纯文本展示。
  if (code.length > VIEWER_HIGHLIGHT_MAX_CHARS) return null;
  try {
    const result = await loadShikiLanguage(requested);
    if (!result) return null;
    const html = result.highlighter.codeToHtml(code, {
      lang: result.language.id,
      theme: SHIKI_THEME_NAME,
    });
    if (typeof DOMParser === 'undefined') return null;
    const doc = new DOMParser().parseFromString(html, 'text/html');
    const codeEl = doc.querySelector('pre code');
    return codeEl ? codeEl.innerHTML : null;
  } catch (error) {
    console.warn('[chat-lite] viewer highlight failed', error);
    return null;
  }
}
