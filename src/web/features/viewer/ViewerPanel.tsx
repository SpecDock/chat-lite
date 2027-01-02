import { memo, useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import DOMPurify from 'dompurify';
import MarkdownIt from 'markdown-it';
import taskLists from 'markdown-it-task-lists';
import { Download, X } from 'lucide-react';
import DownloadLink from '../../shared/DownloadLink';
import { FileTypeIcon } from '../messages/fileTypeIcon';
import { highlightToInnerHtml } from './viewerHighlight';
import { formatViewerSize, viewerKindLabel, type ViewerFile } from './viewerFile';
import './viewer.css';

const TEXT_PREVIEW_LIMIT = 2 * 1024 * 1024;
const VIEWER_WIDTH_KEY = 'chat-lite:viewer-width';
const MIN_VIEWER_WIDTH = 320;
const MAX_VIEWER_WIDTH = 720;
const DEFAULT_VIEWER_WIDTH = 440;

const viewerMarkdown = new MarkdownIt({
  html: true,
  linkify: true,
  typographer: false,
  breaks: false,
});
viewerMarkdown.use(taskLists, { enabled: false, label: true, labelAfter: true });
const defaultLinkOpen = viewerMarkdown.renderer.rules.link_open;
viewerMarkdown.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const token = tokens[idx];
  token.attrSet('target', '_blank');
  token.attrSet('rel', 'noopener noreferrer');
  return defaultLinkOpen ? defaultLinkOpen(tokens, idx, options, env, self) : self.renderToken(tokens, idx, options);
};

function renderViewerMarkdown(content: string) {
  const raw = viewerMarkdown.render(content);
  return DOMPurify.sanitize(raw, {
    USE_PROFILES: { html: true },
    ADD_ATTR: ['target', 'rel'],
  });
}

function ViewerMarkdown({ content }: { content: string }) {
  const html = useMemo(() => renderViewerMarkdown(content), [content]);
  const rootRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    let cancelled = false;
    const blocks = Array.from(root.querySelectorAll<HTMLElement>('pre > code'));
    for (const codeEl of blocks) {
      const languageClass = Array.from(codeEl.classList).find(name => name.startsWith('language-'));
      const language = languageClass?.slice('language-'.length);
      if (!language) continue;
      const source = codeEl.textContent || '';
      void highlightToInnerHtml(source, language).then(inner => {
        if (cancelled || !inner) return;
        codeEl.innerHTML = inner;
      });
    }
    return () => { cancelled = true; };
  }, [html]);

  return <div className="markdown viewer-markdown" ref={rootRef} dangerouslySetInnerHTML={{ __html: html }} />;
}

const VIEWER_HIGHLIGHT_LIMIT = 500_000;
const FIRST_CHUNK_CHARS = 1400;
const NEXT_CHUNK_CHARS = 1800;

type CodeChunk = { text: string; newlineEnded: boolean };

function splitCodeChunks(code: string) {
  const chunks: CodeChunk[] = [];
  let start = 0;
  let highlightSafe = true;
  while (start < code.length) {
    const limit = chunks.length === 0 ? FIRST_CHUNK_CHARS : NEXT_CHUNK_CHARS;
    let end = Math.min(code.length, start + limit);
    let newlineEnded = false;
    if (end < code.length) {
      const newline = code.lastIndexOf('\n', end - 1);
      if (newline >= start) {
        end = newline + 1;
        newlineEnded = true;
      } else {
        // 超长单行（压缩代码等）仍按体积分段显示，但跳过语法高亮以保持流畅。
        highlightSafe = false;
      }
    } else {
      newlineEnded = code[end - 1] === '\n';
    }
    chunks.push({ text: code.slice(start, end), newlineEnded });
    start = end;
  }
  return { chunks, highlightSafe };
}

function scheduleIdleTask(task: () => void) {
  if (typeof window !== 'undefined' && typeof window.requestIdleCallback === 'function') {
    const id = window.requestIdleCallback(task, { timeout: 120 });
    return () => window.cancelIdleCallback(id);
  }
  const id = window.setTimeout(task, 16);
  return () => window.clearTimeout(id);
}

type HighlightResponse = { id: number; index?: number; html?: string; done?: boolean; failed?: boolean };

let highlightWorker: Worker | null = null;
let highlightRequestId = 0;
const highlightSubscribers = new Map<number, (response: HighlightResponse) => void>();

