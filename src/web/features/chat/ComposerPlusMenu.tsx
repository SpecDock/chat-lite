import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ChangeEvent } from 'react';
import { createPortal } from 'react-dom';
import { Camera, Check, ChevronLeft, ChevronRight, FileText, FolderOpen, ImagePlus, Images, Plus, Settings2 } from 'lucide-react';
import { UPLOAD_ACCEPT, UPLOAD_DESCRIPTION, UPLOAD_HINT } from '../../shared/upload-types';

const MEDIA_ACCEPT = 'image/jpeg,image/png,image/webp';

export type ComposerSkillOption = { id: string; name: string; description: string };

function prefersTouchPicker() {
  return typeof window !== 'undefined'
    && typeof window.matchMedia === 'function'
    && window.matchMedia('(pointer: coarse)').matches;
}

function fineHover() {
  return typeof window !== 'undefined'
    && typeof window.matchMedia === 'function'
    && window.matchMedia('(hover: hover) and (pointer: fine)').matches;
}

export default function ComposerPlusMenu({ disabled, skills, selectedSkillIds, onFile, onSelectSkill, onManageSkills }: {
  disabled?: boolean;
  skills: ComposerSkillOption[];
  selectedSkillIds: string[];
  onFile: (file: File) => void;
  onSelectSkill: (skill: ComposerSkillOption) => void;
  onManageSkills: () => void;
}) {
  const desktopRef = useRef<HTMLInputElement>(null);
  const mediaRef = useRef<HTMLInputElement>(null);
  const cameraRef = useRef<HTMLInputElement>(null);
  const filesRef = useRef<HTMLInputElement>(null);
  const sheetRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [skillsOpen, setSkillsOpen] = useState(false);
  const [position, setPosition] = useState<{ left: number; bottom: number } | null>(null);
  const leaveTimer = useRef<number | null>(null);
  const [touchMode, setTouchMode] = useState(false);

  const closeMenu = useCallback(() => {
    setMenuOpen(false);
    setSkillsOpen(false);
    setPosition(null);
  }, []);

  const clearLeave = () => {
    if (leaveTimer.current !== null) {
      window.clearTimeout(leaveTimer.current);
      leaveTimer.current = null;
    }
  };

  const scheduleLeave = () => {
    clearLeave();
    leaveTimer.current = window.setTimeout(() => {
      leaveTimer.current = null;
      closeMenu();
    }, 160);
  };

  useEffect(() => () => clearLeave(), []);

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
    closeMenu();
    input?.click();
  };

  const placeMenu = useCallback(() => {
    const trigger = triggerRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const viewport = window.visualViewport;
    const width = viewport?.width ?? window.innerWidth;
    const height = viewport?.height ?? window.innerHeight;
    const leftEdge = (viewport?.offsetLeft ?? 0) + 8;
    let left = rect.left;
    if (skillsOpen && !touchMode && fineHover()) left = Math.max(leftEdge, Math.min(left, leftEdge + width - 536));
    else left = Math.max(leftEdge, Math.min(left, leftEdge + width - 236));
    const bottom = Math.max(8, height - rect.top + 8);
    setPosition({ left, bottom });
  }, [skillsOpen, touchMode]);

  useLayoutEffect(() => {
    if (!menuOpen) return;
    placeMenu();
    const onResize = () => placeMenu();
    window.addEventListener('resize', onResize);
    window.visualViewport?.addEventListener('resize', onResize);
    window.visualViewport?.addEventListener('scroll', onResize);
    return () => {
      window.removeEventListener('resize', onResize);
      window.visualViewport?.removeEventListener('resize', onResize);
      window.visualViewport?.removeEventListener('scroll', onResize);
    };
  }, [menuOpen, placeMenu]);

  useEffect(() => {
    if (!menuOpen) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (triggerRef.current?.contains(target) || panelRef.current?.contains(target)) return;
      closeMenu();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        closeMenu();
        triggerRef.current?.focus({ preventScroll: true });
      }
    };
    document.addEventListener('pointerdown', onPointerDown, true);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [menuOpen, closeMenu]);

  const openMenu = () => {
    if (disabled) return;
    if (menuOpen) {
      closeMenu();
      return;
    }
    setTouchMode(!fineHover());
    setSkillsOpen(false);
    setMenuOpen(true);
  };

  const chooseFile = () => {
    if (prefersTouchPicker()) {
      closeMenu();
      setSheetOpen(true);
      return;
    }
    pick(desktopRef.current);
  };

  const chooseSkill = (skill: ComposerSkillOption) => {
    onSelectSkill(skill);
    closeMenu();
    triggerRef.current?.focus({ preventScroll: true });
  };

  const manage = () => {
    closeMenu();
    onManageSkills();
  };

  const hoverCapable = fineHover();
  const replaceWithSkills = touchMode && skillsOpen;

  const skillsList = <div className="composer-skill-list" role="listbox" aria-label="选择技能">
    {skills.length === 0
      ? <p className="composer-menu__empty">还没有已安装并启用的技能</p>
      : skills.map(skill => <button
        key={skill.id}
        type="button"
        role="option"
        aria-selected={selectedSkillIds.includes(skill.id)}
        className="composer-skill-item"
        onClick={() => chooseSkill(skill)}
      >
        <FileText size={15} aria-hidden="true" />
        <span className="composer-skill-item__text">
          <strong>{skill.name}</strong>
          <small>{skill.description || '暂无描述'}</small>
        </span>
        {selectedSkillIds.includes(skill.id) && <Check size={14} className="composer-skill-item__check" aria-hidden="true" />}
      </button>)}
  </div>;

  return <>
    <button
      ref={triggerRef}
      type="button"
      className="upload"
      aria-label={`上传${UPLOAD_DESCRIPTION}或选择技能`}
      aria-haspopup="menu"
      aria-expanded={menuOpen || sheetOpen}
      title={UPLOAD_HINT}
      disabled={disabled}
      onClick={event => { event.preventDefault(); openMenu(); }}
    ><Plus size={20} aria-hidden="true" /></button>
    <input ref={desktopRef} className="upload-native" type="file" accept={UPLOAD_ACCEPT} tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    <input ref={mediaRef} className="upload-native" type="file" accept={MEDIA_ACCEPT} multiple tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    <input ref={cameraRef} className="upload-native" type="file" accept="image/*" capture="environment" tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    <input ref={filesRef} className="upload-native" type="file" multiple tabIndex={-1} aria-hidden="true" onChange={dispatch} />
    {menuOpen && createPortal(
      <div
        ref={panelRef}
        className={`composer-menu-layer${replaceWithSkills ? ' is-touch' : ''}`}
        style={position ? { left: position.left, bottom: position.bottom } : { visibility: 'hidden' }}
        onPointerEnter={clearLeave}
        onPointerLeave={() => { if (hoverCapable) scheduleLeave(); }}
      >
        {replaceWithSkills ? <div className="composer-menu composer-menu--sub" role="menu">
          <button type="button" className="composer-menu__back" onClick={() => setSkillsOpen(false)}><ChevronLeft size={15} aria-hidden="true" />技能</button>
          {skillsList}
          <button type="button" className="composer-menu__item composer-menu__manage" onClick={manage}><Settings2 size={16} aria-hidden="true" /><span>管理技能</span></button>
        </div> : <>
          <div className="composer-menu" role="menu" aria-label="添加内容">
            <button type="button" className="composer-menu__item" role="menuitem" onClick={chooseFile}>
              <ImagePlus size={16} aria-hidden="true" /><span>添加文件或图片</span>
            </button>
            <button
              type="button"
              className={`composer-menu__item composer-menu__item--skills${skillsOpen ? ' is-open' : ''}`}
              role="menuitem"
              aria-haspopup="menu"
              aria-expanded={skillsOpen}
              onPointerEnter={() => { if (hoverCapable) setSkillsOpen(true); }}
              onClick={() => setSkillsOpen(value => !value)}
            >
              <FileText size={16} aria-hidden="true" /><span>技能</span><ChevronRight size={15} className="composer-menu__chevron" aria-hidden="true" />
            </button>
          </div>
          {skillsOpen && hoverCapable && <div className="composer-menu composer-menu--sub" role="menu" aria-label="选择技能">
            {skillsList}
            <button type="button" className="composer-menu__item composer-menu__manage" onClick={manage}><Settings2 size={16} aria-hidden="true" /><span>管理技能</span></button>
          </div>}
        </>}
      </div>,
      document.body,
    )}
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
      document.body,
    )}
  </>;
}
