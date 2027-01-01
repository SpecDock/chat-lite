import { useCallback, useEffect, useLayoutEffect, useRef, useState, type DragEvent, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown, ChevronLeft, ChevronRight, Copy, Download, ImagePlus, Loader2, Sparkles, Star, X } from 'lucide-react';
import { gsap } from 'gsap';
import { useGSAP } from '@gsap/react';
import { api, StudioApiError } from '../../shared/api/client';
import DownloadLink from '../../shared/DownloadLink';
import { compressImageFile } from '../../shared/imageCompress';
import ImageLightbox from '../messages/ImageLightbox';
import {
  STUDIO_ASPECTS,
  STUDIO_BUSY_MESSAGE,
  STUDIO_QUALITIES,
  STUDIO_REFERENCE_LIMIT,
  STUDIO_STYLES,
  aspectLabel,
  formatCreatedAt,
  formatDuration,
  formatPixels,
  normalizeStudioImage,
  qualityLabel,
  styleLabel,
  sortStudioImages,
  studioFileUrl,
  studioThumbUrl,
  studioResultText,
  studioStatusLabel,
  type StudioImage,
  type StudioReference,
} from './studioImages';
import './studio.css';

gsap.registerPlugin(useGSAP);

type ReferenceImage = { id: string; file: File; url: string };
type Preview = { src: string; alt: string; id?: string };

const POLL_MS = 1600;
const PIN_MS = 15000;
const PAGE_SIZE = 30;
const CONFIRM_MS = 4000;
const STUDIO_IMAGE_TYPES = new Set(['image/jpeg', 'image/png', 'image/webp']);
const STUDIO_IMAGE_ACCEPT = 'image/jpeg,image/png,image/webp';
const STUDIO_STYLE_CHIPS = ['写实照片', '动漫插画', '水彩手绘', '赛博朋克', '3D 渲染', '极简海报', '国风水墨', '像素风'];
const STUDIO_STYLE_SNIPPETS: Record<string, string> = {
  '写实照片': '写实照片风格，自然光影，细腻质感',
  '动漫插画': '动漫插画风格，明快配色，干净线条',
  '水彩手绘': '水彩手绘风格，柔和晕染，纸面纹理',
  '赛博朋克': '赛博朋克风格，霓虹光效，雨夜都市',
  '3D 渲染': '3D 渲染风格，柔和布光，材质细节',
  '极简海报': '极简海报构图，大色块，留白呼吸感',
  '国风水墨': '国风水墨意境，留白写意，墨色浓淡',
  '像素风': '像素艺术风格，16-bit 配色，复古颗粒',
};
const STUDIO_IDEAS = [
  '雨后的江南小巷，青石板路映着霓虹倒影，电影感构图',
  '窗台上的一杯咖啡与旧书，清晨逆光，浅景深',
  '机械朋克风格的猫形机器人，黄铜齿轮，暖光工作室',
  '雪山脚下的星空营地，长曝光银河，帐篷透出暖光',
  '盛夏泳池的水面特写，波光与影子交错的抽象画面',
  '老式地铁站台，列车进站带起的气流与虚影',
  '漂浮在云海之上的孤岛灯塔，黄昏柔光',
  '一桌热气腾腾的家常菜，俯拍视角，暖色灯光',
];