function getHighlightWorker() {
  if (!highlightWorker) {
    highlightWorker = new Worker(new URL('./viewerHighlight.worker.ts', import.meta.url), { type: 'module' });
    highlightWorker.onmessage = (event: MessageEvent<HighlightResponse>) => {
      const response = event.data;
      const subscriber = highlightSubscribers.get(response.id);
      if (!subscriber) return;
      subscriber(response);
      if (response.done || response.failed) highlightSubscribers.delete(response.id);
    };
    highlightWorker.onerror = () => {
      highlightWorker?.terminate();
      highlightWorker = null;
      for (const subscriber of highlightSubscribers.values()) subscriber({ id: 0, failed: true });
      highlightSubscribers.clear();
    };
  }
  return highlightWorker;
}

function ViewerCode({ code, language }: { code: string; language?: string }) {
  const codeRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    const root = codeRef.current;
    if (!root) return;
    root.textContent = '';
    if (!code) return;

    const { chunks, highlightSafe } = splitCodeChunks(code);
    const nodes: HTMLSpanElement[] = [];
    let cancelled = false;
    let cancelAppend: (() => void) | null = null;
    let cancelApply: (() => void) | null = null;

    const scheduleAppend = (task: () => void) => {
      cancelAppend?.();
      cancelAppend = scheduleIdleTask(() => {
        cancelAppend = null;
        if (!cancelled) task();
      });
    };
    const scheduleApply = (task: () => void) => {
      cancelApply?.();
      cancelApply = scheduleIdleTask(() => {
        cancelApply = null;
        if (!cancelled) task();
      });
    };

    const makeNode = (text: string) => {
      const span = document.createElement('span');
      // 行对齐的分段用块级容器，追加后续分段时不会触发前面内容的重新排版。
      span.className = highlightSafe ? 'viewer-code__chunk viewer-code__chunk--block' : 'viewer-code__chunk';
      span.textContent = text;
      return span;
    };

    // 先同步插入首段纯文本，打开即可看到内容，不等待整份代码解析或高亮。
    const first = makeNode(chunks[0].text);
    nodes[0] = first;
    root.appendChild(first);

    const highlightChunks = () => {
      if (cancelled || !language || !highlightSafe || code.length > VIEWER_HIGHLIGHT_LIMIT) return;
      const requestId = ++highlightRequestId;
      const pendingHtml = new Map<number, string>();
      let applying = false;
      const applyNext = () => {
        applying = false;
        if (cancelled) return;
        const next = pendingHtml.entries().next();
        if (next.done) return;
        const [index, html] = next.value;
        pendingHtml.delete(index);
        const node = nodes[index];
        if (node?.isConnected) node.innerHTML = html;
        if (pendingHtml.size > 0) scheduleApply(() => { applying = true; applyNext(); });
      };
      highlightSubscribers.set(requestId, response => {
        if (cancelled || response.failed) return;
        if (typeof response.index === 'number' && response.html !== undefined) {
          pendingHtml.set(response.index, response.html);
          if (!applying) scheduleApply(() => { applying = true; applyNext(); });
        }
      });
      try {
        getHighlightWorker().postMessage({
          id: requestId,
          language,
          chunks: chunks.map(chunk => ({ text: chunk.text, newlineEnded: chunk.newlineEnded })),
        });
      } catch {
        highlightSubscribers.delete(requestId);
      }
    };

    let appendIndex = 1;
    const APPEND_PER_TASK = 4;
    const appendNext = () => {
      if (cancelled) return;
      if (appendIndex >= chunks.length) {
        highlightChunks();
        return;
      }
      const end = Math.min(chunks.length, appendIndex + APPEND_PER_TASK);
      for (let index = appendIndex; index < end; index += 1) {
        const node = makeNode(chunks[index].text);
        nodes[index] = node;
        root.appendChild(node);
      }
      appendIndex = end;
      if (appendIndex < chunks.length) scheduleAppend(appendNext);
      else highlightChunks();
    };

    if (chunks.length > 1) scheduleAppend(appendNext);
    else highlightChunks();

    return () => {
      cancelled = true;
      cancelAppend?.();
      cancelApply?.();
    };
  }, [code, language]);

  return <pre className="viewer-code"><code ref={codeRef} /></pre>;
}

type TextState =
  | { status: 'idle' }
  | { status: 'loading' }
  | { status: 'ready'; text: string }
  | { status: 'error'; message: string };

function storedViewerWidth() {
  try {
    const raw = window.localStorage.getItem(VIEWER_WIDTH_KEY);
    const value = raw ? Number(raw) : NaN;
    return Number.isFinite(value) && value > 0 ? value : DEFAULT_VIEWER_WIDTH;
  } catch {
    return DEFAULT_VIEWER_WIDTH;
  }
}

