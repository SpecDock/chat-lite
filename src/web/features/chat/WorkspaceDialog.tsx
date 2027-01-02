import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Download, Eye, File, FolderOpen, Image as ImageIcon, RefreshCw, X } from 'lucide-react';
import { gsap } from 'gsap';
import { useGSAP } from '@gsap/react';
import DownloadLink from '../../shared/DownloadLink';
import type { WorkspaceFileDTO, WorkspaceFilesDTO } from '../../shared/types';
import { viewerFileFromWorkspace, viewerKindFor, type ViewerFile } from '../viewer/viewerFile';

gsap.registerPlugin(useGSAP);

type Props = {
  open: boolean;
  workspace?: WorkspaceFilesDTO;
  conversationId?: string;
  loading: boolean;
  error?: string;
  onClose: () => void;
  onRefresh: () => void;
  onOpenFile: (file: ViewerFile) => void;
};

function formatSize(size: number) {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

function opensOnSingleTap() {
  return typeof window !== 'undefined' && window.matchMedia('(hover: none), (max-width: 799px)').matches;
}

function FileRow({ file, bucket, selected, onSelect, onOpen }: {
  file: WorkspaceFileDTO;
  bucket: 'input' | 'output';
  selected: boolean;
  onSelect: (key: string) => void;
  onOpen: (file: WorkspaceFileDTO) => void;
}) {
  const isImage = file.mimeType.startsWith('image/');
  const key = `${bucket}:${file.attachmentId || file.name}`;
  const previewable = viewerKindFor(file.name, file.mimeType) !== 'unsupported';
  const open = () => onOpen(file);
  return <div className={`workspace-file${selected ? ' is-selected' : ''}`}>
    <button
      type="button"
      className="workspace-file__main"
      title={previewable ? '双击查看' : '下载文件'}
      onClick={event => {
        if (event.detail === 0 || opensOnSingleTap()) open();
        else onSelect(key);
      }}
      onDoubleClick={() => { if (!opensOnSingleTap()) open(); }}
    >
      <span className="workspace-file__icon" aria-hidden="true">{isImage ? <ImageIcon size={17} /> : <File size={17} />}</span>
      <span className="workspace-file__body"><strong title={file.name}>{file.name}</strong><small>{file.mimeType} · {formatSize(file.size)}</small></span>
    </button>
    <span className="workspace-file__actions">
      {previewable && <button type="button" className="icon-button workspace-file__action" onClick={open} aria-label={`查看 ${file.name}`} title="查看"><Eye size={15} /></button>}
      <DownloadLink className="icon-button workspace-file__action" href={file.downloadUrl} name={file.name} size={file.size} aria-label={`下载 ${file.name}`} title="下载"><Download size={15} /></DownloadLink>
    </span>
  </div>;
}

function FileSection({ bucket, files, selectedKey, onSelect, onOpen }: {
  bucket: 'input' | 'output';
  files: WorkspaceFileDTO[];
  selectedKey: string;
  onSelect: (key: string) => void;
  onOpen: (file: WorkspaceFileDTO) => void;
}) {
  return <section className="workspace-section">
    <header className="workspace-section__header"><span className="workspace-section__label"><FolderOpen size={17} />{bucket}</span><span>{files.length}</span></header>
    {files.length ? <div className="workspace-files">{files.map(file => {
      const key = `${bucket}:${file.attachmentId || file.name}`;
      return <FileRow key={key} file={file} bucket={bucket} selected={selectedKey === key} onSelect={onSelect} onOpen={onOpen} />;
    })}</div> : <p className="workspace-empty">暂无文件</p>}
  </section>;
}

export default function WorkspaceDialog({ open, workspace, conversationId, loading, error, onClose, onRefresh, onOpenFile }: Props) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const panelRef = useRef<HTMLElement | null>(null);
  const restoreFocusRef = useRef<HTMLElement | null>(null);
  const onCloseRef = useRef(onClose);
  const [selectedKey, setSelectedKey] = useState('');

  useEffect(() => { onCloseRef.current = onClose; }, [onClose]);

  useEffect(() => {
    if (!open) return;
    setSelectedKey('');
    const activeElement = document.activeElement;
    restoreFocusRef.current = activeElement instanceof HTMLElement && activeElement !== document.body ? activeElement : null;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      onCloseRef.current();
    };
    document.addEventListener('keydown', onKeyDown);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      document.body.style.overflow = previousOverflow;
      const element = restoreFocusRef.current;
      restoreFocusRef.current = null;
      if (element?.isConnected) window.requestAnimationFrame(() => element.focus({ preventScroll: true }));
    };
  }, [open]);

  useGSAP(() => {
    const panel = panelRef.current;
    if (!open || !panel || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    gsap.fromTo(panel, { opacity: 0, y: 5 }, { opacity: 1, y: 0, duration: 0.2, ease: 'power2.out' });
  }, { scope: rootRef, dependencies: [open], revertOnUpdate: true });

  if (!open) return null;
  const visibleWorkspace = workspace && (!conversationId || workspace.conversationId === conversationId) ? workspace : undefined;
  const workspaceMismatch = Boolean(workspace && conversationId && workspace.conversationId !== conversationId);
  return createPortal(
    <div ref={rootRef} className="workspace-backdrop" onPointerDown={event => { if (event.target === event.currentTarget) onClose(); }}>
      <section ref={panelRef} className="workspace-dialog" role="dialog" aria-modal="true" aria-labelledby="workspace-dialog-title" aria-busy={loading || workspaceMismatch} onPointerDown={event => event.stopPropagation()}>
        <header className="workspace-dialog__header"><div><span className="workspace-dialog__eyebrow">SESSION WORKSPACE</span><h2 id="workspace-dialog-title">当前会话工作区</h2></div><div className="workspace-dialog__header-actions"><button type="button" className="icon-button" onClick={onRefresh} disabled={loading} aria-label="刷新工作区" title="刷新"><RefreshCw size={17} className={loading ? 'workspace-spin' : ''} /></button><button type="button" className="icon-button" onClick={onClose} aria-label="关闭工作区" title="关闭"><X size={19} /></button></div></header>
        {error && <div className="error workspace-error">{error}</div>}
        {loading ? <div className="workspace-loading" role="status" aria-live="polite">正在读取工作区</div> : visibleWorkspace ? <div className="workspace-columns"><FileSection bucket="input" files={visibleWorkspace.input.filter(file => file.bucket === 'input')} selectedKey={selectedKey} onSelect={setSelectedKey} onOpen={file => onOpenFile(viewerFileFromWorkspace(file))} /><FileSection bucket="output" files={visibleWorkspace.output.filter(file => file.bucket === 'output')} selectedKey={selectedKey} onSelect={setSelectedKey} onOpen={file => onOpenFile(viewerFileFromWorkspace(file))} /></div> : <div className="workspace-loading" role={workspaceMismatch ? 'status' : undefined} aria-live={workspaceMismatch ? 'polite' : undefined}>{workspaceMismatch ? '正在同步当前会话工作区' : '暂无工作区内容'}</div>}
      </section>
    </div>,
    document.body
  );
}
