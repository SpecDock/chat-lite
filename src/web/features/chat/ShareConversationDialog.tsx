import { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, Copy, ExternalLink, Link2, Loader2, Share2, X } from 'lucide-react';
import { api } from '../../shared/api/client';
import type { ConversationDTO, ConversationShareDTO } from '../../shared/types';
import './share.css';

type Props = {
  conversation: ConversationDTO;
  onClose: () => void;
};

export default function ShareConversationDialog({ conversation, onClose }: Props) {
  const [state, setState] = useState<ConversationShareDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [copied, setCopied] = useState(false);
  const copiedTimer = useRef<number | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    let alive = true;
    api.conversationShare(conversation.id)
      .then(result => { if (alive) { setState(result); setError(''); } })
      .catch(cause => { if (alive) setError(cause instanceof Error ? cause.message : '读取分享状态失败'); })
      .finally(() => { if (alive) setLoading(false); });
    return () => { alive = false; };
  }, [conversation.id]);

  useEffect(() => {
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => {
      document.body.style.overflow = previousOverflow;
      document.removeEventListener('keydown', onKeyDown, true);
      if (copiedTimer.current !== null) window.clearTimeout(copiedTimer.current);
    };
  }, [onClose]);

  const url = state?.shared && state.path ? `${window.location.origin}${state.path}` : '';

  const copyLink = useCallback(async () => {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      const input = inputRef.current;
      if (input) {
        input.focus();
        input.select();
        try { document.execCommand('copy'); } catch { /* ignore */ }
      }
    }
    setCopied(true);
    if (copiedTimer.current !== null) window.clearTimeout(copiedTimer.current);
    copiedTimer.current = window.setTimeout(() => setCopied(false), 1800);
  }, [url]);

  const enable = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const result = await api.enableConversationShare(conversation.id);
      setState(result);
      window.requestAnimationFrame(() => inputRef.current?.select());
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '开启分享失败');
    } finally {
      setBusy(false);
    }
  };

  const disable = async () => {
    if (busy) return;
    if (!window.confirm('关闭分享后，此前的分享链接将立即失效，确定关闭吗？')) return;
    setBusy(true);
    setError('');
    try {
      const result = await api.disableConversationShare(conversation.id);
      setState(result);
      setCopied(false);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '关闭分享失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="conversation-dialog-overlay" onMouseDown={event => { if (event.target === event.currentTarget) onClose(); }}>
      <section className="conversation-dialog share-dialog" role="dialog" aria-modal="true" aria-labelledby="share-dialog-title">
        <header className="conversation-dialog-header">
          <h2 id="share-dialog-title"><Share2 size={17} aria-hidden="true" />分享对话</h2>
          <button type="button" className="conversation-dialog-close" onClick={onClose} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="share-dialog__body">
          <p className="share-dialog__title" title={conversation.title}>{conversation.title}</p>
          {loading ? <p className="share-dialog__loading"><Loader2 size={15} className="share-spin" aria-hidden="true" />正在读取分享状态…</p> : state?.shared ? <>
            <p className="share-dialog__desc">链接内容会冻结为当前对话的快照，后续新消息不会出现在分享页；任何获得链接的人都可以只读查看消息、图片和附件，无法继续发送消息，也看不到你的其他会话。</p>
            <div className="share-dialog__link">
              <input ref={inputRef} type="text" readOnly value={url} aria-label="分享链接" onFocus={event => event.currentTarget.select()} />
              <button type="button" className={copied ? 'share-dialog__copy is-copied' : 'share-dialog__copy'} onClick={() => { void copyLink(); }}>
                {copied ? <Check size={15} aria-hidden="true" /> : <Copy size={15} aria-hidden="true" />}
                {copied ? '已复制' : '复制链接'}
              </button>
            </div>
            <div className="share-dialog__meta">
              <span><Link2 size={13} aria-hidden="true" />只读分享已开启{state.sharedAt ? ` · ${formatTime(state.sharedAt)}` : ''}</span>
              <a href={url} target="_blank" rel="noopener noreferrer"><ExternalLink size={13} aria-hidden="true" />预览页面</a>
            </div>
            <div className="share-dialog__actions">
              <button type="button" className="share-dialog__disable" disabled={busy} onClick={() => { void disable(); }}>{busy ? '处理中…' : '关闭分享'}</button>
              <button type="button" className="share-dialog__enable" onClick={onClose}>完成</button>
            </div>
          </> : <>
            <p className="share-dialog__desc">开启后，链接内容会冻结为当前对话的快照，后续新消息不会出现在分享页；任何获得链接的人都可以只读查看消息、图片和附件，无法继续发送消息，也看不到你的其他会话。</p>
            <div className="share-dialog__actions">
              <button type="button" className="share-dialog__enable" disabled={busy} onClick={() => { void enable(); }}>
                {busy ? <Loader2 size={15} className="share-spin" aria-hidden="true" /> : <Share2 size={15} aria-hidden="true" />}
                {busy ? '正在生成链接…' : '创建分享链接'}
              </button>
            </div>
          </>}
          {error && <p className="conversation-dialog-error" role="alert">{error}</p>}
        </div>
      </section>
    </div>,
    document.body,
  );
}

function formatTime(iso: string) {
  const time = Date.parse(iso);
  if (!Number.isFinite(time)) return iso;
  const date = new Date(time);
  const pad = (part: number) => String(part).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}
