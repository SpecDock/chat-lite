import { lazy, memo, Suspense, useEffect, useId, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { gsap } from 'gsap';
import { useGSAP } from '@gsap/react';
import { X } from 'lucide-react';
import type { UserDTO } from '../../shared/types';
import type { ViewerFile } from '../viewer/viewerFile';
import UsageDialog, { type UsageKind } from './UsageDialog';
import './profile-surfaces.css';

// 设置弹窗内含技能、主题、监控等大面板，点击时再按需加载。
const SettingsDialog = lazy(() => import('./SettingsDialog'));

gsap.registerPlugin(useGSAP);

type Dialog = UsageKind | 'settings' | null;

const dialogTitles: Record<Exclude<Dialog, null>, string> = {
  token: 'Token统计',
  image: '生图统计',
  settings: '设置',
};

function ProfileMenu({ user, onUserChange, onLogout, onOpenFile }: { user: UserDTO; onUserChange: (user: UserDTO) => void; onLogout?: () => void | Promise<void>; onOpenFile?: (file: ViewerFile) => void }) {
  const [open, setOpen] = useState(false);
  const [dialog, setDialog] = useState<Dialog>(null);
  const [settingsTab, setSettingsTab] = useState<'personal' | 'skills'>('personal');
  const rootRef = useRef<HTMLDivElement | null>(null);
  const avatarButtonRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const dialogRef = useRef<HTMLElement | null>(null);
  const dialogReturnFocusRef = useRef<HTMLElement | null>(null);
  const menuId = useId();
  const dialogTitleId = useId();
  const initials = user.email.slice(0, 1).toUpperCase();

  useEffect(() => {
    if (!open) return;
    const closeMenu = () => setOpen(false);
    const handlePointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) closeMenu();
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      closeMenu();
      avatarButtonRef.current?.focus({ preventScroll: true });
    };
    document.addEventListener('pointerdown', handlePointerDown, true);
    document.addEventListener('keydown', handleKeyDown);
    window.addEventListener('scroll', closeMenu, true);
    window.addEventListener('resize', closeMenu);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown, true);
      document.removeEventListener('keydown', handleKeyDown);
      window.removeEventListener('scroll', closeMenu, true);
      window.removeEventListener('resize', closeMenu);
    };
  }, [open]);

  useGSAP(() => {
    if (!open || !menuRef.current || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    gsap.fromTo(menuRef.current, { opacity: 0, y: -4 }, {
      opacity: 1,
      y: 0,
      duration: 0.18,
      ease: 'power2.out',
      clearProps: 'opacity,transform'
    });
  }, { scope: rootRef, dependencies: [open], revertOnUpdate: true });

  useGSAP(() => {
    if (dialog !== 'token' && dialog !== 'image') return;
    if (!dialogRef.current || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    gsap.fromTo(dialogRef.current, { opacity: 0, y: 6 }, {
      opacity: 1,
      y: 0,
      duration: 0.22,
      ease: 'power2.out',
      clearProps: 'opacity,transform'
    });
  }, { scope: dialogRef, dependencies: [dialog], revertOnUpdate: true });

  const closeDialog = () => setDialog(null);
  const openDialog = (nextDialog: Exclude<Dialog, null>) => {
    dialogReturnFocusRef.current = avatarButtonRef.current;
    setOpen(false);
    if (nextDialog === 'settings') setSettingsTab('personal');
    setDialog(nextDialog);
  };

  useEffect(() => {
    const openSkills = () => {
      dialogReturnFocusRef.current = avatarButtonRef.current;
      setOpen(false);
      setSettingsTab('skills');
      setDialog('settings');
    };
    window.addEventListener('chat-lite-open-skills', openSkills);
    return () => window.removeEventListener('chat-lite-open-skills', openSkills);
  }, []);

  useEffect(() => {
    const closeForThemeAi = () => {
      setDialog(current => current === 'settings' ? null : current);
    };
    window.addEventListener('chat-lite-theme-ai', closeForThemeAi);
    return () => window.removeEventListener('chat-lite-theme-ai', closeForThemeAi);
  }, []);

  useEffect(() => {
    if (!dialog) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || dialog === 'settings') return;
      event.preventDefault();
      closeDialog();
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('keydown', handleKeyDown);
      const element = dialogReturnFocusRef.current;
      dialogReturnFocusRef.current = null;
      if (element?.isConnected) window.requestAnimationFrame(() => element.focus({ preventScroll: true }));
    };
  }, [dialog]);

  return <div className="profile-root" ref={rootRef}>
    <button
      ref={avatarButtonRef}
      type="button"
      className="avatar-button"
      aria-label="用户菜单"
      aria-haspopup="menu"
      aria-expanded={open}
      aria-controls={open ? menuId : undefined}
      onClick={() => setOpen(value => !value)}
    >
      {user.avatar_url ? <img src={user.avatar_url} alt="头像" /> : <span>{initials}</span>}
    </button>
    {open && <div className="profile-menu" id={menuId} ref={menuRef} role="menu" aria-label="用户菜单">
      <button type="button" role="menuitem" onClick={() => openDialog('token')}>token消耗</button>
      <button type="button" role="menuitem" onClick={() => openDialog('image')}>生图消耗</button>
      <button type="button" role="menuitem" onClick={() => openDialog('settings')}>设置</button>
    </div>}
    {dialog === 'settings' ? <Suspense fallback={<div className="modal-backdrop profile-backdrop"><div className="center app-loading" role="status">加载中...</div></div>}><SettingsDialog
      user={user}
      onUserChange={onUserChange}
      onLogout={onLogout}
      onClose={closeDialog}
      returnFocus={dialogReturnFocusRef.current}
      initialTab={settingsTab}
      onOpenFile={onOpenFile}
    /></Suspense> : dialog && createPortal(<div className="modal-backdrop profile-backdrop" onPointerDown={event => { if (event.target === event.currentTarget) closeDialog(); }}>
      <section
        className="profile-modal usage-dialog"
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={dialogTitleId}
        onPointerDown={event => event.stopPropagation()}
      >
        <header>
          <strong id={dialogTitleId}>{dialogTitles[dialog]}</strong>
          <button type="button" className="icon-button" onClick={closeDialog} aria-label={`关闭${dialogTitles[dialog]}`} title="关闭"><X size={19} /></button>
        </header>
        <UsageDialog kind={dialog} />
      </section>
    </div>, document.body)}
  </div>;
}

export default memo(ProfileMenu);
