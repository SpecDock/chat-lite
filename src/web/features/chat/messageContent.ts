import MarkdownIt from 'markdown-it';
import type { MessageDTO } from '../../shared/types';
import { markdownAttachmentPath, messageAttachmentPath } from '../messages/attachmentLinks';
import { fileExtension, isPreviewImage } from '../messages/fileTypeIcon';

export type MessageImage = {
  alt: string;
  src: string;
  markdown: string;
};

export type MessageAttachment = {
  kind: 'image' | 'file';
  name: string;
  src: string;
  mimeType?: string;
  markdown: string;
};

const attachmentMarkdown = new MarkdownIt({ html: false });

function markdownLabel(value: string, fallback: string) {
  return value.replace(/[\[\]]/g, '').replace(/\\/g, '\\\\').replace(/\s+/g, ' ').trim() || fallback;
}

export function structuredMessageAttachments(message: MessageDTO): MessageAttachment[] {
  const attachments = new Map<string, MessageAttachment>();
  for (const attachment of message.attachments ?? []) {
    const src = messageAttachmentPath(attachment.public_path);
    if (!src || attachments.has(src)) continue;
    const mimeType = attachment.mime_type?.split(';')[0].trim().toLowerCase();
    const originalName = attachment.original_name?.trim() || '';
    const imageFromName = (!mimeType || mimeType === 'application/octet-stream') && fileExtension(originalName) && isPreviewImage(originalName);
    const kind = mimeType?.startsWith('image/') || imageFromName ? 'image' : 'file';
    const fallback = kind === 'image' ? '图片' : '附件';
    const name = originalName || fallback;
    attachments.set(src, {
      kind, name, src, mimeType,
      markdown: `${kind === 'image' ? '!' : ''}[${markdownLabel(name, fallback)}](${src})`,
    });
  }
  return [...attachments.values()];
}

function readAttachmentMarker(line: string, structuredPaths: ReadonlySet<string> | undefined): MessageAttachment | undefined {
  if (!/^!?\[.*\/api\/files\//.test(line)) return;
  const children = attachmentMarkdown.parseInline(line, {})[0]?.children;
  const first = children?.[0];
  if (!children || !first) return;
  const isImage = first.type === 'image' && children.length === 1;
  const isLink = first.type === 'link_open' && children[children.length - 1].type === 'link_close'
    && !children.slice(1, -1).some(token => token.type === 'link_open' || token.type === 'link_close');
  if (!isImage && !isLink) return;
  const src = messageAttachmentPath(first.attrGet(isImage ? 'src' : 'href') ?? '');
  if (!src || (structuredPaths ? !structuredPaths.has(src) : !/^\/api\/files\/att_[A-Za-z0-9_-]+$/.test(src))) return;
  const label = (isImage ? first.content : children.slice(1, -1).map(token => token.content).join('')).trim();
  const kind = isImage && isPreviewImage(label) ? 'image' : 'file';
  return { kind, name: label || (kind === 'image' ? '图片' : '附件'), src, markdown: line };
}

function splitAttachmentTail(content: string, structuredPaths?: ReadonlySet<string>) {
  const unchanged = { text: content, markers: [] };
  if (!/(?:^|\r|\n)!?\[.*\/api\/files\/[^\r\n]+$/.test(content.trimEnd())) return unchanged;
  const lines = content.split(/\r\n?|\n/);
  const tokens = attachmentMarkdown.parse(content, {});
  let end = lines.length;
  while (end > 0 && !lines[end - 1].trim()) end--;
  // The server appends one independent Markdown paragraph, not links embedded in
  // prose, lists, quotes, or code. Leave any earlier paragraphs untouched.
  const open = tokens[tokens.length - 3];
  if (open?.type !== 'paragraph_open' || open.level !== 0 || !open.map || open.map[1] !== end) return unchanged;
  const markers: MessageAttachment[] = [];
  for (const line of lines.slice(open.map[0], end)) {
    const marker = readAttachmentMarker(line.trimEnd(), structuredPaths);
    if (!marker) return unchanged;
    markers.push(marker);
  }
  let bodyEnd = open.map[0];
  while (bodyEnd > 0 && !lines[bodyEnd - 1].trim()) bodyEnd--;
  return { text: lines.slice(0, bodyEnd).join('\n'), markers };
}

export function splitUserMessage(message: MessageDTO) {
  const structured = structuredMessageAttachments(message);
  const hasStructured = Array.isArray(message.attachments);
  const paths = hasStructured ? new Set(structured.map(attachment => attachment.src)) : undefined;
  const { text, markers } = splitAttachmentTail(String(message.content || ''), paths);
  const storedMarkers = new Map(markers.map(marker => [marker.src, marker]));
  const attachments = hasStructured
    ? structured.map(attachment => ({ ...attachment, markdown: storedMarkers.get(attachment.src)?.markdown ?? attachment.markdown }))
    : [...storedMarkers.values()];
  const images: MessageImage[] = attachments.flatMap(attachment => attachment.kind === 'image'
    ? [{ alt: attachment.name, src: attachment.src, markdown: attachment.markdown }]
    : []);

  return { text, images, attachments, references: attachments };
}

export function composeUserMessage<T extends { markdown: string }>(text: string, references: readonly T[]) {
  return [text.trim(), references.map(reference => reference.markdown).join('\n')].filter(Boolean).join('\n\n');
}

export function copyMessageWithAttachments(text: string, attachments: readonly MessageAttachment[]) {
  if (!attachments.length) return text;
  const paths = new Set(attachmentMarkdown.parse(text, {}).flatMap(block => block.children || []).map(markdownAttachmentPath));
  const missing = attachments.filter(attachment => !paths.has(attachment.src));
  return missing.length ? composeUserMessage(text, missing) : text;
}