function clampViewerWidth(value: number) {
  const viewport = typeof window === 'undefined' ? 1440 : window.innerWidth;
  const max = Math.max(MIN_VIEWER_WIDTH, Math.min(MAX_VIEWER_WIDTH, viewport * 0.46));
  return Math.round(Math.min(Math.max(value, MIN_VIEWER_WIDTH), max));
}

function ViewerPanel({ file, onClose, variant = 'sidebar' }: { file: ViewerFile; onClose: () => void; variant?: 'sidebar' | 'fullscreen' }) {
  const fullscreen = variant === 'fullscreen';
  const [width, setWidth] = useState(() => clampViewerWidth(storedViewerWidth()));
  const [resizing, setResizing] = useState(false);
  const [mode, setMode] = useState<'preview' | 'source'>('preview');
  const [textState, setTextState] = useState<TextState>({ status: 'idle' });
  const [reloadToken, setReloadToken] = useState(0);
  const dragRef = useRef<{ startX: number; startWidth: number } | null>(null);
  const onCloseRef = useRef(onClose);
  const kind = file.kind;
  const needsText = kind === 'markdown' || kind === 'html' || kind === 'text';

  useEffect(() => { onCloseRef.current = onClose; }, [onClose]);

  useEffect(() => {
    try { window.localStorage.setItem(VIEWER_WIDTH_KEY, String(width)); } catch { /* ignore unavailable storage */ }
  }, [width]);

  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      if (fullscreen) {
        // 全屏灯箱位于设置弹窗之上：Esc 只关闭灯箱，不连带关闭下层弹窗。
        event.stopPropagation();
      }
      onCloseRef.current();
    };
    document.addEventListener('keydown', handleKeyDown, fullscreen);
    return () => document.removeEventListener('keydown', handleKeyDown, fullscreen);
  }, [fullscreen]);

  useEffect(() => {
    setMode('preview');
  }, [file.key]);

  useEffect(() => {
    if (!needsText) {
      setTextState({ status: 'idle' });
      return;
    }
    const controller = new AbortController();
    setTextState({ status: 'loading' });
    const load = async () => {
      if (file.size && file.size > TEXT_PREVIEW_LIMIT) {
        throw new Error(`文件超过 ${formatViewerSize(TEXT_PREVIEW_LIMIT)}，暂不支持直接预览，请下载后查看`);
      }
      const response = await fetch(file.url, {
        credentials: 'include',
        signal: controller.signal,
        headers: { Accept: 'text/plain, text/markdown, text/html, */*' },
      });
      if (!response.ok) {
        throw new Error(response.status === 404 ? '文件不存在或已被删除' : `读取文件失败（${response.status}）`);
      }
      const text = await response.text();
      if (text.length > TEXT_PREVIEW_LIMIT) {
        throw new Error(`文件超过 ${formatViewerSize(TEXT_PREVIEW_LIMIT)}，暂不支持直接预览，请下载后查看`);
      }
      setTextState({ status: 'ready', text });
    };
    void load().catch(error => {
      if (controller.signal.aborted) return;
      setTextState({ status: 'error', message: error instanceof Error ? error.message : '读取文件失败' });
    });
    return () => controller.abort();
  }, [file.key, file.url, file.size, needsText, reloadToken]);

  const startResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    event.currentTarget.setPointerCapture(event.pointerId);
    dragRef.current = { startX: event.clientX, startWidth: width };
    setResizing(true);
  };

  const moveResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return;
    const next = dragRef.current.startWidth + (dragRef.current.startX - event.clientX);
    setWidth(clampViewerWidth(next));
  };

  const endResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (!dragRef.current) return;
    dragRef.current = null;
    setResizing(false);
    try { event.currentTarget.releasePointerCapture(event.pointerId); } catch { /* ignore */ }
  };

  const resizeWithKeyboard = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === 'ArrowLeft') {
      event.preventDefault();
      setWidth(current => clampViewerWidth(current + 24));
    } else if (event.key === 'ArrowRight') {
      event.preventDefault();
      setWidth(current => clampViewerWidth(current - 24));
    }
  };

  let bodyClass = 'state';
  let body: ReactNode;

  if (kind === 'unsupported') {
    body = <div className="viewer-state">
      <FileTypeIcon name={file.name} size={38} />
      <strong className="viewer-state__title">{file.name}</strong>
      <span className="viewer-state__message">该文件类型暂不支持直接预览，可下载后打开。</span>
      <div className="viewer-state__actions">
        <DownloadLink className="viewer-button" href={file.downloadUrl} name={file.name} size={file.size}><Download size={15} aria-hidden="true" />下载文件</DownloadLink>
      </div>
    </div>;
  } else if (kind === 'image') {
    bodyClass = 'image';
    body = <img className="viewer-image" src={file.url} alt={file.name} />;
  } else if (kind === 'pdf') {
    bodyClass = 'frame';
    body = <iframe className="viewer-frame" src={file.url} title={file.name} />;
  } else if (textState.status === 'loading' || textState.status === 'idle') {
    body = <div className="viewer-state" role="status" aria-live="polite">
      <span className="viewer-state__spinner" aria-hidden="true" />
      <span>正在读取文件…</span>
    </div>;
  } else if (textState.status === 'error') {
    body = <div className="viewer-state viewer-state--error" role="alert">
      <strong className="viewer-state__title">无法预览该文件</strong>
      <span className="viewer-state__message">{textState.message}</span>
      <div className="viewer-state__actions">
        <button type="button" className="viewer-button" onClick={() => setReloadToken(value => value + 1)}>重新加载</button>
        <DownloadLink className="viewer-button" href={file.downloadUrl} name={file.name} size={file.size}><Download size={15} aria-hidden="true" />下载文件</DownloadLink>
      </div>
    </div>;
  } else if (kind === 'html') {
    if (mode === 'source') {
      bodyClass = 'text';
      body = <ViewerCode code={textState.text} language="html" />;
    } else {
      bodyClass = 'frame';
      body = <iframe
        className="viewer-frame"
        srcDoc={textState.text}
        title={`${file.name} 预览`}
        sandbox="allow-scripts allow-forms allow-modals allow-popups allow-downloads"
        referrerPolicy="no-referrer"
      />;
    }
  } else if (kind === 'markdown') {
    bodyClass = 'markdown';
    body = <ViewerMarkdown content={textState.text} />;
  } else {
    bodyClass = 'text';
    body = <ViewerCode code={textState.text} language={file.language} />;
  }

  const panel = (
    <section
      className={`viewer-panel${fullscreen ? ' viewer-panel--fullscreen' : ''}${resizing ? ' is-resizing' : ''}`}
      style={fullscreen ? undefined : { width }}
      role={fullscreen ? 'dialog' : 'region'}
      aria-modal={fullscreen || undefined}
      aria-label={`文件查看器：${file.name}`}
    >
      {!fullscreen && <div
        className="viewer-resizer"
        role="separator"
        aria-orientation="vertical"
        aria-label="调整文件查看器宽度"
        tabIndex={0}
        onPointerDown={startResize}
        onPointerMove={moveResize}
        onPointerUp={endResize}
        onPointerCancel={endResize}
        onKeyDown={resizeWithKeyboard}
      />}
      <header className="viewer-header">
        <span className="viewer-header__icon" aria-hidden="true"><FileTypeIcon name={file.name} size={22} /></span>
        <span className="viewer-header__title">
          <strong title={file.name}>{file.name}</strong>
          <small>{viewerKindLabel(kind)}{file.size ? ` · ${formatViewerSize(file.size)}` : ''}</small>
        </span>
        <div className="viewer-header__actions">
          {kind === 'html' && textState.status === 'ready' && <div className="viewer-mode" role="group" aria-label="HTML 显示模式">
            <button type="button" className={mode === 'preview' ? 'is-active' : ''} aria-pressed={mode === 'preview'} onClick={() => setMode('preview')}>预览</button>
            <button type="button" className={mode === 'source' ? 'is-active' : ''} aria-pressed={mode === 'source'} onClick={() => setMode('source')}>源码</button>
          </div>}
          <DownloadLink className="icon-button viewer-action" href={file.downloadUrl} name={file.name} size={file.size} aria-label={`下载 ${file.name}`} title="下载"><Download size={17} /></DownloadLink>
          <button type="button" className="icon-button viewer-action" onClick={() => onCloseRef.current()} aria-label="关闭查看器" title="关闭"><X size={18} /></button>
        </div>
      </header>
      <div className={`viewer-body viewer-body--${bodyClass}`}>{body}</div>
    </section>
  );

  if (!fullscreen) return panel;

  return createPortal(
    <div
      className="viewer-overlay"
      role="presentation"
      onPointerDown={event => { if (event.target === event.currentTarget) onCloseRef.current(); }}
    >
      {panel}
    </div>,
    document.body
  );
}

export default memo(ViewerPanel);
