import { useEffect, useState } from 'react';

// Per-resource cooldown prevents double-clicks and repeated downloads of the same file.
const RESOURCE_COOLDOWN_MS = 1800;
// Global gap avoids bursts when clicking several different files in quick succession.
const GLOBAL_GAP_MS = 350;
const TOAST_TTL_MS = 5200;

const lastByKey = new Map<string, number>();
let lastGlobal = 0;

export type DownloadNotice = {
  id: number;
  name: string;
  size?: number;
  kind: 'url' | 'blob';
};

type NoticeListener = (notice: DownloadNotice) => void;
const listeners = new Set<NoticeListener>();
let noticeSeq = 0;

export function subscribeDownloadNotices(listener: NoticeListener) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

function emitNotice(notice: Omit<DownloadNotice, 'id'>) {
  const item: DownloadNotice = { ...notice, id: ++noticeSeq };
  listeners.forEach(listener => listener(item));
}

export function claimDownload(key: string): boolean {
  const now = Date.now();
  if (now - (lastByKey.get(key) || 0) < RESOURCE_COOLDOWN_MS) return false;
  if (now - lastGlobal < GLOBAL_GAP_MS) return false;
  lastByKey.set(key, now);
  lastGlobal = now;
  // Bound the map so long sessions do not accumulate unbounded keys.
  if (lastByKey.size > 200) {
    const cutoff = now - RESOURCE_COOLDOWN_MS;
    for (const [entry, time] of lastByKey) if (time < cutoff) lastByKey.delete(entry);
  }
  return true;
}

export function useDownloadLock(key: string | null | undefined): [boolean, () => boolean] {
  const effectiveKey = key || '';
  const [locked, setLocked] = useState(false);

  useEffect(() => {
    if (!locked || !effectiveKey) return;
    const until = (lastByKey.get(effectiveKey) || 0) + RESOURCE_COOLDOWN_MS;
    const timer = window.setTimeout(() => setLocked(false), Math.max(0, until - Date.now()));
    return () => window.clearTimeout(timer);
  }, [locked, effectiveKey]);

  const claim = () => {
    if (!effectiveKey || !claimDownload(effectiveKey)) return false;
    setLocked(true);
    return true;
  };
  return [locked, claim];
}

function nativeClick(href: string, filename?: string) {
  const link = document.createElement('a');
  link.href = href;
  // Empty download attribute forces a native download (never navigates away on an
  // error response) while leaving Content-Disposition in charge of the filename.
  // Blob/data URLs need an explicit filename.
  link.download = href.startsWith('blob:') || href.startsWith('data:') ? (filename || 'download') : '';
  link.rel = 'noopener';
  link.style.display = 'none';
  document.body.appendChild(link);
  link.click();
  link.remove();
}

export type FireDownloadOptions = {
  url: string;
  name?: string;
  size?: number;
  key?: string;
  claimed?: boolean;
};

/**
 * Claim a download and announce it to the in-app toaster.
 * Returns false when the click falls inside the anti-double-click window.
 * HTTP downloads must then let the browser follow the anchor natively, so the
 * response's Content-Disposition: attachment drives the real browser download
 * shelf / bubble with genuine progress.
 */
export function markDownload(options: FireDownloadOptions): boolean {
  const key = options.key || options.url;
  if (!options.claimed && !claimDownload(key)) return false;
  emitNotice({
    name: options.name || '文件',
    size: options.size,
    kind: options.url.startsWith('blob:') || options.url.startsWith('data:') ? 'blob' : 'url',
  });
  return true;
}

export function fireBlobDownload(content: BlobPart, name: string, mime = 'text/plain;charset=utf-8', claimed = false): boolean {
  const key = `blob:${name}`;
  if (!claimed && !claimDownload(key)) return false;
  const blob = content instanceof Blob ? content : new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  nativeClick(url, name);
  window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
  emitNotice({ name, size: blob.size, kind: 'blob' });
  return true;
}

export function formatDownloadSize(size?: number): string {
  if (size === undefined || !Number.isFinite(size) || size <= 0) return '';
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  if (size < 1024 * 1024 * 1024) return `${(size / 1024 / 1024).toFixed(1)} MB`;
  return `${(size / 1024 / 1024 / 1024).toFixed(2)} GB`;
}

export { TOAST_TTL_MS };
