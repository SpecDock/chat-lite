import { useEffect, useState } from 'react';
import { ArrowUpRight, FileText, Loader2, Lock, Share2 } from 'lucide-react';
import { api } from '../../shared/api/client';
import type { MessageAttachment } from '../chat/messageContent';
import { splitUserMessage, structuredMessageAttachments } from '../chat/messageContent';
import type { MessageDTO, SharedConversationDTO, SharedMessageDTO } from '../../shared/types';
import MarkdownMessage from '../messages/MarkdownMessage';
import MessageAttachments from '../chat/MessageAttachments';
import ImageLightbox from '../messages/ImageLightbox';
import DownloadToaster from '../../shared/DownloadToaster';
import '../chat/share.css';

function renderMessage(message: SharedMessageDTO, token: string): MessageDTO {
  const urls = new Map((message.attachments || []).map(item => [item.id, item.url]));
  const content = String(message.content || '').replace(/\/api\/files\/([A-Za-z0-9_-]+)/g, (whole, id: string) => (
    urls.get(id) || `/api/shared/${encodeURIComponent(token)}/attachments/${encodeURIComponent(id)}`
  ));
  return {
    id: message.id,
    conversation_id: 'shared',
    role: message.role,
    content,
    status: 'completed',
    created_at: message.createdAt,
    executionCards: message.executionCards,
    skills: message.skills,
    attachments: (message.attachments || []).map(item => ({
      id: item.id,
      original_name: item.name,
      public_path: item.url,
      mime_type: item.mimeType,
      size: item.size,
      created_at: item.createdAt,
    })),
  };
}

function formatTime(iso?: string) {
  if (!iso) return '';
  const time = Date.parse(iso);
  if (!Number.isFinite(time)) return iso;
  const date = new Date(time);
  const pad = (part: number) => String(part).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export default function SharedConversationPage({ token }: { token: string }) {
  const [data, setData] = useState<SharedConversationDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState<{ src: string; alt: string } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError('');
    api.sharedConversation(token, controller.signal)
      .then(result => {
        setData(result);
        document.title = `${result.title} · chat-lite 只读分享`;
      })
      .catch(cause => {
        if (controller.signal.aborted) return;
        setError(cause instanceof Error ? cause.message : '分享内容读取失败');
        document.title = '分享不存在 · chat-lite';
      })
      .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [token]);

  return <div className="shared-page">
    <header className="shared-header">
      <a className="shared-brand" href="/" aria-label="返回 chat-lite"><strong>chat-lite</strong><span>只读分享</span></a>
      <a className="shared-header__home" href="/">打开对话<ArrowUpRight size={14} aria-hidden="true" /></a>
    </header>
    <main className="shared-main">
      {loading ? <div className="shared-state" role="status"><Loader2 size={18} className="share-spin" aria-hidden="true" />正在读取分享内容…</div>
        : error || !data ? <div className="shared-state shared-state--error" role="alert">
          <span className="shared-state__icon"><Share2 size={20} aria-hidden="true" /></span>
          <strong>{error || '分享链接不存在或已关闭'}</strong>
          <p>该分享可能已被作者关闭，或者链接不完整。</p>
          <a href="/">前往 chat-lite</a>
        </div>
        : <>
          <div className="shared-hero">
            <span className="shared-readonly-badge"><Lock size={12} aria-hidden="true" />只读对话</span>
            <h1>{data.title || '未命名对话'}</h1>
            <p>共 {data.messages.length} 条消息{data.sharedAt ? ` · 分享于 ${formatTime(data.sharedAt)}` : ''}</p>
          </div>
          {data.messages.length === 0
            ? <p className="shared-empty">这个对话还没有消息。</p>
            : <div className="messages shared-messages">
              {data.messages.map(raw => {
                const message = renderMessage(raw, token);
                const isUser = raw.role === 'user';
                const userParts = isUser ? splitUserMessage(message) : undefined;
                const attachments: MessageAttachment[] = userParts?.attachments ?? structuredMessageAttachments(message);
                const attachmentPaths = attachments.length ? new Set(attachments.map(attachment => attachment.src)) : undefined;
                const content = userParts?.text ?? message.content;
                const skills = raw.skills || [];
                return <div className={`msg ${raw.role}`} data-message-id={raw.id} key={raw.id}>
                  <div className="msg-row">
                    {isUser && <MessageAttachments attachments={attachments} placement="user" onImageClick={(src, alt) => setPreview({ src, alt })} />}
                    <div className={`bubble${attachments.length ? ' bubble-with-attachments' : ''}`}>
                      {isUser && skills.length > 0 ? <div className="user-inline-message">
                        <span className="message-skill-inline-group" aria-label="本条消息使用的技能">
                          {skills.map(skill => <span className="message-skill-inline" key={skill.id}><FileText size={12} aria-hidden="true" /><span>{skill.name}</span></span>)}
                        </span>
                        <span className="user-inline-message__text"><MarkdownMessage content={content} streaming={false} executionCards={raw.executionCards} attachmentPaths={attachmentPaths} onImageClick={(src, alt) => setPreview({ src, alt })} /></span>
                      </div> : <MarkdownMessage content={content} streaming={false} executionCards={raw.executionCards} attachmentPaths={attachmentPaths} onImageClick={(src, alt) => setPreview({ src, alt })} />}
                    </div>
                    {!isUser && <MessageAttachments attachments={attachments} placement="assistant" onImageClick={(src, alt) => setPreview({ src, alt })} />}
                  </div>
                </div>;
              })}
            </div>}
          <footer className="shared-footer">此页面为只读分享，无法继续发送消息 · 由 chat-lite 生成</footer>
        </>}
    </main>
    {preview && <ImageLightbox src={preview.src} alt={preview.alt} onClose={() => setPreview(null)} />}
    <DownloadToaster />
  </div>;
}
