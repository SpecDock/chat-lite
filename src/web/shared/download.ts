import { useEffect, useState } from 'react';

// Same-resource cooldown: stops double-clicks from starting parallel downloads.
const RESOURCE_COOLDOWN_MS = 1500;
// Small global gap so clicking several different files in one burst stays sane.
const GLOBAL_GAP_MS = 250;
// Keep the completed toast visible briefly after the browser save dialog opens.
const DONE_VISIBLE_MS = 1000;
// Safety valve: if no dialog ever opens (browser saves automatically), do not
// leave the finished toast on screen forever.
const DIALOG_WAIT_MAX_MS = 15000;
const ERROR_VISIBLE_MS = 4500;
// Above this size we do not buffer in memory; hand straight to the browser.
const STREAM_DIRECT_LIMIT = 120 * 1024 * 1024;

export type DownloadStatus = 'downloading' | 'done' | 'error' | 'external';

export type DownloadTask = {
  id: number;
  key: string;
  name: string;
  size: number;
  loaded: number;
  speed: number;
  status: DownloadStatus;
  error?: string;
  indeterminate: boolean;
};

type Listener = (tasks: DownloadTask[]) => void;

const tasks = new Map<number, DownloadTask>();
const listeners = new Set<Listener>();
const activeKeys = new Set<string>();
const lastFinished = new Map<string, number>();
const controllers = new Map<number, AbortController>();
let seq = 0;
let lastStart = 0;

function snapshot(): DownloadTask[] {
  return Array.from(tasks.values()).sort((a, b) => a.id - b.id);
}

function publish() {
  const list = snapshot();
  listeners.forEach(listener => listener(list));
}

function patchTask(id: number, patch: Partial<DownloadTask>) {
  const current = tasks.get(id);
  if (!current) return;
  tasks.set(id, { ...current, ...patch });
  publish();
}

function removeTask(id: number) {
  if (!tasks.delete(id)) return;
  publish();
}

export function subscribeDownloads(listener: Listener) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function cancelDownload(id: number) {
  const task = tasks.get(id);
  if (!task) return;
  const controller = controllers.get(id);
  if (controller) {
    try { controller.abort(); } catch { /* ignore */ }
  }
  if (task.status === 'downloading' || task.status === 'external') {
    activeKeys.delete(task.key);
    lastFinished.set(task.key, Date.now());
  }
  removeTask(id);
}

/** True while this key has an in-flight download (shared by every entry point). */
export function useDownloadBusy(key: string | null | undefined): boolean {
  const effectiveKey = key || '';
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!effectiveKey) { setBusy(false); return; }
    const update = (list: DownloadTask[]) => {
      setBusy(list.some(item => item.key === effectiveKey && (item.status === 'downloading' || item.status === 'external')));
    };
    update(snapshot());
    return subscribeDownloads(update);
  }, [effectiveKey]);

  return busy;
}

function filenameFromDisposition(value: string | null): string {
  if (!value) return '';
  const extended = /filename\*\s*=\s*(?:utf-8''|UTF-8'')([^;]+)/i.exec(value);
  if (extended) {
    const raw = extended[1].trim().replace(/^"|"$/g, '');
    try { return decodeURIComponent(raw); } catch { return raw; }
  }
  const quoted = /filename\s*=\s*"([^"]+)"/i.exec(value);
  if (quoted) return quoted[1].trim();
  const plain = /filename\s*=\s*([^;]+)/i.exec(value);
  return plain ? plain[1].trim() : '';
}

function filenameFromUrl(url: string): string {
  try {
    const parsed = new URL(url, window.location.origin);
    const last = parsed.pathname.split('/').filter(Boolean).pop() || '';
    return decodeURIComponent(last) || 'download';
  } catch {
    return 'download';
  }
}

function nativeSaveBlob(blob: Blob, filename: string) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename || 'download';
  link.rel = 'noopener';
  link.style.display = 'none';
  document.body.appendChild(link);
  link.click();
  link.remove();
  // The browser save dialog may stay open for a while; keep the blob alive.
  window.setTimeout(() => URL.revokeObjectURL(url), 300_000);
}

function nativeNavigate(url: string) {
  const link = document.createElement('a');
  link.href = url;
  link.rel = 'noopener';
  link.style.display = 'none';
  document.body.appendChild(link);
  link.click();
  link.remove();
}

/**
 * Hand the blob to the browser and keep the finished toast on screen until the
 * native save dialog actually opens. Opening that dialog steals focus from the
 * page (window blur); we then wait DONE_VISIBLE_MS before hiding the toast.
 */
function saveAndDismissAfterDialog(id: number, trigger: () => void) {
  let settled = false;
  let fallback = 0;
  const finish = (delay: number) => {
    if (settled) return;
    settled = true;
    window.removeEventListener('blur', onBlur);
    window.clearTimeout(fallback);
    window.setTimeout(() => removeTask(id), delay);
  };
  const onBlur = () => finish(DONE_VISIBLE_MS);
  window.addEventListener('blur', onBlur);
  fallback = window.setTimeout(() => finish(0), DIALOG_WAIT_MAX_MS);
  try {
    trigger();
  } catch (error) {
    finish(0);
    throw error;
  }
}

function startExternalTask(key: string, url: string, name?: string, size?: number): boolean {
  const id = ++seq;
  tasks.set(id, {
    id, key, name: name || filenameFromUrl(url), size: size || 0, loaded: 0, speed: 0,
    status: 'external', indeterminate: true,
  });
  publish();
  nativeNavigate(url);
  lastFinished.set(key, Date.now());
  return true;
}

export type UrlDownloadOptions = {
  url: string;
  name?: string;
  size?: number;
  key?: string;
};

