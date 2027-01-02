import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronLeft, ChevronRight, Copy, Download, Loader2, X } from 'lucide-react';
import DownloadLink from '../../shared/DownloadLink';
import { gsap } from 'gsap';
import { useGSAP } from '@gsap/react';
import './image-lightbox.css';

gsap.registerPlugin(useGSAP);

type Props = { src: string; alt?: string; onClose: () => void; onPrev?: () => void; onNext?: () => void; onImageLoaded?: (src: string) => void };
type Size = { width: number; height: number };
type Point = { x: number; y: number };

const MIN_SCALE = 0.5;
const MAX_SCALE = 4;
// Keep the loading indicator on screen long enough to read as a transition,
// even when the image comes straight from the memory cache (preloaded peers).
const MIN_SPINNER_MS = 300;

function clampScale(value: number) {
  return Math.min(MAX_SCALE, Math.max(MIN_SCALE, value));
}

function fittedSize(image: Size, viewport: Size): Size {
  const margin = Math.min(viewport.width, viewport.height) * 0.06;
  const availableWidth = Math.max(1, viewport.width - margin * 2);
  const availableHeight = Math.max(1, viewport.height - margin * 2);
  const fit = Math.min(availableWidth / image.width, availableHeight / image.height);
  return { width: image.width * fit, height: image.height * fit };
}

