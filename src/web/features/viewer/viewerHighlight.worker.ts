import { ShikiStreamTokenizer } from '@shikijs/stream';
import { loadShikiLanguage, SHIKI_THEME_NAME } from '../messages/shikiHighlighter';

type HighlightChunk = { text: string; newlineEnded: boolean };
type HighlightRequest = { id: number; language: string; chunks: HighlightChunk[] };
type HighlightResponse = { id: number; index?: number; html?: string; done?: boolean; failed?: boolean };

type WorkerScope = {
  onmessage: ((event: MessageEvent<HighlightRequest>) => void) | null;
  postMessage: (message: HighlightResponse) => void;
};

const scope = self as unknown as WorkerScope;

type ViewerToken = { content: string; color?: string; fontStyle?: number };

function escapeCodeHtml(text: string) {
  return text.replace(/[&<>]/g, char => (char === '&' ? '&amp;' : char === '<' ? '&lt;' : '&gt;'));
}

function tokensToHtml(tokens: readonly ViewerToken[]) {
  let html = '';
  for (const token of tokens) {
    if (!token.content) continue;
    const content = escapeCodeHtml(token.content);
    const styles: string[] = [];
    if (token.color) styles.push(`color:${token.color}`);
    const fontStyle = token.fontStyle || 0;
    if (fontStyle & 1) styles.push('font-style:italic');
    if (fontStyle & 2) styles.push('font-weight:700');
    if (fontStyle & 4) styles.push('text-decoration:underline');
    html += styles.length ? `<span style="${styles.join(';')}">${content}</span>` : content;
  }
  return html;
}

scope.onmessage = async (event: MessageEvent<HighlightRequest>) => {
  const { id, language, chunks } = event.data;
  try {
    const result = await loadShikiLanguage(language);
    if (!result) {
      scope.postMessage({ id, failed: true });
      return;
    }
    const tokenizer = new ShikiStreamTokenizer({
      highlighter: result.highlighter,
      lang: result.language.id,
      theme: SHIKI_THEME_NAME,
    });
    for (let index = 0; index < chunks.length; index += 1) {
      const chunk = chunks[index];
      const update = await tokenizer.enqueue(chunk.text);
      const tokens = index === chunks.length - 1 && !chunk.newlineEnded
        ? [...update.stable, ...update.unstable]
        : update.stable;
      scope.postMessage({
        id,
        index,
        html: tokensToHtml(tokens),
        done: index === chunks.length - 1,
      });
    }
  } catch {
    scope.postMessage({ id, failed: true });
  }
};