/**
 * Stream the response in the page so the toast can show real progress, then
 * hand the finished blob to the browser's own save flow. The toast closes 1s
 * after the save dialog is triggered.
 */
export function startUrlDownload(options: UrlDownloadOptions): boolean {
  const key = options.key || options.url;
  const now = Date.now();
  if (activeKeys.has(key)) return false;
  if (now - (lastFinished.get(key) || 0) < RESOURCE_COOLDOWN_MS) return false;
  if (now - lastStart < GLOBAL_GAP_MS) return false;
  lastStart = now;

  if (options.size && options.size > STREAM_DIRECT_LIMIT) {
    activeKeys.add(key);
    return startExternalTask(key, options.url, options.name, options.size);
  }

  activeKeys.add(key);
  const id = ++seq;
  const controller = new AbortController();
  controllers.set(id, controller);
  tasks.set(id, {
    id, key,
    name: options.name || filenameFromUrl(options.url),
    size: options.size || 0,
    loaded: 0, speed: 0, status: 'downloading', indeterminate: true,
  });
  publish();
  void runStreamDownload(id, key, options, controller);
  return true;
}

async function runStreamDownload(id: number, key: string, options: UrlDownloadOptions, controller: AbortController) {
  const release = () => {
    activeKeys.delete(key);
    lastFinished.set(key, Date.now());
  };
  try {
    const response = await fetch(options.url, {
      credentials: 'include',
      cache: 'no-store',
      signal: controller.signal,
    });
    if (!response.ok) {
      const message = response.status === 401 || response.status === 403
        ? '登录已过期，请重新登录后重试'
        : `下载失败（${response.status}）`;
      throw new Error(message);
    }
    const headerName = filenameFromDisposition(response.headers.get('Content-Disposition'));
    const resolvedName = headerName || options.name || filenameFromUrl(options.url);
    const total = Number(response.headers.get('Content-Length')) || options.size || 0;

    if (total > STREAM_DIRECT_LIMIT) {
      try { await response.body?.cancel(); } catch { /* ignore */ }
      controllers.delete(id);
      patchTask(id, {
        key, name: resolvedName, size: total, loaded: 0, speed: 0,
        status: 'external', indeterminate: true,
      });
      nativeNavigate(options.url);
      release();
      return;
    }

    const mime = response.headers.get('Content-Type') || 'application/octet-stream';
    patchTask(id, {
      name: resolvedName,
      size: total,
      indeterminate: total <= 0,
    });

    const chunks: BlobPart[] = [];
    let loaded = 0;
    let speed = 0;
    let lastTick = performance.now();
    let lastBytes = 0;

    if (response.body && typeof response.body.getReader === 'function') {
      const reader = response.body.getReader();
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (!value || !value.byteLength) continue;
        chunks.push(value as unknown as BlobPart);
        loaded += value.byteLength;
        const nowTick = performance.now();
        if (nowTick - lastTick >= 100) {
          const elapsed = Math.max((nowTick - lastTick) / 1000, 0.001);
          const instant = (loaded - lastBytes) / elapsed;
          speed = speed ? speed * 0.6 + instant * 0.4 : instant;
          lastTick = nowTick;
          lastBytes = loaded;
          patchTask(id, {
            loaded,
            size: total || loaded,
            speed,
            indeterminate: false,
          });
        }
      }
    } else {
      const buffer = await response.arrayBuffer();
      chunks.push(buffer);
      loaded = buffer.byteLength;
    }

    const blob = new Blob(chunks, { type: mime });
    const finalSize = blob.size || loaded || total;
    patchTask(id, {
      name: resolvedName,
      loaded: finalSize,
      size: finalSize,
      speed: 0,
      status: 'done',
      indeterminate: false,
    });
    controllers.delete(id);
    release();
    // Open the browser save dialog; the toast stays visible while the browser
    // prepares it and only closes 1s after the dialog takes focus.
    saveAndDismissAfterDialog(id, () => nativeSaveBlob(blob, resolvedName));
  } catch (error) {
    controllers.delete(id);
    release();
    if (error instanceof DOMException && error.name === 'AbortError') {
      removeTask(id);
      return;
    }
    const message = error instanceof Error && error.message ? error.message : '下载失败，请重试';
    patchTask(id, {
      status: 'error',
      error: message,
      speed: 0,
      indeterminate: false,
      loaded: 0,
    });
    window.setTimeout(() => removeTask(id), ERROR_VISIBLE_MS);
  }
}

/** Local Blob download (e.g. code blocks): no network, bar fills immediately. */
export function startBlobDownload(content: BlobPart, name: string, mime = 'text/plain;charset=utf-8'): boolean {
  const key = `blob:${name}`;
  if (activeKeys.has(key)) return false;
  const now = Date.now();
  if (now - (lastFinished.get(key) || 0) < RESOURCE_COOLDOWN_MS) return false;
  if (now - lastStart < GLOBAL_GAP_MS) return false;
  lastStart = now;
  activeKeys.add(key);

  const blob = content instanceof Blob ? content : new Blob([content], { type: mime });
  const id = ++seq;
  tasks.set(id, {
    id, key, name, size: blob.size, loaded: 0, speed: 0,
    status: 'downloading', indeterminate: false,
  });
  publish();
  patchTask(id, { loaded: blob.size, size: blob.size, status: 'done', indeterminate: false });
  activeKeys.delete(key);
  lastFinished.set(key, now);
  saveAndDismissAfterDialog(id, () => nativeSaveBlob(blob, name));
  return true;
}

export function formatDownloadSize(size?: number): string {
  if (size === undefined || !Number.isFinite(size) || size <= 0) return '';
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  if (size < 1024 * 1024 * 1024) return `${(size / 1024 / 1024).toFixed(1)} MB`;
  return `${(size / 1024 / 1024 / 1024).toFixed(2)} GB`;
}