export default function ImageLightbox({ src, alt = '图片预览', onClose, onPrev, onNext, onImageLoaded }: Props) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const actionsRef = useRef<HTMLDivElement | null>(null);
  const viewportRef = useRef<HTMLDivElement | null>(null);
  const pointers = useRef(new Map<number, Point>());
  const drag = useRef<{ x: number; y: number; panX: number; panY: number } | null>(null);
  const pinch = useRef<{ distance: number; scale: number } | null>(null);
  const moved = useRef(false);
  const backdropDown = useRef(false);
  const navRef = useRef<{ onPrev?: () => void; onNext?: () => void }>({});
  navRef.current = { onPrev, onNext };
  const [natural, setNatural] = useState<Size>();
  const [base, setBase] = useState<Size>();
  const [scale, setScale] = useState(1);
  const [pan, setPan] = useState<Point>({ x: 0, y: 0 });
  const [copied, setCopied] = useState(false);
  const [loaded, setLoaded] = useState(false);
  const [spinnerMinDone, setSpinnerMinDone] = useState(false);
  const [broken, setBroken] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const spinnerTimer = useRef<number | null>(null);

  const measure = () => {
    const viewport = viewportRef.current;
    if (!viewport || !natural) return;
    const rect = viewport.getBoundingClientRect();
    setBase(fittedSize(natural, { width: rect.width, height: rect.height }));
  };

  // Switching to another image resets zoom/pan and shows the loading state
  // until the new source actually decodes. Layout effect so the reset happens
  // before the browser can fire a cached image's load event.
  useLayoutEffect(() => {
    setLoaded(false);
    setSpinnerMinDone(false);
    setBroken(false);
    setNatural(undefined);
    setBase(undefined);
    setScale(1);
    setPan({ x: 0, y: 0 });
    setCopied(false);
    if (spinnerTimer.current !== null) window.clearTimeout(spinnerTimer.current);
    spinnerTimer.current = window.setTimeout(() => {
      spinnerTimer.current = null;
      setSpinnerMinDone(true);
    }, MIN_SPINNER_MS);
    return () => {
      if (spinnerTimer.current !== null) {
        window.clearTimeout(spinnerTimer.current);
        spinnerTimer.current = null;
      }
    };
  }, [src, attempt]);

  const showSpinner = !broken && (!loaded || !spinnerMinDone);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        // 灯箱位于弹窗之上时，Esc 只关闭灯箱，不连带关闭下层弹窗。
        event.stopPropagation();
        onClose();
      }
      if (event.key === 'ArrowLeft' && navRef.current.onPrev) {
        event.preventDefault();
        event.stopPropagation();
        navRef.current.onPrev();
        return;
      }
      if (event.key === 'ArrowRight' && navRef.current.onNext) {
        event.preventDefault();
        event.stopPropagation();
        navRef.current.onNext();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = 'hidden';
    return () => {
      document.removeEventListener('keydown', onKeyDown, true);
      document.body.style.overflow = previousOverflow;
    };
  }, [onClose]);

  useEffect(() => {
    measure();
    window.addEventListener('resize', measure);
    return () => window.removeEventListener('resize', measure);
  }, [natural]);

  useEffect(() => {
    const viewport = viewportRef.current;
    if (!viewport) return;
    const onWheel = (event: WheelEvent) => {
      if (!event.ctrlKey) return;
      event.preventDefault();
      const factor = event.deltaY > 0 ? 0.9 : 1.1;
      setScale(value => clampScale(value * factor));
    };
    viewport.addEventListener('wheel', onWheel, { passive: false });
    return () => viewport.removeEventListener('wheel', onWheel);
  }, []);

  useGSAP(() => {
    if (!actionsRef.current || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    gsap.fromTo(actionsRef.current,
      { opacity: 0.6 },
      { opacity: 1, duration: 0.18, ease: 'power2.out', clearProps: 'opacity' });
  }, { scope: rootRef });

  const copyImage = async () => {
    try {
      const response = await fetch(src);
      const blob = await response.blob();
      const type = blob.type.startsWith('image/') ? blob.type : 'image/png';
      await navigator.clipboard.write([new ClipboardItem({ [type]: blob })]);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1400);
    } catch {
      setCopied(false);
    }
  };

  const pointerPoint = (event: React.PointerEvent): Point => ({ x: event.clientX, y: event.clientY });

  // Buttons inside the lightbox control their own clicks; root-level drag and
  // backdrop-close handlers must never see their pointer events.
  const stopControlPointer = (event: React.PointerEvent) => event.stopPropagation();

  const onPointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    const target = event.target as HTMLElement;
    // Toolbar and prev/next arrows must keep their own click handling; they
    // must never start a backdrop drag or capture the pointer.
    if (target.closest('.image-lightbox__actions, .image-lightbox__nav')) {
      backdropDown.current = false;
      return;
    }
    // Only a press that starts on the backdrop itself can close the lightbox.
    backdropDown.current = target === event.currentTarget;
    pointers.current.set(event.pointerId, pointerPoint(event));
    event.currentTarget.setPointerCapture(event.pointerId);
    moved.current = false;
    if (pointers.current.size === 1 && event.button === 0) {
      drag.current = { x: event.clientX, y: event.clientY, panX: pan.x, panY: pan.y };
      pinch.current = null;
    }
    if (pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      pinch.current = { distance: Math.hypot(a.x - b.x, a.y - b.y), scale };
      drag.current = null;
    }
  };

  const onPointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    if (!pointers.current.has(event.pointerId)) return;
    pointers.current.set(event.pointerId, pointerPoint(event));
    if (pointers.current.size >= 2 && pinch.current) {
      const [a, b] = [...pointers.current.values()];
      const distance = Math.hypot(a.x - b.x, a.y - b.y);
      if (pinch.current.distance > 0) setScale(clampScale(pinch.current.scale * (distance / pinch.current.distance)));
      moved.current = true;
      return;
    }
    if (!drag.current) return;
    const dx = event.clientX - drag.current.x;
    const dy = event.clientY - drag.current.y;
    if (Math.hypot(dx, dy) > 4) moved.current = true;
    setPan({ x: drag.current.panX + dx, y: drag.current.panY + dy });
  };

  const endPointer = (event: React.PointerEvent<HTMLDivElement>) => {
    const wasDrag = moved.current;
    const wasBackdrop = backdropDown.current;
    backdropDown.current = false;
    pointers.current.delete(event.pointerId);
    if (pointers.current.size < 2) pinch.current = null;
    if (pointers.current.size === 1) {
      const [point] = [...pointers.current.values()];
      drag.current = { x: point.x, y: point.y, panX: pan.x, panY: pan.y };
    } else {
      drag.current = null;
    }
    if (!wasDrag && wasBackdrop) onClose();
  };

  return createPortal(
    <div
      ref={rootRef}
      className="image-lightbox"
      role="presentation"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endPointer}
      onPointerCancel={endPointer}
    >
      <div
        className="image-lightbox__actions"
        ref={actionsRef}
        onPointerDown={stopControlPointer}
        onPointerUp={stopControlPointer}
        onPointerCancel={stopControlPointer}
      >
        <button type="button" className="icon-button" data-copied={copied || undefined} onClick={copyImage} aria-label={copied ? '已复制' : '复制图片'} title={copied ? '已复制' : '复制'}>{copied ? <Check size={18} /> : <Copy size={18} />}</button>
        <DownloadLink className="icon-button" href={`${src}${src.includes('?') ? '&' : '?'}download=1`} name={alt || '图片'} aria-label="下载图片" title="下载"><Download size={18} /></DownloadLink>
        <button type="button" className="icon-button" onClick={onClose} aria-label="关闭预览" title="关闭"><X size={19} /></button>
      </div>
      {onPrev && <button
        type="button"
        className="image-lightbox__nav image-lightbox__nav--prev"
        onPointerDown={stopControlPointer}
        onPointerUp={stopControlPointer}
        onPointerCancel={stopControlPointer}
        onClick={event => { event.stopPropagation(); onPrev(); }}
        aria-label="上一张"
        title="上一张（←）"
      ><ChevronLeft size={22} /></button>}
      {onNext && <button
        type="button"
        className="image-lightbox__nav image-lightbox__nav--next"
        onPointerDown={stopControlPointer}
        onPointerUp={stopControlPointer}
        onPointerCancel={stopControlPointer}
        onClick={event => { event.stopPropagation(); onNext(); }}
        aria-label="下一张"
        title="下一张（→）"
      ><ChevronRight size={22} /></button>}
      <div ref={viewportRef} className="image-lightbox__viewport">
        <img
          key={`${src}:${attempt}`}
          className={`image-lightbox__stage${loaded && !broken ? '' : ' is-loading'}`}
          src={src}
          alt={alt}
          draggable={false}
          onLoad={event => {
            setNatural({ width: event.currentTarget.naturalWidth, height: event.currentTarget.naturalHeight });
            setLoaded(true);
            setBroken(false);
            onImageLoaded?.(src);
          }}
          onError={() => { setLoaded(false); setBroken(true); }}
          style={base ? { width: base.width, height: base.height, transform: `translate(${pan.x}px, ${pan.y}px) scale(${scale})` } : undefined}
        />
        <div
          className={`image-lightbox__status${showSpinner ? ' is-visible' : ''}`}
          role="status"
          aria-live="polite"
          aria-hidden={!showSpinner}
        >
          <Loader2 size={28} className="image-lightbox__spinner" aria-hidden="true" />
          <span>正在加载图片…</span>
        </div>
        {broken && <div className="image-lightbox__status image-lightbox__status--error" role="alert">
          <span>图片加载失败</span>
          <button type="button" className="image-lightbox__retry" onClick={() => setAttempt(value => value + 1)}>重试</button>
        </div>}
      </div>
    </div>,
    document.body
  );
}
