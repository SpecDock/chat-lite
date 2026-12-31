import { useEffect, useRef, useState, type ChangeEvent } from 'react';
import { createPortal } from 'react-dom';
import { Camera, FolderOpen, Images, Plus } from 'lucide-react';
import { UPLOAD_ACCEPT, UPLOAD_DESCRIPTION, UPLOAD_HINT } from '../../shared/upload-types';

// 与图片生成"参考图"一致的媒体选择范围（JPEG/PNG/WebP）。
const MEDIA_ACCEPT = 'image/jpeg,image/png,image/webp';

function prefersTouchPicker() {
  return typeof window !== 'undefined'
    && typeof window.matchMedia === 'function'
    && window.matchMedia('(pointer: coarse)').matches;
}

export default function ImageUploader({ onFile }: { onFile: (file: File) => void }) {
  const desktopRef = useRef<HTMLInputElement>(null);
  const mediaRef = useRef<HTMLInputElement>(null);
  const cameraRef = useRef<HTMLInputElement>(null);
  const filesRef = useRef<HTMLInputElement>(null);
  const sheetRef = useRef<HTMLDivElement>(null);
  const [sheetOpen, setSheetOpen] = useState(false);

  useEffect(() => {
    if (!sheetOpen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      setSheetOpen(false);
    };
    document.addEventListener('keydown', onKeyDown);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    window.requestAnimationFrame(() => {
      sheetRef.current?.querySelector<HTMLButtonElement>('.upload-sheet__item')?.focus();
    });
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      document.body.style.overflow = previousOverflow;
    };
  }, [sheetOpen]);

  const dispatch = (event: ChangeEvent<HTMLInputElement>) => {
    const files = event.currentTarget.files;
    if (files?.length) Array.from(files).forEach(file => onFile(file));
    event.currentTarget.value = '';
  };

  const pick = (input: HTMLInputElement | null) => {
    setSheetOpen(false);
    input?.click();
  };

  return <>
    <button
      type="button"
      className="upload"
      aria-label={`上传${UPLOAD_DESCRIPTION}`}
      aria-haspopup="menu"
      aria-expanded={sheetOpen}
      title={UPLOAD_HINT}
      onClick={event => {
        event.preventDefault();
        if (prefersTouchPicker()) setSheetOpen(true);
        else desktopRef.current?.click();
      }}
    ><Plus size={20} aria-hidden="true" /></button>
    {/* 桌面端：保留原有过滤范围的单选对话框 */}
    <input ref={desktopRef} className="upload-native" type="file" accept={UPLOAD_ACCEPT} tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    {/* 移动端：照片和视频 → 相册选择器（与图片生成"参考图"一致） */}
    <input ref={mediaRef} className="upload-native" type="file" accept={MEDIA_ACCEPT} multiple tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    {/* 移动端：拍照 → 直接调起后置摄像头 */}
    <input ref={cameraRef} className="upload-native" type="file" accept="image/*" capture="environment" tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    {/* 移动端：文件 → 直接打开手机文件管理 */}
    <input ref={filesRef} className="upload-native" type="file" multiple tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    {sheetOpen && createPortal(
      <div
        className="upload-sheet"
        role="presentation"
        onClick={event => { if (event.target === event.currentTarget) setSheetOpen(false); }}
      >
        <div ref={sheetRef} className="upload-sheet__panel" role="dialog" aria-modal="true" aria-label="选择上传方式">
          <button type="button" className="upload-sheet__item" onClick={() => pick(mediaRef.current)}>
            <Images size={19} aria-hidden="true" />
            <span>照片和视频</span>
          </button>
          <button type="button" className="upload-sheet__item" onClick={() => pick(cameraRef.current)}>
            <Camera size={19} aria-hidden="true" />
            <span>拍照</span>
          </button>
          <button type="button" className="upload-sheet__item" onClick={() => pick(filesRef.current)}>
            <FolderOpen size={19} aria-hidden="true" />
            <span>文件</span>
          </button>
          <button type="button" className="upload-sheet__cancel" onClick={() => setSheetOpen(false)}>取消</button>
        </div>
      </div>,
      document.body
    )}
  </>;
}
