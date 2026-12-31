import { Component, memo, useMemo, type MouseEvent, type ReactNode } from 'react';
import MarkdownIt from 'markdown-it';
import DOMPurify from 'dompurify';
import taskLists from 'markdown-it-task-lists';
import StreamingCodeBlock from './StreamingCodeBlock';
import { parseStreamingMarkdown } from './streamingMarkdownParser';
import { appendReferenceDefinitions, collectMarkdownReferenceDefinitions } from './markdownReferences';
import { fileTypeIconHtml, isPreviewImage } from './fileTypeIcon';
import { hideMarkdownAttachments } from './attachmentLinks';
import { markDownload } from '../../shared/download';

const md = new MarkdownIt({
  html: false,
  linkify: true,
  typographer: false,
  breaks: true,
});

md.use(taskLists, { enabled: false, label: true, labelAfter: true });

const defaultImage = md.renderer.rules.image?.bind(md.renderer.rules);
md.renderer.rules.image = (tokens, idx, options, env, self) => {
  const token = tokens[idx];
  const src = token.attrGet('src') || '';
  const alt = token.content || '文件';
  if (isPreviewImage(alt) && isPreviewImage(src)) {
    return defaultImage ? defaultImage(tokens, idx, options, env, self) : self.renderToken(tokens, idx, options);
  }
  const name = alt.replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] || char);
  const href = `${src}${src.includes('?') ? '&' : '?'}download=1`.replace(/"/g, '%22');
  return `<a class="message-file" href="${href}">${fileTypeIconHtml(alt, 28)}<span>${name}</span></a>`;
};

class MarkdownRenderBoundary extends Component<{ fallback: string; children: ReactNode }, { failed: boolean }> {
  state = { failed: false };

  static getDerivedStateFromError() {
    return { failed: true };
  }

  componentDidUpdate(prevProps: { fallback: string }) {
    if (prevProps.fallback !== this.props.fallback && this.state.failed) this.setState({ failed: false });
  }

  componentDidCatch(error: unknown) {
    console.warn('[chat-lite] markdown render fallback', error);
  }

  render() {
    if (!this.state.failed) return this.props.children;
    return <div className="markdown-fallback"><pre>{this.props.fallback}</pre></div>;
  }
}

function renderMarkdown(content: string, attachmentPaths?: ReadonlySet<string>) {
  const env = {};
  const html = attachmentPaths?.size
    ? md.renderer.render(hideMarkdownAttachments(md.parse(content, env), attachmentPaths), md.options, env)
    : md.render(content);
  return DOMPurify.sanitize(html, {
    USE_PROFILES: { html: true },
    ADD_TAGS: ['svg', 'path', 'text'],
    ADD_ATTR: ['target', 'rel', 'class', 'disabled', 'checked', 'viewBox', 'fill', 'fill-opacity', 'stroke', 'stroke-width', 'd', 'xmlns', 'x', 'y', 'text-anchor', 'font-size', 'font-family'],
  });
}

type AttachmentDisplay = { attachmentPaths?: ReadonlySet<string>; onImageClick?: (src: string, alt: string) => void };

function MarkdownRenderer({ content, attachmentPaths, onImageClick }: { content: string } & AttachmentDisplay) {
  const html = useMemo(() => renderMarkdown(content, attachmentPaths), [content, attachmentPaths]);
  const handleClick = (event: MouseEvent<HTMLDivElement>) => {
    const anchor = event.button === 0 && !event.metaKey && !event.ctrlKey && !event.shiftKey && !event.altKey
      && event.target instanceof Element ? event.target.closest('a[download], a.message-file') : null;
    if (anchor instanceof HTMLAnchorElement) {
      const href = anchor.getAttribute('href') || '';
      if (href.includes('download=1') || anchor.hasAttribute('download')) {
        const name = anchor.querySelector('span')?.textContent || anchor.getAttribute('aria-label') || '文件';
        // Keep the native anchor navigation: the browser's own download flow
        // (download shelf/bubble + progress) handles the attachment response.
        if (!markDownload({ url: href, name })) event.preventDefault();
        return;
      }
    }
    const image = event.target instanceof HTMLImageElement ? event.target : null;
    if (image?.src && onImageClick) onImageClick(image.src, image.alt || '图片预览');
  };
  return <div className="streaming-markdown-block" onClick={handleClick} dangerouslySetInnerHTML={{ __html: html }} />;
}

const MarkdownBlock = memo(function MarkdownBlock({ content, renderContent, attachmentPaths, onImageClick }: { content: string; renderContent: string } & AttachmentDisplay) {
  return <MarkdownRenderBoundary fallback={content}>
    <MarkdownRenderer content={renderContent} attachmentPaths={attachmentPaths} onImageClick={onImageClick} />
  </MarkdownRenderBoundary>;
});

export default function StreamingMarkdown({ content, streaming, attachmentPaths, onImageClick }: { content: string; streaming: boolean } & AttachmentDisplay) {
  const blocks = useMemo(() => parseStreamingMarkdown(content), [content]);
  const definitions = useMemo(() => collectMarkdownReferenceDefinitions(md, blocks), [blocks]);
  return <div className="streaming-markdown">
    {blocks.map(block => block.type === 'markdown'
      ? <MarkdownBlock
          key={block.key}
          content={block.content}
          renderContent={appendReferenceDefinitions(block.content, definitions)}
          attachmentPaths={attachmentPaths}
          onImageClick={onImageClick}
        />
      : <StreamingCodeBlock
          key={block.key}
          code={block.raw}
          lang={block.lang}
          blockIndex={block.blockIndex}
          tokenizerStreaming={streaming && !block.closed}
          actionsDisabled={streaming}
        />)}
  </div>;
}
