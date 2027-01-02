import { Download, ZoomIn } from 'lucide-react';
import DownloadLink from '../../shared/DownloadLink';
import { FileTypeIcon, fileExtension } from '../messages/fileTypeIcon';
import { viewerFileFromAttachment, type ViewerFile } from '../viewer/viewerFile';
import type { MessageAttachment } from './messageContent';
import './message-attachments.css';

type Props = {
  attachments: readonly MessageAttachment[];
  placement: 'user' | 'assistant' | 'editor';
  onImageClick?: (src: string, alt: string) => void;
  onOpenFile?: (file: ViewerFile) => void;
};

const LIST_LABELS = { user: '消息附件', assistant: '回复产物', editor: '原消息附件' };

function typeLabel(attachment: MessageAttachment) {
  if (attachment.mimeType === 'application/pdf') return 'PDF';
  const extension = fileExtension(attachment.name);
  if (extension) return extension.toUpperCase();
  return attachment.kind === 'image' ? '图片' : '文件';
}

export default function MessageAttachments({ attachments, placement, onImageClick, onOpenFile }: Props) {
  if (!attachments.length) return null;
  return (
    <ul className={`message-attachments message-attachments--${placement}`} role="list" aria-label={LIST_LABELS[placement]}>
      {attachments.map(attachment => {
        const { kind, name, src } = attachment;
        const isImage = kind === 'image';
        const thumbnailOnly = isImage && placement !== 'assistant';
        const className = `message-attachment ${thumbnailOnly ? 'message-attachment--thumb' : 'message-attachment--card'}`;
        const contents = <>
          {isImage
            ? <img className="message-attachment__preview" src={src} alt="" loading="lazy" decoding="async" />
            : <FileTypeIcon name={attachment.mimeType === 'application/pdf' ? 'file.pdf' : name} size={26} />}
          {!thumbnailOnly && <span className="message-attachment__labels">
            <strong>{name}</strong>
            <small>{typeLabel(attachment)}</small>
          </span>}
          {!thumbnailOnly && (isImage
            ? <ZoomIn className="message-attachment__action" size={16} aria-hidden="true" />
            : <Download className="message-attachment__action" size={16} aria-hidden="true" />)}
        </>;
        const downloadHref = `${src}${src.includes('?') ? '&' : '?'}download=1`;
        return <li key={src}>
          {isImage && onImageClick
            ? <button type="button" className={className} onClick={() => onImageClick(src, name)} aria-label={`预览 ${name}`} title={name}>{contents}</button>
            : !isImage && onOpenFile
              ? <div className={className}>
                <button
                  type="button"
                  className="message-attachment__main"
                  onClick={() => onOpenFile(viewerFileFromAttachment({ name, src, mimeType: attachment.mimeType }))}
                  aria-label={`预览 ${name}`}
                  title={`预览 ${name}`}
                >
                  <FileTypeIcon name={attachment.mimeType === 'application/pdf' ? 'file.pdf' : name} size={26} />
                  <span className="message-attachment__labels">
                    <strong>{name}</strong>
                    <small>{typeLabel(attachment)}</small>
                  </span>
                </button>
                <DownloadLink className="message-attachment__download" href={downloadHref} name={name} aria-label={`下载 ${name}`} title={`下载 ${name}`}>
                  <Download size={16} aria-hidden="true" />
                </DownloadLink>
              </div>
              : <DownloadLink className={className} href={downloadHref} name={name} aria-label={`下载 ${name}`} title={name}>{contents}</DownloadLink>}
        </li>;
      })}
    </ul>
  );
}