function createId() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`;
}

function isImageFile(file: File) {
  const type = (file.type || '').toLowerCase();
  if (type) return STUDIO_IMAGE_TYPES.has(type);
  return /\.(png|jpe?g|webp)$/i.test(file.name);
}

function isFileDrag(event: DragEvent<HTMLElement>) {
  return Array.from(event.dataTransfer?.types || []).includes('Files');
}

async function copyText(text: string) {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch { /* fall through to execCommand */ }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.opacity = '0';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

function qualityForSelect(value: string) {
  if (value === 'low' || value === 'high') return value;
  if (value === 'xhigh' || value === 'max') return 'high';
  return 'standard';
}

function clipboardImages(data: DataTransfer | null) {
  if (!data) return [];
  const fromItems = [...data.items]
    .filter(item => item.kind === 'file')
    .map(item => item.getAsFile())
    .filter((file): file is File => Boolean(file));
  const files = fromItems.length ? fromItems : [...data.files];
  return files.filter(isImageFile);
}

type StudioFilters = { status: string; q: string; pinnedOnly: boolean };

function useStudioFeed(filtersRef: { current: StudioFilters }) {
  const [serverItems, setServerItems] = useState<StudioImage[]>([]);
  const [pending, setPending] = useState<StudioImage[]>([]);
  const [loadError, setLoadError] = useState('');
  const [ready, setReady] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const timerRef = useRef<number | null>(null);
  const requestRef = useRef(0);
  const pinnedRef = useRef<Map<string, number>>(new Map());
  const deletedRef = useRef<Set<string>>(new Set());
  const mountedRef = useRef(true);
  const readyRef = useRef(false);
  const loadingMoreRef = useRef(false);
  const serverItemsRef = useRef<StudioImage[]>([]);
  serverItemsRef.current = serverItems;

  const clearTimer = () => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  const listParams = (limit: number, before?: string) => {
    const filters = filtersRef.current;
    return {
      limit,
      before,
      status: filters.status || undefined,
      q: filters.q || undefined,
      pinned: filters.pinnedOnly || undefined,
    };
  };

  const readList = (data: unknown) => {
    const images = data && typeof data === 'object' && 'images' in data ? (data as { images?: unknown }).images : undefined;
    if (!Array.isArray(images)) throw new Error('记录读取失败');
    const listed = sortStudioImages(images.flatMap(item => {
      const image = normalizeStudioImage(item);
      return image ? [image] : [];
    }));
    const more = 'hasMore' in (data as Record<string, unknown>) ? Boolean((data as { hasMore?: unknown }).hasMore) : false;
    return { listed, more };
  };

  const pull = useCallback(async () => {
    clearTimer();
    const requestId = ++requestRef.current;
    try {
      const data = await api.listStudioImages(listParams(PAGE_SIZE));
      if (!mountedRef.current || requestId !== requestRef.current) return;
      const { listed, more } = readList(data);
      for (const id of deletedRef.current) {
        if (!listed.some(item => item.id === id)) deletedRef.current.delete(id);
      }
      const incoming = listed.filter(item => !deletedRef.current.has(item.id));
      const now = Date.now();
      for (const item of incoming) pinnedRef.current.delete(item.id);
      setServerItems(current => {
        const firstIds = new Set(incoming.map(item => item.id));
        const kept = current.filter(item => !firstIds.has(item.id) && !deletedRef.current.has(item.id));
        return sortStudioImages([...kept, ...incoming]);
      });
      if (!readyRef.current) {
        readyRef.current = true;
        setHasMore(more);
      }
      setLoadError('');
      setReady(true);
      const pinnedActive = [...pinnedRef.current.values()].some(until => until > now);
      clearTimer();
      if (incoming.some(item => item.status === 'running') || pinnedActive) {
        timerRef.current = window.setTimeout(() => { void pull(); }, POLL_MS);
      }
    } catch (cause) {
      if (!mountedRef.current || requestId !== requestRef.current) return;
      setLoadError(cause instanceof Error ? cause.message : '记录读取失败');
      setReady(true);
      clearTimer();
      timerRef.current = window.setTimeout(() => { void pull(); }, 3000);
    }
  }, [filtersRef]);

  const loadMore = useCallback(async () => {
    if (loadingMoreRef.current) return;
    const sorted = sortStudioImages(serverItemsRef.current);
    const oldest = sorted[sorted.length - 1];
    if (!oldest) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    try {
      const data = await api.listStudioImages(listParams(PAGE_SIZE, `${oldest.pinned ? '1' : '0'}|${oldest.createdAt}|${oldest.id}`));
      if (!mountedRef.current) return;
      const { listed, more } = readList(data);
      const incoming = listed.filter(item => !deletedRef.current.has(item.id));
      setServerItems(current => {
        const have = new Set(current.map(item => item.id));
        return sortStudioImages([...current, ...incoming.filter(item => !have.has(item.id))]);
      });
      setHasMore(more);
      setLoadError('');
    } catch (cause) {
      if (mountedRef.current) setLoadError(cause instanceof Error ? cause.message : '记录读取失败');
    } finally {
      loadingMoreRef.current = false;
      if (mountedRef.current) setLoadingMore(false);
    }
  }, [filtersRef]);

  const reload = useCallback(() => {
    setServerItems([]);
    setHasMore(false);
    readyRef.current = false;
    void pull();
  }, [pull]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestRef.current += 1;
      clearTimer();
    };
  }, []);

  const pin = useCallback((id: string) => {
    pinnedRef.current.set(id, Date.now() + PIN_MS);
  }, []);

  const markDeleted = useCallback((id: string) => {
    deletedRef.current.add(id);
    pinnedRef.current.delete(id);
  }, []);

  const ensurePolling = useCallback(() => {
    if (timerRef.current !== null) return;
    timerRef.current = window.setTimeout(() => { void pull(); }, POLL_MS);
  }, [pull]);

  return { serverItems, setServerItems, pending, setPending, loadError, ready, hasMore, loadingMore, loadMore, reload, pin, markDeleted, ensurePolling };
}

const SELECT_MENU_MAX_HEIGHT = 280;
const SELECT_MENU_MIN_WIDTH = 132;

type StudioSelectOption = { value: string; label: string };

function StudioSelect({ id, modifier, value, options, ariaLabel, title, onChange }: {
  id: string;
  modifier: string;
  value: string;
  options: readonly StudioSelectOption[];
  ariaLabel: string;
  title: string;
  onChange: (value: string) => void;
}) {
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const itemRefs = useRef<Map<number, HTMLButtonElement>>(new Map());
  const restoreFocusRef = useRef(false);
  const [open, setOpen] = useState(false);
  const [anchor, setAnchor] = useState<{ left: number; top: number; bottom: number; width: number } | null>(null);
  const selected = options.findIndex(option => option.value === value);
  const selectedIndex = selected >= 0 ? selected : 0;
  const menuId = `${id}-menu`;

  const focusItem = (index: number) => {
    window.requestAnimationFrame(() => {
      itemRefs.current.get(index)?.focus();
    });
  };

  const closeMenu = (refocus: boolean) => {
    restoreFocusRef.current = refocus;
    setOpen(false);
    if (refocus) triggerRef.current?.focus();
  };

  const placeMenu = useCallback(() => {
    const el = triggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    setAnchor({ left: rect.left, top: rect.top, bottom: rect.bottom, width: rect.width });
  }, []);

  useEffect(() => {
    if (!open) {
      setAnchor(null);
      return;
    }
    placeMenu();
    const onWindowChange = () => placeMenu();
    window.addEventListener('resize', onWindowChange);
    window.addEventListener('scroll', onWindowChange, true);
    return () => {
      window.removeEventListener('resize', onWindowChange);
      window.removeEventListener('scroll', onWindowChange, true);
    };
  }, [open, placeMenu]);

  useEffect(() => {
    if (!open) return;
    focusItem(selectedIndex);
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (menuRef.current?.contains(target) || triggerRef.current?.contains(target)) return;
      closeMenu(false);
    };
    document.addEventListener('pointerdown', onPointerDown);
    return () => document.removeEventListener('pointerdown', onPointerDown);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const pick = (option: StudioSelectOption) => {
    onChange(option.value);
    closeMenu(true);
  };

  const position = (() => {
    if (!anchor) return null;
    const estimatedHeight = Math.min(SELECT_MENU_MAX_HEIGHT, options.length * 34 + 14);
    const spaceBelow = window.innerHeight - anchor.bottom;
    const openUp = spaceBelow < estimatedHeight + 12 && anchor.top > spaceBelow;
    const width = Math.max(anchor.width, SELECT_MENU_MIN_WIDTH);
    const left = Math.min(Math.max(8, anchor.left), Math.max(8, window.innerWidth - width - 8));
    const top = openUp ? Math.max(8, anchor.top - estimatedHeight - 6) : anchor.bottom + 6;
    return { left, top, width };
  })();

  return <>
    <button
      ref={triggerRef}
      type="button"
      id={id}
      className={`studio-select${open ? ' is-open' : ''} ${modifier}`}
      aria-haspopup="listbox"
      aria-expanded={open}
      aria-controls={open ? menuId : undefined}
      aria-label={ariaLabel}
      title={title}
      onClick={() => {
        if (open) closeMenu(true);
        else setOpen(true);
      }}
      onKeyDown={event => {
        if (open && (event.key === 'Escape' || event.key === 'ArrowUp' && event.altKey)) {
          event.preventDefault();
          closeMenu(true);
          return;
        }
        if (!open && (event.key === 'ArrowDown' || event.key === 'Enter' || event.key === ' ')) {
          event.preventDefault();
          setOpen(true);
        }
      }}
    >
      <span className="studio-select__label">{options[selectedIndex]?.label ?? ''}</span>
      <ChevronDown size={14} className="studio-select__chevron" aria-hidden="true" />
    </button>
    {open && position && createPortal(
      <div
        ref={menuRef}
        id={menuId}
        role="listbox"
        aria-label={ariaLabel}
        aria-activedescendant={`${id}-option-${options[selectedIndex]?.value}`}
        className="studio-select-menu"
        style={{ left: position.left, top: position.top, width: position.width }}
        onKeyDown={event => {
          if (event.key === 'Escape') {
            event.preventDefault();
            closeMenu(true);
            return;
          }
          if (event.key === 'Tab') {
            closeMenu(false);
            return;
          }
          if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
            event.preventDefault();
            const items = [...itemRefs.current.entries()].sort((a, b) => a[0] - b[0]).map(([, el]) => el);
            const current = items.indexOf(document.activeElement as HTMLButtonElement);
            const next = items[(current + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length];
            next?.focus();
            return;
          }
          if (event.key === 'Home' || event.key === 'End') {
            event.preventDefault();
            const items = [...itemRefs.current.entries()].sort((a, b) => a[0] - b[0]).map(([, el]) => el);
            (event.key === 'Home' ? items[0] : items[items.length - 1])?.focus();
          }
        }}
      >
        {options.map((option, index) => {
          const isSelected = option.value === value;
          return <button
            key={option.value}
            ref={el => {
              if (el) itemRefs.current.set(index, el);
              else itemRefs.current.delete(index);
            }}
            type="button"
            id={`${id}-option-${option.value}`}
            role="option"
            aria-selected={isSelected}
            className={`studio-select-menu__item${isSelected ? ' is-selected' : ''}`}
            tabIndex={-1}
            onClick={() => pick(option)}
          >
            <span className="studio-select-menu__label">{option.label}</span>
            {isSelected && <Check size={14} className="studio-select-menu__check" aria-hidden="true" />}
          </button>;
        })}
      </div>,
      document.body
    )}
  </>;
}

function StudioLoader({ startedAt }: { startedAt?: string }) {
  const started = Date.parse(startedAt || '');
  const hasStart = Number.isFinite(started);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!hasStart) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [hasStart, startedAt]);

  const elapsed = hasStart ? Math.max(0, Math.floor((now - started) / 1000)) : 0;
  return <div className="studio-loader" role="status" aria-live="polite">
    <div className="studio-loader__art" aria-hidden="true">
      <span className="studio-loader__halo" />
      <span className="studio-loader__ring studio-loader__ring--outer" />
      <span className="studio-loader__ring studio-loader__ring--inner" />
      <span className="studio-loader__core" />
      <span className="studio-loader__spark studio-loader__spark--1" />
      <span className="studio-loader__spark studio-loader__spark--2" />
      <span className="studio-loader__spark studio-loader__spark--3" />
    </div>
    <span className="studio-loader__label">
      <span className="studio-loader__pulse" aria-hidden="true" />
      {hasStart ? `正在生成 · ${elapsed}s` : '正在生成'}
    </span>
    <span className="studio-loader__hint">模型作画中，请稍候</span>
  </div>;
}

function StudioFrame({ item, onZoom, full }: { item: StudioImage; onZoom?: () => void; full?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const initialStatus = useRef(item.status);
  const [attempt, setAttempt] = useState(0);
  const [broken, setBroken] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [spinnerMinDone, setSpinnerMinDone] = useState(false);
  const spinnerTimer = useRef<number | null>(null);
  const showSpinner = item.status === 'succeeded' && !broken && (!loaded || !spinnerMinDone);

  // Reset before paint so a cached thumbnail/full image cannot fire its load
  // event between render and effect and swallow the loading state.
  useLayoutEffect(() => {
    setAttempt(0);
    setBroken(false);
    setLoaded(false);
    setSpinnerMinDone(false);
    if (spinnerTimer.current !== null) window.clearTimeout(spinnerTimer.current);
    spinnerTimer.current = window.setTimeout(() => {
      spinnerTimer.current = null;
      setSpinnerMinDone(true);
    }, full ? 300 : 180);
    return () => {
      if (spinnerTimer.current !== null) {
        window.clearTimeout(spinnerTimer.current);
        spinnerTimer.current = null;
      }
    };
  }, [item.id, item.status, full]);

  useGSAP(() => {
    if (item.status !== 'succeeded' || broken) return;
    const shouldFade = initialStatus.current === 'running';
    initialStatus.current = 'succeeded';
    if (!shouldFade) return;
    const mm = gsap.matchMedia();
    mm.add('(prefers-reduced-motion: no-preference)', () => {
      const image = ref.current?.querySelector('img');
      if (!image) return;
      gsap.fromTo(image, { opacity: 0.72 }, { opacity: 1, duration: 0.2, ease: 'power2.out', clearProps: 'opacity' });
    });
    return () => mm.revert();
  }, { scope: ref, dependencies: [item.status, item.id, broken, attempt], revertOnUpdate: true });

  let body = null;
  if (item.status === 'running') body = <StudioLoader startedAt={item.createdAt} />;
  else if (item.status === 'failed' || broken) body = <p className="studio-frame__note">{broken ? '图片读取失败' : '生成失败'}</p>;
  else if (item.status === 'succeeded') {
    const fullUrl = studioFileUrl(item.id);
    const image = <img
      src={full || attempt > 0 ? fullUrl : studioThumbUrl(item.id)}
      alt={item.prompt || '生成的图片'}
      draggable={false}
      loading={full ? undefined : 'lazy'}
      decoding="async"
      onLoad={() => setLoaded(true)}
      onError={() => {
        setLoaded(false);
        if (!full && attempt < 1) setAttempt(1);
        else setBroken(true);
      }}
    />;
    const content = onZoom
      ? <button type="button" className="studio-frame__open" onClick={onZoom} aria-label="查看大图">{image}</button>
      : image;
    body = <>
      {content}
      <span className={`studio-frame__loading${showSpinner ? ' is-visible' : ''}`} role="status" aria-label="图片加载中" aria-hidden={!showSpinner}>
        <Loader2 size={full ? 26 : 22} className="studio-frame__spinner" aria-hidden="true" />
      </span>
    </>;
  }

  return <div ref={ref} className="studio-frame" aria-busy={item.status === 'running'}>{body}</div>;
}

function StudioCard({ item, deleting, confirming, onOpen, onRequestDelete, onConfirmDelete, onRetry, onTogglePin }: { item: StudioImage; deleting: boolean; confirming: boolean; onOpen: (id: string) => void; onRequestDelete: (id: string) => void; onConfirmDelete: (id: string) => void; onRetry: (item: StudioImage) => void; onTogglePin: (item: StudioImage) => void }) {
  const isLocal = item.id.startsWith('local-');
  const canDownload = item.status === 'succeeded' && !isLocal;
  const canRetry = item.status === 'failed' && !isLocal && item.prompt.trim().length > 0;
  return <div className="studio-card">
    <button
      type="button"
      className="studio-card__open"
      data-studio-id={item.id}
      aria-label={`${studioStatusLabel(item.status)}。${item.prompt || '未填写提示词'}`}
      onClick={() => onOpen(item.id)}
    >
      <StudioFrame item={item} />
      <span className="studio-card__copy">
        <span className={`studio-card__status is-${item.status}`}>{studioStatusLabel(item.status)}</span>
        <span className="studio-card__prompt">{item.prompt || '未填写提示词'}</span>
        {item.status === 'failed' && item.error && <span className="studio-card__error">{item.error}</span>}
      </span>
    </button>
    <div className="studio-card__actions">
      <button
        type="button"
        className={`studio-card__action studio-card__star${item.pinned ? ' is-active' : ''}`}
        aria-pressed={item.pinned}
        aria-label={item.pinned ? '取消收藏' : '收藏'}
        title={item.pinned ? '取消收藏' : '收藏'}
        onClick={() => onTogglePin(item)}
      >
        <Star size={13} fill={item.pinned ? 'currentColor' : 'none'} aria-hidden="true" />
      </button>
      {canDownload && <DownloadLink className="studio-card__action" href={`${studioFileUrl(item.id)}?download=1`} name={item.prompt ? `${item.prompt.slice(0, 24)}.png` : '生成图片'} aria-label="下载图片" title="下载"><Download size={13} aria-hidden="true" /></DownloadLink>}
      {canRetry && <button type="button" className="studio-card__action" onClick={() => onRetry(item)} aria-label="重试生成" title="重试">重试</button>}
      <button
        type="button"
        className={`studio-delete${confirming ? ' is-confirming' : ''}`}
        disabled={deleting}
        onClick={() => { if (confirming) onConfirmDelete(item.id); else onRequestDelete(item.id); }}
      >{confirming ? '确认删除' : '删除'}</button>
    </div>
  </div>;
}

function StudioDetail({ item, zoomOpen, deleting, confirmingDelete, cooldownLeft, error, hasPrev, hasNext, onClose, onZoom, onPrev, onNext, onRequestDelete, onConfirmDelete, onRegenerate, onPreview, onReuse, onUseAsReference, onUseReference, onTogglePin }: {
  item: StudioImage;
  zoomOpen: boolean;
  deleting: boolean;
  confirmingDelete: boolean;
  cooldownLeft: number;
  error: string;
  hasPrev: boolean;
  hasNext: boolean;
  onClose: () => void;
  onZoom: () => void;
  onPrev: () => void;
  onNext: () => void;
  onRequestDelete: (id: string) => void;
  onConfirmDelete: (id: string) => void;
  onRegenerate: () => void;
  onPreview: (src: string) => void;
  onReuse: (item: StudioImage) => void;
  onUseAsReference: (item: StudioImage) => void;
  onUseReference: (reference: StudioReference) => void;
  onTogglePin: (item: StudioImage) => void;
}) {
  const panelRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const onCloseRef = useRef(onClose);
  const zoomOpenRef = useRef(zoomOpen);
  const navRef = useRef({ hasPrev, hasNext, onPrev, onNext });
  const copyTimerRef = useRef<number | null>(null);
  const [copied, setCopied] = useState(false);
  onCloseRef.current = onClose;
  zoomOpenRef.current = zoomOpen;
  navRef.current = { hasPrev, hasNext, onPrev, onNext };

  useGSAP(() => {
    const panel = panelRef.current;
    if (!panel) return;
    const mm = gsap.matchMedia();
    mm.add('(prefers-reduced-motion: no-preference)', () => {
      gsap.fromTo(panel, { opacity: 0.84, y: 8 }, {
        opacity: 1, y: 0, duration: 0.22, ease: 'power3.out', clearProps: 'opacity,transform',
      });
    });
    return () => mm.revert();
  }, { scope: panelRef });

  useEffect(() => {
    closeRef.current?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (zoomOpenRef.current) return;
      if (event.key === 'Escape') {
        event.preventDefault();
        onCloseRef.current();
        return;
      }
      if (event.key === 'ArrowLeft' && navRef.current.hasPrev) {
        event.preventDefault();
        navRef.current.onPrev();
        return;
      }
      if (event.key === 'ArrowRight' && navRef.current.hasNext) {
        event.preventDefault();
        navRef.current.onNext();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, []);

  useEffect(() => () => {
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
  }, []);

  const handleCopy = async () => {
    if (!item.prompt.trim()) return;
    if (!await copyText(item.prompt)) return;
    setCopied(true);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setCopied(false), 1500);
  };

  const canDownload = item.status === 'succeeded' && !item.id.startsWith('local-');

  return createPortal(
    <div
      className="studio-detail"
      role="presentation"
      onClick={event => { if (event.target === event.currentTarget) onClose(); }}
    >
      <div ref={panelRef} className="studio-detail__panel" role="dialog" aria-modal="true" aria-labelledby="studio-detail-title" onClick={event => event.stopPropagation()}>
        <div className="studio-detail__top">
          <h2 id="studio-detail-title">生成详情</h2>
          <div className="studio-detail__actions">
            <button type="button" className="icon-button" onClick={onPrev} disabled={!hasPrev} aria-label="上一张" title="上一张（←）"><ChevronLeft size={17} /></button>
            <button type="button" className="icon-button" onClick={onNext} disabled={!hasNext} aria-label="下一张" title="下一张（→）"><ChevronRight size={17} /></button>
            {item.status === 'succeeded' && <button type="button" className="studio-tool" onClick={() => onUseAsReference(item)} title="把这张图加入参考图并准备改图">继续改图</button>}
            <button type="button" className="studio-tool" disabled={!item.prompt.trim()} onClick={() => onReuse(item)} title="把提示词和参数填回输入框">复用参数</button>
            <button type="button" className="studio-tool" disabled={!item.prompt.trim()} onClick={() => { void handleCopy(); }} title="复制提示词">{copied ? <Check size={13} aria-hidden="true" /> : <Copy size={13} aria-hidden="true" />}{copied ? '已复制' : '复制提示词'}</button>
            <button type="button" className={`studio-tool${item.pinned ? ' is-active' : ''}`} onClick={() => onTogglePin(item)} title={item.pinned ? '取消收藏' : '收藏'} aria-pressed={item.pinned}><Star size={13} fill={item.pinned ? 'currentColor' : 'none'} aria-hidden="true" />{item.pinned ? '已收藏' : '收藏'}</button>
            {canDownload && <DownloadLink className="studio-tool" href={`${studioFileUrl(item.id)}?download=1`} name={item.prompt ? `${item.prompt.slice(0, 24)}.png` : '生成图片'} title="下载图片"><Download size={13} aria-hidden="true" />下载</DownloadLink>}
            <button type="button" className="studio-retry" disabled={deleting || cooldownLeft > 0 || !item.prompt.trim()} onClick={onRegenerate}>{cooldownLeft > 0 ? `${cooldownLeft}s` : '重新生成'}</button>
            <button type="button" className={`studio-delete${confirmingDelete ? ' is-confirming' : ''}`} disabled={deleting} onClick={() => { if (confirmingDelete) onConfirmDelete(item.id); else onRequestDelete(item.id); }}>{confirmingDelete ? '确认删除' : '删除'}</button>
            <button ref={closeRef} type="button" className="icon-button" onClick={onClose} aria-label="关闭详情" title="关闭"><X size={19} /></button>
          </div>
        </div>
        <div className="studio-detail__frame">
          <StudioFrame item={item} full onZoom={item.status === 'succeeded' ? onZoom : undefined} />
        </div>
        <div className="studio-detail__meta">
        {error && <p className="error">{error}</p>}
        <dl className="studio-meta">
          <div><dt>比例</dt><dd>{aspectLabel(item.aspectRatio)}</dd></div>
          <div><dt>质量</dt><dd>{qualityLabel(item.quality)}</dd></div>
          <div><dt>风格</dt><dd>{styleLabel(item.style)}</dd></div>
          <div><dt>像素宽×高</dt><dd>{formatPixels(item.width, item.height)}</dd></div>
          <div><dt>提示词</dt><dd>{item.prompt || '—'}</dd></div>
          <div><dt>生成耗时</dt><dd>{formatDuration(item.durationMs)}</dd></div>
          <div><dt>日期</dt><dd>{formatCreatedAt(item.createdAt)}</dd></div>
          <div><dt>响应或错误原因</dt><dd>{studioResultText(item)}</dd></div>
        </dl>
        {item.references.length > 0 && <div className="studio-detail__refs">
          {item.references.map((reference, index) => <div key={reference.id} className="studio-detail__refitem">
            <button
              type="button"
              className="studio-detail__ref"
              aria-label={`查看参考图 ${index + 1}`}
              title="查看参考图"
              onClick={() => onPreview(reference.url)}
            >
              <img src={reference.thumbUrl || reference.url} alt="" draggable={false} loading="lazy" decoding="async" onError={event => { event.currentTarget.src = reference.url; }} />
            </button>
            <button type="button" className="studio-ref-use" onClick={() => onUseReference(reference)} title="把这张参考图加入当前输入">用作参考图</button>
          </div>)}
        </div>}
        </div>
      </div>
    </div>,
    document.body
  );
}

export default function ImageStudioPage() {
  const composerRef = useRef<HTMLFormElement>(null);
  const galleryRef = useRef<HTMLDivElement>(null);
  const loadMoreSentinelRef = useRef<HTMLDivElement>(null);
  const promptRef = useRef<HTMLTextAreaElement>(null);
  const referencesRef = useRef<ReferenceImage[]>([]);
  const [statusFilter, setStatusFilter] = useState<'all' | 'succeeded' | 'failed'>('all');
  const [queryInput, setQueryInput] = useState('');
  const [query, setQuery] = useState('');
  const [pinnedOnly, setPinnedOnly] = useState(false);
  const filterRef = useRef<StudioFilters>({ status: '', q: '', pinnedOnly: false });
  const { serverItems, setServerItems, pending, setPending, loadError, ready, hasMore, loadingMore, loadMore, reload, pin, markDeleted, ensurePolling } = useStudioFeed(filterRef);
  const [prompt, setPrompt] = useState('');
  const [aspectRatio, setAspectRatio] = useState<(typeof STUDIO_ASPECTS)[number]>('auto');
  const [quality, setQuality] = useState<(typeof STUDIO_QUALITIES)[number]>('standard');
  const [style, setStyle] = useState<(typeof STUDIO_STYLES)[number]>('vivid');
  const [references, setReferences] = useState<ReferenceImage[]>([]);
  const [formError, setFormError] = useState('');
  const [limitMessage, setLimitMessage] = useState('');
  const [cooldownUntil, setCooldownUntil] = useState(0);
  const [cooldownNow, setCooldownNow] = useState(0);
  const cooldownUntilRef = useRef(0);
  const [detailId, setDetailId] = useState<string | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [deleteError, setDeleteError] = useState<{ id: string; message: string } | null>(null);
  const [detailError, setDetailError] = useState('');
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const confirmTimerRef = useRef<number | null>(null);
  const preloadsRef = useRef<Map<string, HTMLImageElement>>(new Map());
  const preloadTimerRef = useRef<number | null>(null);
  const [dragActive, setDragActive] = useState(false);
  const [pinningId, setPinningId] = useState<string | null>(null);
  referencesRef.current = references;
  filterRef.current = { status: statusFilter === 'all' ? '' : statusFilter, q: query, pinnedOnly };

  const clearConfirmTimer = () => {
    if (confirmTimerRef.current !== null) {
      window.clearTimeout(confirmTimerRef.current);
      confirmTimerRef.current = null;
    }
  };

  useEffect(() => () => {
    clearConfirmTimer();
  }, []);

  useEffect(() => {
    const timer = window.setTimeout(() => setQuery(queryInput.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [queryInput]);

  const filterKey = `${statusFilter}|${query}|${pinnedOnly}`;
  useEffect(() => {
    reload();
  }, [filterKey, reload]);

  const loadedCount = serverItems.length;
  useEffect(() => {
    const sentinel = loadMoreSentinelRef.current;
    if (!sentinel || !ready || !hasMore || loadingMore || loadError) return;
    if (typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) {
        observer.disconnect();
        void loadMore();
      }
    }, { root: null, rootMargin: '240px 0px' });
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [ready, hasMore, loadingMore, loadError, loadMore, loadedCount]);

  const syncPromptHeight = useCallback(() => {
    const node = promptRef.current;
    if (!node) return;
    node.style.height = '';
    if (node.value) node.style.height = `${node.scrollHeight}px`;
  }, []);

  useLayoutEffect(syncPromptHeight, [prompt, syncPromptHeight]);

  useEffect(() => {
    const card = promptRef.current?.parentElement;
    if (!card) return;
    let width = card.clientWidth;
    let frame = 0;
    const resize = () => {
      const nextWidth = card.clientWidth;
      if (nextWidth === width) return;
      width = nextWidth;
      window.cancelAnimationFrame(frame);
      frame = window.requestAnimationFrame(syncPromptHeight);
    };
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(resize) : null;
    if (observer) observer.observe(card);
    else window.addEventListener('resize', resize);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', resize);
      window.cancelAnimationFrame(frame);
    };
  }, [syncPromptHeight]);

  useEffect(() => () => {
    for (const item of referencesRef.current) URL.revokeObjectURL(item.url);
  }, []);

  useGSAP(() => {
    const composer = composerRef.current;
    if (!composer) return;
    const mm = gsap.matchMedia();
    mm.add('(prefers-reduced-motion: no-preference)', () => {
      gsap.fromTo(composer, { opacity: 0.84, y: 6 }, {
        opacity: 1, y: 0, duration: 0.22, ease: 'power2.out', clearProps: 'opacity,transform',
      });
    });
    return () => mm.revert();
  }, { scope: composerRef });

  const items = sortStudioImages([...pending, ...serverItems]);
  const detail = items.find(item => item.id === detailId) || null;

  const addFiles = (list: FileList | File[] | null) => {
    if (!list?.length) return;
    const incoming = [...list].filter(isImageFile);
    if (!incoming.length) {
      setFormError('参考图仅支持 JPEG、PNG、WebP 图片');
      return;
    }
    const room = STUDIO_REFERENCE_LIMIT - references.length;
    if (room <= 0) {
      setFormError('最多上传 16 张参考图');
      return;
    }
    const chosen = incoming.slice(0, room);
    setFormError(incoming.length > room ? '最多上传 16 张参考图' : '');
    // 参考图同样先压缩长边与体积，再生成预览，减少上传体积与后续请求成本。
    void Promise.all(chosen.map(async file => ({ id: createId(), file: await compressImageFile(file) }))).then(items => {
      const prepared = items.map(item => ({ ...item, url: URL.createObjectURL(item.file) }));
      const roomNow = Math.max(0, STUDIO_REFERENCE_LIMIT - referencesRef.current.length);
      const keep = prepared.slice(0, roomNow);
      prepared.slice(keep.length).forEach(item => URL.revokeObjectURL(item.url));
      if (keep.length) setReferences(current => [...current, ...keep].slice(0, STUDIO_REFERENCE_LIMIT));
      if (prepared.length > roomNow) setFormError('最多上传 16 张参考图');
    });
  };

  const addReferenceFromUrl = async (url: string, namePrefix: string): Promise<boolean> => {
    if (referencesRef.current.length >= STUDIO_REFERENCE_LIMIT) {
      setDetailError('最多上传 16 张参考图');
      return false;
    }
    try {
      const res = await fetch(url, { credentials: 'include' });
      if (!res.ok) throw new Error('图片读取失败');
      const blob = await res.blob();
      const type = (blob.type || '').toLowerCase();
      if (!STUDIO_IMAGE_TYPES.has(type)) throw new Error('参考图仅支持 JPEG、PNG、WebP 图片');
      const ext = type === 'image/png' ? 'png' : type === 'image/webp' ? 'webp' : 'jpg';
      const file = new File([blob], `${namePrefix}.${ext}`, { type });
      const next: ReferenceImage = { id: createId(), file, url: URL.createObjectURL(file) };
      let added = false;
      setReferences(current => {
        if (current.length >= STUDIO_REFERENCE_LIMIT) return current;
        added = true;
        return [...current, next];
      });
      if (!added) {
        URL.revokeObjectURL(next.url);
        setDetailError('最多上传 16 张参考图');
        return false;
      }
      return true;
    } catch (cause) {
      setDetailError(cause instanceof Error ? cause.message : '图片读取失败');
      return false;
    }
  };

  const removeReference = (id: string) => {
    const target = references.find(item => item.id === id);
    if (target) URL.revokeObjectURL(target.url);
    setReferences(current => current.filter(item => item.id !== id));
  };

  const openDetail = (id: string) => {
    clearConfirmTimer();
    setConfirmDeleteId(null);
    setDetailError('');
    setDetailId(id);
  };

  const forgetImage = (id: string) => {
    markDeleted(id);
    setPending(current => current.filter(item => item.id !== id));
    setServerItems(current => current.filter(item => item.id !== id));
    setDetailId(current => current === id ? null : current);
    setPreview(current => current?.src === studioFileUrl(id) ? null : current);
  };

  const deleteImage = async (id: string) => {
    if (deletingId) return;
    clearConfirmTimer();
    setConfirmDeleteId(null);
    setDeleteError(null);
    setDetailError('');
    if (id.startsWith('local-')) {
      forgetImage(id);
      return;
    }
    setDeletingId(id);
    try {
      await api.deleteStudioImage(id);
      forgetImage(id);
    } catch (cause) {
      const missing = cause instanceof StudioApiError && cause.status === 404;
      if (missing) forgetImage(id);
      setDeleteError({ id, message: cause instanceof Error ? cause.message : '删除失败' });
    } finally {
      setDeletingId(current => current === id ? null : current);
    }
  };

  const requestDelete = (id: string) => {
    clearConfirmTimer();
    setConfirmDeleteId(id);
    confirmTimerRef.current = window.setTimeout(() => {
      confirmTimerRef.current = null;
      setConfirmDeleteId(current => current === id ? null : current);
    }, CONFIRM_MS);
  };

  const confirmDelete = (id: string) => {
    clearConfirmTimer();
    setConfirmDeleteId(null);
    void deleteImage(id);
  };

  const closeDetail = () => {
    const id = detailId;
    clearConfirmTimer();
    setConfirmDeleteId(null);
    setDetailError('');
    setDetailId(null);
    if (!id) return;
    window.requestAnimationFrame(() => {
      galleryRef.current?.querySelector<HTMLButtonElement>(`[data-studio-id="${CSS.escape(id)}"]`)?.focus();
    });
  };

  const focusComposer = () => {
    window.requestAnimationFrame(() => {
      promptRef.current?.focus();
      composerRef.current?.scrollIntoView({ block: 'center', behavior: 'smooth' });
    });
  };

  const reuseParams = (item: StudioImage) => {
    setPrompt(item.prompt);
    setAspectRatio((STUDIO_ASPECTS as readonly string[]).includes(item.aspectRatio) ? item.aspectRatio as (typeof STUDIO_ASPECTS)[number] : 'auto');
    setQuality(qualityForSelect(item.quality));
    setStyle(item.style === 'natural' ? 'natural' : 'vivid');
    setFormError('');
    setLimitMessage('');
    closeDetail();
    focusComposer();
  };

  const useResultAsReference = async (item: StudioImage) => {
    if (item.status !== 'succeeded' || item.id.startsWith('local-')) return;
    setDetailError('');
    if (!await addReferenceFromUrl(studioFileUrl(item.id), `studio-${item.id}`)) return;
    if (!prompt.trim()) setPrompt(item.prompt);
    closeDetail();
    focusComposer();
  };

  const useReference = async (reference: StudioReference) => {
    setDetailError('');
    if (!await addReferenceFromUrl(reference.url, `ref-${reference.id}`)) return;
    closeDetail();
    focusComposer();
  };

  const retryGeneration = (item: StudioImage) => {
    void submitGeneration({
      promptText: item.prompt,
      aspectRatio: item.aspectRatio,
      quality: item.quality,
      style: item.style,
      images: [],
      sourceId: item.id,
      openDetail: false,
    });
  };

  const togglePin = async (item: StudioImage) => {
    if (pinningId || item.id.startsWith('local-')) return;
    setPinningId(item.id);
    try {
      const data = await api.toggleStudioPin(item.id, !item.pinned);
      const image = normalizeStudioImage((data as { image?: unknown }).image);
      if (image) {
        setServerItems(current => {
          if (!current.some(entry => entry.id === image.id)) return current;
          // 收藏只切换标记，条目保持在原位置；在“只看收藏”中取消收藏则移除。
          if (pinnedOnly && !image.pinned) return current.filter(entry => entry.id !== image.id);
          return current.map(entry => entry.id === image.id ? image : entry);
        });
      }
    } catch (cause) {
      setFormError(cause instanceof Error ? cause.message : '操作失败');
    } finally {
      setPinningId(current => current === item.id ? null : current);
    }
  };

  const appendPromptSnippet = (snippet: string) => {
    const current = prompt.trim();
    if (!current) {
      setPrompt(snippet);
      return;
    }
    const separator = /[，,。；;！!？?\s-]$/.test(current) ? '' : '，';
    setPrompt(`${current}${separator}${snippet}`);
  };

  const appendInspiration = () => {
    const current = prompt.trim();
    const pool = STUDIO_IDEAS.filter(idea => idea !== current);
    const idea = pool[Math.floor(Math.random() * pool.length)] || STUDIO_IDEAS[0];
    setPrompt(idea);
  };

  const navItems = items.filter(item => !item.id.startsWith('local-'));
  const detailIndex = detail ? navItems.findIndex(item => item.id === detail.id) : -1;
  const hasPrev = detailIndex > 0;
  const hasNext = detailIndex >= 0 && detailIndex < navItems.length - 1;
  const navigateDetail = (delta: number) => {
    if (detailIndex < 0) return;
    const next = navItems[detailIndex + delta];
    if (!next) return;
    clearConfirmTimer();
    setConfirmDeleteId(null);
    setDetailError('');
    setDetailId(next.id);
  };

  const zoomItems = items.filter(item => item.status === 'succeeded' && !item.id.startsWith('local-'));
  const zoomIndex = preview?.id ? zoomItems.findIndex(item => item.id === preview.id) : -1;
  const zoomHasPrev = zoomIndex > 0;
  const zoomHasNext = zoomIndex >= 0 && zoomIndex < zoomItems.length - 1;
  const navigateZoom = (delta: number) => {
    if (!preview?.id || zoomIndex < 0) return;
    const next = zoomItems[zoomIndex + delta];
    if (!next) return;
    // Only the lightbox moves while zooming; the detail card underneath keeps
    // its current content and is synced once when the lightbox closes.
    setPreview({ src: studioFileUrl(next.id), alt: next.prompt || '生成的图片', id: next.id });
  };

  const closePreview = () => {
    const id = preview?.id;
    setPreview(null);
    if (id) setDetailId(current => current === id ? current : id);
  };

  const cancelPreloads = () => {
    if (preloadTimerRef.current !== null) {
      window.clearTimeout(preloadTimerRef.current);
      preloadTimerRef.current = null;
    }
    for (const [id, image] of preloadsRef.current) {
      image.onload = null;
      image.onerror = null;
      // Clearing src aborts an in-flight request so stale images do not hold
      // connections while the user is jumping to a newer image.
      image.src = '';
      preloadsRef.current.delete(id);
    }
  };

  const preloadImage = (id?: string) => {
    if (!id || preloadsRef.current.has(id)) return;
    const image = new Image();
    image.decoding = 'async';
    (image as HTMLImageElement & { fetchPriority?: string }).fetchPriority = 'low';
    image.onload = () => preloadsRef.current.delete(id);
    image.onerror = () => preloadsRef.current.delete(id);
    preloadsRef.current.set(id, image);
    image.src = studioFileUrl(id);
  };

  const warmAround = (centerId: string, kind: 'zoom' | 'detail') => {
    if (kind === 'zoom') {
      const index = zoomItems.findIndex(item => item.id === centerId);
      if (index < 0) return;
      // Nearest next first, then previous, then one extra step out.
      for (const delta of [1, -1, 2, -2]) preloadImage(zoomItems[index + delta]?.id);
      return;
    }
    const index = navItems.findIndex(item => item.id === centerId);
    if (index < 0) return;
    for (const delta of [1, -1]) {
      const neighbor = navItems[index + delta];
      if (neighbor && neighbor.status === 'succeeded' && !neighbor.id.startsWith('local-')) preloadImage(neighbor.id);
    }
  };

  // Whatever the user is looking at right now has top priority: any unfinished
  // warmup is aborted on every switch. Neighbours are only warmed after the
  // current image finished loading (zoom lightbox) or after switching settles
  // (detail dialog), so rapid next-clicks never queue behind stale preloads.
  useEffect(() => {
    cancelPreloads();
    if (preview?.id || !detailId) return;
    const center = detailId;
    preloadTimerRef.current = window.setTimeout(() => {
      preloadTimerRef.current = null;
      warmAround(center, 'detail');
    }, 500);
    return () => {
      if (preloadTimerRef.current !== null) {
        window.clearTimeout(preloadTimerRef.current);
        preloadTimerRef.current = null;
      }
    };
  }, [preview?.id, detailId]);

  useEffect(() => () => cancelPreloads(), []);

  const cooldownLeft = Math.max(0, Math.ceil((cooldownUntil - cooldownNow) / 1000));

  useEffect(() => {
    if (cooldownUntil <= Date.now()) return;
    const timer = window.setInterval(() => setCooldownNow(Date.now()), 200);
    return () => window.clearInterval(timer);
  }, [cooldownUntil]);

  const submitGeneration = async (input: { promptText: string; aspectRatio: string; quality: string; style: string; images: File[]; sourceId?: string; openDetail: boolean }) => {
    if (Date.now() < cooldownUntilRef.current) return;
    const promptText = input.promptText.trim();
    if (!promptText) {
      setFormError('请输入提示词');
      return;
    }
    const now = Date.now();
    const until = now + 3000;
    cooldownUntilRef.current = until;
    setCooldownNow(now);
    setCooldownUntil(until);
    const clientKey = `local-${createId()}`;
    const optimistic: StudioImage = {
      id: clientKey,
      prompt: promptText,
      aspectRatio: input.aspectRatio,
      quality: input.quality,
      style: input.style,
      width: null,
      height: null,
      status: 'running',
      error: null,
      durationMs: null,
      createdAt: new Date().toISOString(),
      references: [],
      pinned: false,
    };
    setFormError('');
    setLimitMessage('');
    setPending(current => [optimistic, ...current]);
    if (input.openDetail) setDetailId(clientKey);
    try {
      const data = await api.createStudioImage({ prompt: promptText, aspectRatio: input.aspectRatio, quality: input.quality, style: input.style, images: input.images, sourceId: input.sourceId });
      const payload = data && typeof data === 'object' && 'image' in data ? data.image : undefined;
      const image = normalizeStudioImage(payload);
      if (!image) throw new Error('生成结果无法读取');
      pin(image.id);
      setPending(current => current.filter(item => item.id !== clientKey));
      setServerItems(current => sortStudioImages([image, ...current.filter(item => item.id !== image.id)]));
      setDetailId(current => current === clientKey ? image.id : current);
      ensurePolling();
    } catch (cause) {
      setPending(current => current.filter(item => item.id !== clientKey));
      setDetailId(current => current === clientKey ? null : current);
      if (cause instanceof StudioApiError && cause.status === 409) setLimitMessage(STUDIO_BUSY_MESSAGE);
      else setFormError(cause instanceof Error ? cause.message : '生成失败');
    }
  };

  const generate = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    await submitGeneration({
      promptText: prompt,
      aspectRatio,
      quality,
      style,
      images: references.map(item => item.file),
      openDetail: false,
    });
  };

  const regenerate = () => {
    if (!detail) return;
    void submitGeneration({
      promptText: detail.prompt,
      aspectRatio: detail.aspectRatio,
      quality: detail.quality,
      style: detail.style,
      images: [],
      sourceId: detail.id,
      openDetail: true,
    });
  };

  return <div
    className={`studio${dragActive ? ' is-dragging' : ''}`}
    onDragOver={event => {
      if (!isFileDrag(event)) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = 'copy';
      if (!dragActive) setDragActive(true);
    }}
    onDragLeave={event => {
      const next = event.relatedTarget;
      if (next instanceof Node && event.currentTarget.contains(next)) return;
      if (dragActive) setDragActive(false);
    }}
    onDrop={event => {
      if (!isFileDrag(event)) return;
      event.preventDefault();
      setDragActive(false);
      addFiles(event.dataTransfer.files);
    }}
  >
    <div className="studio-history">
      <div className="studio-board">
        <div className="studio-filters">
          <div className="studio-filters__chips" role="group" aria-label="筛选图片">
            <button type="button" className={`studio-chip${statusFilter === 'all' ? ' is-active' : ''}`} aria-pressed={statusFilter === 'all'} onClick={() => setStatusFilter('all')}>全部</button>
            <button type="button" className={`studio-chip${statusFilter === 'succeeded' ? ' is-active' : ''}`} aria-pressed={statusFilter === 'succeeded'} onClick={() => setStatusFilter('succeeded')}>已完成</button>
            <button type="button" className={`studio-chip${statusFilter === 'failed' ? ' is-active' : ''}`} aria-pressed={statusFilter === 'failed'} onClick={() => setStatusFilter('failed')}>失败</button>
            <button type="button" className={`studio-chip${pinnedOnly ? ' is-active' : ''}`} aria-pressed={pinnedOnly} onClick={() => setPinnedOnly(current => !current)}>
              <Star size={12} fill={pinnedOnly ? 'currentColor' : 'none'} aria-hidden="true" />收藏
            </button>
          </div>
          <input
            className="studio-search"
            type="search"
            placeholder="搜索提示词"
            aria-label="搜索提示词"
            value={queryInput}
            onChange={event => setQueryInput(event.target.value)}
          />
        </div>
        {loadError && <p className="error studio-load-error">{loadError}</p>}
        {deleteError && detailId !== deleteError.id && <p className="error studio-load-error">{deleteError.message}</p>}
        {!ready && <p className="studio-empty">正在读取</p>}
        <div ref={galleryRef} className="studio-gallery">
          {items.map(item => <StudioCard
            key={item.id}
            item={item}
            deleting={deletingId === item.id}
            confirming={confirmDeleteId === item.id}
            onOpen={openDetail}
            onRequestDelete={requestDelete}
            onConfirmDelete={confirmDelete}
            onRetry={retryGeneration}
            onTogglePin={item => { void togglePin(item); }}
          />)}
        </div>
        {hasMore && <div ref={loadMoreSentinelRef} className="studio-more" aria-hidden="true">
          {loadingMore && <span className="studio-more__hint">正在加载…</span>}
        </div>}
      </div>
    </div>
    <form ref={composerRef} className="composer studio-composer" onSubmit={event => { void generate(event); }}>
      <div className="studio-bar">
        {references.length > 0 && <div className="studio-refs">
          {references.map(item => <div className="attach-thumb" key={item.id}>
            <img src={item.url} alt={item.file.name} draggable={false} onDoubleClick={() => setPreview({ src: item.url, alt: item.file.name })} />
            <button type="button" className="attach-thumb__remove" onClick={() => removeReference(item.id)} onDoubleClick={event => event.stopPropagation()} aria-label={`移除参考图 ${item.file.name}`} title="移除">
              <X size={12} />
            </button>
          </div>)}
        </div>}
        <div className="prompt-card studio-prompt-card">
          <textarea
            ref={promptRef}
            id="studio-prompt"
            className="prompt-card__field studio-prompt"
            name="prompt"
            rows={1}
            value={prompt}
            aria-label="提示词"
            autoComplete="off"
            onChange={event => setPrompt(event.target.value)}
            onKeyDown={event => {
              if (event.key !== 'Enter' || !(event.metaKey || event.ctrlKey) || event.nativeEvent.isComposing) return;
              event.preventDefault();
              composerRef.current?.requestSubmit();
            }}
            onPaste={event => {
              const images = clipboardImages(event.clipboardData);
              if (!images.length) return;
              event.preventDefault();
              addFiles(images);
            }}
          />
          <div className="studio-chips" role="toolbar" aria-label="风格快捷标签与灵感">
            <button type="button" className="studio-chip studio-chip--idea" onClick={appendInspiration} title="随机换一个灵感提示词">
              <Sparkles size={12} aria-hidden="true" />灵感
            </button>
            {STUDIO_STYLE_CHIPS.map(chip => (
              <button key={chip} type="button" className="studio-chip" onClick={() => appendPromptSnippet(STUDIO_STYLE_SNIPPETS[chip])} title={`追加“${STUDIO_STYLE_SNIPPETS[chip]}”到提示词`}>
                {chip}
              </button>
            ))}
          </div>
          <div className="prompt-card__toolbar studio-toolbar">
            <label className={references.length >= STUDIO_REFERENCE_LIMIT ? 'studio-upload is-disabled' : 'studio-upload'}>
              <ImagePlus size={15} aria-hidden="true" />
              <span>参考图 {references.length}/{STUDIO_REFERENCE_LIMIT}</span>
              <input
                type="file"
                accept={STUDIO_IMAGE_ACCEPT}
                multiple
                disabled={references.length >= STUDIO_REFERENCE_LIMIT}
                aria-label="上传参考图"
                onChange={event => {
                  addFiles(event.target.files);
                  event.currentTarget.value = '';
                }}
              />
            </label>
            <StudioSelect
              id="studio-aspect"
              modifier="studio-select--aspect"
              ariaLabel="画面比例"
              title="画面比例"
              value={aspectRatio}
              options={STUDIO_ASPECTS.map(item => ({ value: item, label: aspectLabel(item) }))}
              onChange={item => setAspectRatio(item as (typeof STUDIO_ASPECTS)[number])}
            />
            <StudioSelect
              id="studio-quality"
              modifier="studio-select--quality"
              ariaLabel="画质"
              title="画质"
              value={quality}
              options={STUDIO_QUALITIES.map(item => ({ value: item, label: qualityLabel(item) }))}
              onChange={item => setQuality(item as (typeof STUDIO_QUALITIES)[number])}
            />
            <StudioSelect
              id="studio-style"
              modifier="studio-select--style"
              ariaLabel="画面风格"
              title="画面风格"
              value={style}
              options={STUDIO_STYLES.map(item => ({ value: item, label: styleLabel(item) }))}
              onChange={item => setStyle(item as (typeof STUDIO_STYLES)[number])}
            />
            <button className="studio-submit" type="submit" disabled={!prompt.trim() || cooldownLeft > 0} aria-describedby={limitMessage ? 'studio-limit' : undefined}>{cooldownLeft > 0 ? `${cooldownLeft}s` : '生成'}</button>
          </div>
        </div>
        {limitMessage && <p id="studio-limit" className="error" role="alert">{limitMessage}</p>}
        {formError && <p className="error" role="alert">{formError}</p>}
      </div>
    </form>
    {detail && <StudioDetail
      key={detail.id}
      item={detail}
      zoomOpen={Boolean(preview)}
      deleting={deletingId === detail.id}
      confirmingDelete={confirmDeleteId === detail.id}
      cooldownLeft={cooldownLeft}
      error={deleteError?.id === detail.id ? deleteError.message : detailError}
      hasPrev={hasPrev}
      hasNext={hasNext}
      onClose={closeDetail}
      onPrev={() => navigateDetail(-1)}
      onNext={() => navigateDetail(1)}
      onRequestDelete={requestDelete}
      onConfirmDelete={confirmDelete}
      onRegenerate={regenerate}
      onPreview={src => setPreview({ src, alt: '参考图' })}
      onReuse={reuseParams}
      onUseAsReference={item => { void useResultAsReference(item); }}
      onUseReference={reference => { void useReference(reference); }}
      onTogglePin={item => { void togglePin(item); }}
      onZoom={() => setPreview({ src: studioFileUrl(detail.id), alt: detail.prompt || '生成的图片', id: detail.id })}
    />}
    {preview && <ImageLightbox
      src={preview.src}
      alt={preview.alt}
      onClose={closePreview}
      onPrev={zoomHasPrev ? () => navigateZoom(-1) : undefined}
      onNext={zoomHasNext ? () => navigateZoom(1) : undefined}
      onImageLoaded={src => {
        const id = zoomItems.find(item => studioFileUrl(item.id) === src)?.id;
        if (id) warmAround(id, 'zoom');
      }}
    />}
  </div>;
}
