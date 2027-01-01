import { useCallback, useEffect, useRef, useState, type CSSProperties, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import {
  Check, Copy, Download, FileJson, History, Loader2, MoreHorizontal, Pencil, Plus, Sparkles, Trash2, Undo2, Upload, X,
} from 'lucide-react';
import { api } from '../../shared/api/client';
import type { ThemeDTO, ThemePayload, ThemeVersionDTO } from '../../shared/types';
import { startBlobDownload } from '../../shared/download';
import { THEME_TOKEN_KEYS, applyThemeToDocument } from './themeRuntime';
import './themes.css';

type ThemeTab = 'mine' | 'market';
type ThemeMenuState = { theme: ThemeDTO; left: number; top: number } | null;

function kebab(key: string) {
  return key.replace(/[A-Z]/g, char => '-' + char.toLowerCase());
}

function themeVars(tokens: Record<string, string>): CSSProperties {
  const style: Record<string, string> = {};
  for (const key of THEME_TOKEN_KEYS) {
    const value = tokens[key];
    if (typeof value === 'string' && value) style['--t-' + kebab(key)] = value;
  }
  return style as CSSProperties;
}

export function themeExportJSON(theme: Pick<ThemeDTO, 'name' | 'scheme' | 'tokens'>) {
  const tokens: Record<string, string> = {};
  for (const key of THEME_TOKEN_KEYS) {
    if (theme.tokens[key]) tokens[key] = theme.tokens[key];
  }
  return { version: 1, name: theme.name, scheme: theme.scheme, tokens };
}

async function copyString(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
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
}

function ThemePreviewMock({ theme }: { theme: ThemeDTO }) {
  return <div className="theme-preview" style={themeVars(theme.tokens)} aria-hidden="true">
    <div className="theme-preview__chrome">
      <i className="theme-preview__dot" />
      <i className="theme-preview__pill" />
      <i className="theme-preview__dot" />
    </div>
    <div className="theme-preview__body">
      <div className="theme-preview__side">
        <i className="theme-preview__line theme-preview__line--strong" />
        <i className="theme-preview__line" />
        <i className="theme-preview__line theme-preview__line--short" />
      </div>
      <div className="theme-preview__main">
        <div className="theme-preview__tiles"><i /><i /></div>
        <i className="theme-preview__line theme-preview__line--wide" />
        <i className="theme-preview__button" />
      </div>
    </div>
  </div>;
}

function SourceTag({ theme }: { theme: ThemeDTO }) {
  if (theme.builtin) return <span className="theme-tag">内置</span>;
  if (theme.owned) return <span className="theme-tag">我的</span>;
  return <span className="theme-tag theme-tag--market">主题市场</span>;
}

function ThemeImportDialog({ onClose, onImported }: { onClose: () => void; onImported: (payload: ThemePayload) => void }) {
  const [text, setText] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const areaRef = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    window.requestAnimationFrame(() => areaRef.current?.focus());
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const chooseFile = async (file: File | null) => {
    if (!file) return;
    if (file.size > 512 * 1024) { setError('JSON 文件不能超过 512KB'); return; }
    try {
      const content = await file.text();
      setText(content);
      setError('');
    } catch {
      setError('读取文件失败，请重试');
    }
  };

  const submit = async (event?: FormEvent) => {
    event?.preventDefault();
    if (busy) return;
    const raw = text.trim();
    if (!raw) return setError('请粘贴主题 JSON 或选择一个 .json 文件');
    let parsed: unknown;
    try {
      parsed = JSON.parse(raw);
    } catch {
      return setError('JSON 格式不正确，请检查后再试');
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return setError('主题 JSON 必须是一个对象');
    const obj = parsed as Record<string, unknown>;
    if (obj.theme && typeof obj.theme === 'object') {
      Object.assign(obj, obj.theme as Record<string, unknown>);
    }
    const name = typeof obj.name === 'string' ? obj.name.trim() : '';
    const scheme = obj.scheme === 'dark' ? 'dark' : obj.scheme === 'light' ? 'light' : '';
    const tokensRaw = obj.tokens && typeof obj.tokens === 'object' && !Array.isArray(obj.tokens) ? obj.tokens as Record<string, unknown> : null;
    if (!name) return setError('主题 JSON 缺少 name');
    if (!scheme) return setError('主题 JSON 的 scheme 必须是 light 或 dark');
    if (!tokensRaw) return setError('主题 JSON 缺少 tokens 对象');
    const tokens: Record<string, string> = {};
    for (const [key, value] of Object.entries(tokensRaw)) {
      if (typeof value !== 'string') return setError(`token ${key} 的值必须是字符串`);
      tokens[key] = value;
    }
    setBusy(true);
    setError('');
    try {
      await api.importTheme({ version: typeof obj.version === 'number' ? obj.version : 1, name, scheme, tokens });
      const payload = await api.themes();
      applyThemeToDocument(payload.activeTheme);
      onImported(payload);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '导入失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="theme-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <form className="theme-modal theme-modal--import" role="dialog" aria-modal="true" aria-labelledby="theme-import-title" onSubmit={submit} onPointerDown={event => event.stopPropagation()}>
        <header className="theme-modal__head">
          <h2 id="theme-import-title">导入主题</h2>
          <button type="button" className="theme-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="theme-modal__body">
          <p className="theme-import-hint">粘贴主题 JSON，或选择一个 .json 文件。</p>
          <textarea
            ref={areaRef}
            className="theme-import-area"
            rows={9}
            spellCheck={false}
            value={text}
            onChange={event => { setText(event.target.value); setError(''); }}
            placeholder={'{"version": 1, "name": "...", "scheme": "light",\n "tokens": {...}}'}
            aria-label="主题 JSON"
          />
          <input
            ref={fileRef}
            type="file"
            accept=".json,application/json"
            className="theme-visually-hidden"
            onChange={event => { void chooseFile(event.target.files?.[0] || null); event.currentTarget.value = ''; }}
          />
          {error && <p className="theme-form-error" role="alert">{error}</p>}
        </div>
        <footer className="theme-modal__foot theme-modal__foot--split">
          <button type="button" className="theme-btn" onClick={() => fileRef.current?.click()} disabled={busy}><Upload size={14} aria-hidden="true" />选择文件</button>
          <div className="theme-modal__foot-right">
            <button type="button" className="theme-btn" onClick={onClose} disabled={busy}>取消</button>
            <button type="submit" className="theme-btn theme-btn--primary" disabled={busy || !text.trim()}>
              {busy ? <Loader2 size={14} className="theme-spin" aria-hidden="true" /> : null}
              导入
            </button>
          </div>
        </footer>
      </form>
    </div>,
    document.body,
  );
}

function ThemeRenameDialog({ theme, onClose, onDone }: { theme: ThemeDTO; onClose: () => void; onDone: (payload: ThemePayload) => void }) {
  const [name, setName] = useState(theme.name);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    window.requestAnimationFrame(() => { inputRef.current?.focus(); inputRef.current?.select(); });
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const trimmed = name.trim();
    if (!trimmed) return setError('请填写主题名称');
    if (trimmed.length > 40) return setError('主题名称不能超过 40 个字符');
    setBusy(true);
    setError('');
    try {
      await api.updateTheme(theme.id, { name: trimmed });
      const payload = await api.themes();
      onDone(payload);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '重命名失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="theme-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <form className="theme-modal theme-modal--small" role="dialog" aria-modal="true" aria-labelledby="theme-rename-title" onSubmit={submit} onPointerDown={event => event.stopPropagation()}>
        <header className="theme-modal__head">
          <h2 id="theme-rename-title">重命名主题</h2>
          <button type="button" className="theme-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="theme-modal__body">
          <label className="theme-field">
            <span>主题名称</span>
            <input ref={inputRef} type="text" maxLength={40} value={name} onChange={event => { setName(event.target.value); setError(''); }} />
          </label>
          {error && <p className="theme-form-error" role="alert">{error}</p>}
        </div>
        <footer className="theme-modal__foot">
          <button type="button" className="theme-btn" onClick={onClose} disabled={busy}>取消</button>
          <button type="submit" className="theme-btn theme-btn--primary" disabled={busy || !name.trim()}>{busy ? '保存中' : '保存'}</button>
        </footer>
      </form>
    </div>,
    document.body,
  );
}

function ThemePublishDialog({ candidates, onClose, onDone }: { candidates: ThemeDTO[]; onClose: () => void; onDone: (payload: ThemePayload) => void }) {
  const [selectedId, setSelectedId] = useState(candidates[0]?.id || '');
  const [authorName, setAuthorName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    if (!selectedId) return setError('请选择要发布的主题');
    if (authorName.trim().length > 40) return setError('贡献者名称不能超过 40 个字符');
    setBusy(true);
    setError('');
    try {
      await api.publishTheme(selectedId, authorName.trim());
      const payload = await api.themes();
      onDone(payload);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '发布失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="theme-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <form className="theme-modal theme-modal--small" role="dialog" aria-modal="true" aria-labelledby="theme-publish-title" onSubmit={submit} onPointerDown={event => event.stopPropagation()}>
        <header className="theme-modal__head">
          <h2 id="theme-publish-title">发布主题到市场</h2>
          <button type="button" className="theme-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="theme-modal__body">
          <div className="theme-field">
            <span>选择要发布的主题</span>
            {candidates.length === 0 ? <p className="theme-publish-empty">你还没有未发布的自建主题，请先通过“导入 JSON”或“用 AI 新建”创建主题。</p> : <div className="theme-publish-list" role="radiogroup" aria-label="选择要发布的主题">
              {candidates.map(theme => <button
                key={theme.id}
                type="button"
                role="radio"
                aria-checked={selectedId === theme.id}
                className={`theme-publish-item${selectedId === theme.id ? ' is-selected' : ''}`}
                onClick={() => { setSelectedId(theme.id); setError(''); }}
              >
                <span className="theme-publish-radio" aria-hidden="true">{selectedId === theme.id ? <Check size={12} /> : null}</span>
                <span className="theme-publish-preview" style={themeVars(theme.tokens)} aria-hidden="true"><i /><i /><i /></span>
                <span className="theme-publish-text">
                  <strong>{theme.name}</strong>
                  <small>{theme.scheme === 'dark' ? '深色' : '浅色'}</small>
                </span>
              </button>)}
            </div>}
          </div>
          <label className="theme-field">
            <span>贡献者名称（可选）</span>
            <input type="text" maxLength={40} value={authorName} placeholder="匿名" onChange={event => { setAuthorName(event.target.value); setError(''); }} />
          </label>
          {error && <p className="theme-form-error" role="alert">{error}</p>}
        </div>
        <footer className="theme-modal__foot">
          <button type="button" className="theme-btn" onClick={onClose} disabled={busy}>取消</button>
          <button type="submit" className="theme-btn theme-btn--primary" disabled={busy || candidates.length === 0}>
            {busy ? <Loader2 size={14} className="theme-spin" aria-hidden="true" /> : <Upload size={14} aria-hidden="true" />}
            发布
          </button>
        </footer>
      </form>
    </div>,
    document.body,
  );
}

function ThemeDetailDialog({ initial, onClose, onChanged }: {
  initial: ThemeDTO;
  onClose: () => void;
  onChanged: (payload: ThemePayload | null, message?: string) => void;
}) {
  const [theme, setTheme] = useState<ThemeDTO>(initial);
  const [versions, setVersions] = useState<ThemeVersionDTO[]>(initial.versions || []);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const titleId = 'theme-detail-title';

  const load = useCallback(async (version?: number) => {
    setLoading(true);
    try {
      const result = await api.themeDetail(initial.id, version);
      setTheme(result.theme);
      setVersions(result.versions || result.theme.versions || []);
      setError('');
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '主题版本读取失败');
    } finally {
      setLoading(false);
    }
  }, [initial.id]);

  useEffect(() => { void load(undefined); }, [load]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const viewedVersion = theme.viewedVersion || theme.version || 1;
  const installedVersion = theme.installedVersion || 0;
  const isCurrent = Boolean(theme.active && (installedVersion || viewedVersion) === viewedVersion);
  const applyVersion = async () => {
    if (busy || isCurrent) return;
    setBusy(true);
    setError('');
    try {
      await api.applyTheme(initial.id, viewedVersion);
      const payload = await api.themes();
      onChanged(payload, `已使用「${initial.name}」v${viewedVersion}`);
      await load(viewedVersion);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '应用版本失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="theme-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <div className="theme-modal theme-modal--detail" role="dialog" aria-modal="true" aria-labelledby={titleId} onPointerDown={event => event.stopPropagation()}>
        <header className="theme-modal__head">
          <h2 id={titleId}>主题版本 · {theme.name}</h2>
          <button type="button" className="theme-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="theme-modal__body theme-detail">
          <ThemePreviewMock theme={theme} />
          <div className="theme-detail__tags">
            <span className={`theme-tag theme-tag--${theme.scheme}`}>{theme.scheme === 'dark' ? '深色' : '浅色'}</span>
            <span className="theme-tag">v{viewedVersion}{viewedVersion === (theme.version || 1) ? ' · 最新' : ''}</span>
            {isCurrent && <span className="theme-tag theme-tag--active">使用中</span>}
            {installedVersion > 0 && installedVersion !== viewedVersion && <span className="theme-tag">当前选用 v{installedVersion}</span>}
          </div>
          {versions.length > 0 && <div className="theme-version-list" role="listbox" aria-label="主题版本">
            {versions.map(item => <button
              key={item.version}
              type="button"
              role="option"
              aria-selected={viewedVersion === item.version}
              className={`theme-version-pill${viewedVersion === item.version ? ' is-active' : ''}`}
              disabled={loading || busy}
              onClick={() => { if (viewedVersion !== item.version) void load(item.version); }}
            >
              v{item.version}{item.current ? ' · 最新' : ''}{installedVersion === item.version ? ' · 选用中' : ''}{!item.public ? ' · 草稿' : ''}
            </button>)}
          </div>}
          <p className="theme-detail__hint">每次编辑会自动生成新版本并由服务端递增版本号；已发布主题的新版本会自动公开，但不会改变其他用户已选用的版本。</p>
          {error && <p className="theme-form-error" role="alert">{error}</p>}
        </div>
        <footer className="theme-modal__foot">
          <button type="button" className="theme-btn" onClick={onClose} disabled={busy}>关闭</button>
          <button type="button" className="theme-btn theme-btn--primary" disabled={busy || loading || isCurrent} onClick={() => { void applyVersion(); }}>
            {busy ? <Loader2 size={14} className="theme-spin" aria-hidden="true" /> : null}
            {isCurrent ? '正在使用' : theme.applied ? `切换使用 v${viewedVersion}` : `安装 v${viewedVersion}`}
          </button>
        </footer>
      </div>
    </div>,
    document.body,
  );
}

function ThemeDeleteDialog({ theme, onClose, onDone }: { theme: ThemeDTO; onClose: () => void; onDone: (payload: ThemePayload) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const confirm = async () => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await api.deleteTheme(theme.id);
      const payload = await api.themes();
      onDone(payload);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '删除失败');
      setBusy(false);
    }
  };

  return createPortal(
    <div className="theme-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <div className="theme-modal theme-modal--small" role="alertdialog" aria-modal="true" aria-labelledby="theme-delete-title" onPointerDown={event => event.stopPropagation()}>
        <header className="theme-modal__head">
          <h2 id="theme-delete-title">删除主题</h2>
          <button type="button" className="theme-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="theme-modal__body">
          <p className="theme-delete-text">确定删除主题“{theme.name}”吗？删除后会从「我的主题」和主题市场移除，若当前正在使用会切回默认主题。</p>
          {error && <p className="theme-form-error" role="alert">{error}</p>}
        </div>
        <footer className="theme-modal__foot">
          <button type="button" className="theme-btn" onClick={onClose} disabled={busy}>取消</button>
          <button type="button" className="theme-btn theme-btn--danger" onClick={() => { void confirm(); }} disabled={busy}>{busy ? '删除中' : '删除'}</button>
        </footer>
      </div>
    </div>,
    document.body,
  );
}

export default function ThemesPanel({ isAdmin = false }: { isAdmin?: boolean }) {
  const [tab, setTab] = useState<ThemeTab>('mine');
  const [data, setData] = useState<ThemePayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);
  const [menu, setMenu] = useState<ThemeMenuState>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [renameTheme, setRenameTheme] = useState<ThemeDTO | null>(null);
  const [publishOpen, setPublishOpen] = useState(false);
  const [deleteTheme, setDeleteTheme] = useState<ThemeDTO | null>(null);
  const [detailTheme, setDetailTheme] = useState<ThemeDTO | null>(null);
  const noticeTimer = useRef<number | null>(null);
  const menuRef = useRef<HTMLDivElement>(null);

  const refresh = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const payload = await api.themes();
      setData(payload);
      if (payload.activeTheme) applyThemeToDocument(payload.activeTheme);
      setError('');
      return payload;
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '主题读取失败');
      return null;
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => {
    if (!notice) return;
    if (noticeTimer.current !== null) window.clearTimeout(noticeTimer.current);
    noticeTimer.current = window.setTimeout(() => setNotice(''), 2400);
  }, [notice]);

  useEffect(() => {
    if (!menu) return;
    const close = (event: Event) => {
      if (event.target instanceof Node && menuRef.current?.contains(event.target)) return;
      setMenu(null);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      event.stopPropagation();
      setMenu(null);
    };
    const onResize = () => setMenu(null);
    document.addEventListener('pointerdown', close, true);
    document.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('resize', onResize);
    return () => {
      document.removeEventListener('pointerdown', close, true);
      document.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('resize', onResize);
    };
  }, [menu]);

  const acceptPayload = (payload: ThemePayload | null, message?: string) => {
    if (!payload) return;
    setData(payload);
    if (payload.activeTheme) applyThemeToDocument(payload.activeTheme);
    if (message) setNotice(message);
  };

  const run = async (id: string, action: () => Promise<unknown>, message?: string) => {
    if (busyId) return;
    setBusyId(id);
    setError('');
    try {
      await action();
      const payload = await refresh(true);
      if (message) setNotice(message);
      return payload;
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '操作失败');
      return null;
    } finally {
      setBusyId(null);
    }
  };

  const apply = (theme: ThemeDTO) => run(theme.id, () => api.applyTheme(theme.id), `已应用主题「${theme.name}」`);
  const install = (theme: ThemeDTO) => run(theme.id, () => api.applyTheme(theme.id), `已安装主题「${theme.name}」`);
  const adminUnpublish = (theme: ThemeDTO) => run(theme.id, () => api.adminUnpublishTheme(theme.id), `已从主题市场下架「${theme.name}」`);

  const removeApplied = async (theme: ThemeDTO) => {
    setMenu(null);
    await run(theme.id, () => api.removeAppliedTheme(theme.id), `已从我的主题移除「${theme.name}」`);
  };

  const unpublish = async (theme: ThemeDTO) => {
    setMenu(null);
    await run(theme.id, () => api.unpublishTheme(theme.id), `已撤回发布「${theme.name}」`);
  };

  const copyJSON = async (theme: ThemeDTO) => {
    setMenu(null);
    const ok = await copyString(JSON.stringify(themeExportJSON(theme), null, 2));
    setNotice(ok ? `已复制「${theme.name}」的 JSON` : '复制失败，请改用导出 JSON');
  };

  const exportJSON = (theme: ThemeDTO) => {
    setMenu(null);
    const raw = JSON.stringify(themeExportJSON(theme), null, 2);
    startBlobDownload(raw, `${theme.name || 'theme'}.json`, 'application/json;charset=utf-8');
    setNotice(`已导出「${theme.name}」`);
  };

  const openMenu = (theme: ThemeDTO, trigger: HTMLButtonElement) => {
    const rect = trigger.getBoundingClientRect();
    const width = 200;
    const height = 250;
    setMenu({
      theme,
      left: Math.max(8, Math.min(rect.right - width, window.innerWidth - width - 8)),
      top: Math.min(rect.bottom + 4, window.innerHeight - height - 8),
    });
  };

  const startAi = (mode: 'create' | 'edit', theme?: ThemeDTO) => {
    setMenu(null);
    window.dispatchEvent(new CustomEvent('chat-lite-theme-ai', {
      detail: mode === 'edit' && theme ? { mode, themeId: theme.id, themeName: theme.name } : { mode },
    }));
  };

  const myThemes = data?.myThemes || [];
  const marketThemes = data?.market || [];
  const unpublished = myThemes.filter(theme => theme.owned && !theme.published);
  const lightMine = myThemes.filter(theme => theme.scheme === 'light');
  const darkMine = myThemes.filter(theme => theme.scheme === 'dark');
  const lightMarket = marketThemes.filter(theme => theme.scheme === 'light');
  const darkMarket = marketThemes.filter(theme => theme.scheme === 'dark');

  const renderMineCard = (theme: ThemeDTO) => <article
    key={theme.id}
    className={`theme-card${theme.active ? ' is-active' : ''}`}
  >
    <button type="button" className="theme-card__preview-btn" onClick={() => { if (!theme.active) void apply(theme); }} aria-label={theme.active ? `${theme.name}（使用中）` : `应用主题 ${theme.name}`} title={theme.active ? '使用中' : '点击应用'}>
      <ThemePreviewMock theme={theme} />
    </button>
    <footer className="theme-card__foot">
      <div className="theme-card__meta">
        <strong title={theme.name}>{theme.name}</strong>
        <span className="theme-card__sub">
          <SourceTag theme={theme} />
          {theme.published && <span className="theme-published">已发布</span>}
          <button type="button" className="theme-version-link" title="查看版本历史并切换" onClick={event => { event.stopPropagation(); setDetailTheme(theme); }}>
            v{theme.version || 1}{theme.installedVersion && theme.installedVersion !== (theme.version || 1) ? ` · 用 v${theme.installedVersion}` : ''}
          </button>
        </span>
      </div>
      <div className="theme-card__right">
        {theme.active && <span className="theme-active-flag">使用中</span>}
        <button
          type="button"
          className="theme-more"
          aria-label={`${theme.name} 的更多操作`}
          aria-haspopup="menu"
          aria-expanded={menu?.theme.id === theme.id}
          onClick={event => { event.stopPropagation(); openMenu(theme, event.currentTarget); }}
        ><MoreHorizontal size={16} aria-hidden="true" /></button>
      </div>
    </footer>
  </article>;

  const renderMarketCard = (theme: ThemeDTO) => <article key={theme.id} className={`theme-card${theme.active ? ' is-active' : ''}`}>
    <div className="theme-card__preview-btn">
      <ThemePreviewMock theme={theme} />
    </div>
    <footer className="theme-card__foot">
      <div className="theme-card__meta">
        <strong title={theme.name}>{theme.name}</strong>
        <span className="theme-card__sub">
          贡献者：{theme.authorName || '匿名'}{theme.owned ? ' · 我的' : ''}
          <button type="button" className="theme-version-link" title="查看版本历史并切换" onClick={() => setDetailTheme(theme)}>
            v{theme.version || 1}{theme.installedVersion && theme.installedVersion !== (theme.version || 1) ? ` · 用 v${theme.installedVersion}` : ''}
          </button>
        </span>
      </div>
      <div className="theme-card__right">
        {isAdmin && !theme.owned && <button
          type="button"
          className="theme-btn theme-btn--sm theme-btn--revoke"
          disabled={busyId === theme.id}
          title="从主题市场下架，不影响作者自己的主题"
          aria-label={`下架主题 ${theme.name}`}
          onClick={() => { if (window.confirm(`确定将「${theme.name}」从主题市场下架吗？作者自己的主题不会受影响。`)) void adminUnpublish(theme); }}
        >下架</button>}
        {theme.active
          ? <span className="theme-active-flag">使用中</span>
          : <button
            type="button"
            className="theme-btn theme-btn--primary theme-btn--sm"
            disabled={busyId === theme.id}
            title={theme.applied ? '点击应用该已安装主题' : '安装并应用该主题'}
            aria-label={theme.applied ? `应用已安装主题 ${theme.name}` : `安装主题 ${theme.name}`}
            onClick={() => { void (theme.applied ? apply(theme) : install(theme)); }}
          >
            {busyId === theme.id ? <Loader2 size={12} className="theme-spin" aria-hidden="true" /> : theme.applied ? <Check size={12} aria-hidden="true" /> : <Download size={12} aria-hidden="true" />}
            {theme.applied ? '已安装' : '安装'}
          </button>}
      </div>
    </footer>
  </article>;

  const newCard = (key: string) => <button key={key} type="button" className="theme-new-card" onClick={() => setImportOpen(true)}>
    <Plus size={22} aria-hidden="true" />
    <span>新建主题</span>
  </button>;

  const menuTheme = menu?.theme;
  const menuIsOwned = Boolean(menuTheme?.owned);
  const menuIsBuiltin = Boolean(menuTheme?.builtin);
  const menuIsAppliedMarket = Boolean(menuTheme && !menuTheme.builtin && !menuTheme.owned && menuTheme.applied);

  return <div className="themes-panel">
    <div className="themes-toolbar">
      <div className="theme-tabs" role="tablist" aria-label="主题分类">
        <button type="button" role="tab" aria-selected={tab === 'mine'} className={`theme-tab${tab === 'mine' ? ' is-active' : ''}`} onClick={() => setTab('mine')}>我的主题</button>
        <button type="button" role="tab" aria-selected={tab === 'market'} className={`theme-tab${tab === 'market' ? ' is-active' : ''}`} onClick={() => setTab('market')}>主题市场</button>
      </div>
      <div className="themes-actions">
        <button type="button" className="theme-btn themes-action__publish" onClick={() => setPublishOpen(true)}><Upload size={14} aria-hidden="true" />发布</button>
        <button type="button" className="theme-btn themes-action__ai" onClick={() => startAi('create')}><Sparkles size={14} aria-hidden="true" />用 AI 新建</button>
        <button type="button" className="theme-btn themes-action__import" onClick={() => setImportOpen(true)}><FileJson size={14} aria-hidden="true" />导入 JSON</button>
      </div>
    </div>
    {error && <p className="theme-banner theme-banner--error" role="alert">{error}</p>}
    {notice && <p className="theme-banner theme-banner--ok" role="status">{notice}</p>}
    <div className="themes-body">
      {loading && !data ? <p className="theme-empty"><Loader2 size={15} className="theme-spin" aria-hidden="true" /> 正在读取主题…</p> : tab === 'mine' ? <>
        <section className="theme-group">
          <h3>浅色</h3>
          <div className="themes-grid">
            {lightMine.map(renderMineCard)}
            {newCard('new-light')}
          </div>
        </section>
        <section className="theme-group">
          <h3>深色</h3>
          <div className="themes-grid">
            {darkMine.map(renderMineCard)}
            {newCard('new-dark')}
          </div>
        </section>
      </> : <>
        {marketThemes.length === 0 ? <p className="theme-empty">主题市场还没有已发布的主题。你可以在「我的主题」里把自建主题发布到市场。</p> : <>
          {(lightMarket.length > 0 || darkMarket.length > 0) && <>
            {lightMarket.length > 0 && <section className="theme-group">
              <h3>浅色</h3>
              <div className="themes-grid">{lightMarket.map(renderMarketCard)}</div>
            </section>}
            {darkMarket.length > 0 && <section className="theme-group">
              <h3>深色</h3>
              <div className="themes-grid">{darkMarket.map(renderMarketCard)}</div>
            </section>}
          </>}
        </>}
      </>}
    </div>

    {menu && menuTheme && createPortal(
      <div ref={menuRef} className="theme-menu" role="menu" style={{ left: menu.left, top: menu.top }}>
        {menuIsOwned && <button type="button" role="menuitem" onClick={() => startAi('edit', menuTheme)}><Sparkles size={15} aria-hidden="true" />用 AI 编辑</button>}
        {menuIsOwned && <button type="button" role="menuitem" onClick={() => { setMenu(null); setRenameTheme(menuTheme); }}><Pencil size={15} aria-hidden="true" />重命名</button>}
        <button type="button" role="menuitem" onClick={() => { setMenu(null); setDetailTheme(menuTheme); }}><History size={15} aria-hidden="true" />版本与切换</button>
        <button type="button" role="menuitem" onClick={() => { void copyJSON(menuTheme); }}><Copy size={15} aria-hidden="true" />复制 JSON</button>
        <button type="button" role="menuitem" onClick={() => exportJSON(menuTheme)}><Download size={15} aria-hidden="true" />导出 JSON</button>
        {menuIsOwned && menuTheme.published && <button type="button" role="menuitem" onClick={() => { void unpublish(menuTheme); }}><Undo2 size={15} aria-hidden="true" />撤回发布</button>}
        {menuIsAppliedMarket && <button type="button" role="menuitem" onClick={() => { void removeApplied(menuTheme); }}><X size={15} aria-hidden="true" />从我的主题移除</button>}
        {menuIsOwned && !menuIsBuiltin && <button type="button" role="menuitem" className="is-danger" onClick={() => { setMenu(null); setDeleteTheme(menuTheme); }}><Trash2 size={15} aria-hidden="true" />删除</button>}
      </div>,
      document.body,
    )}

    {importOpen && <ThemeImportDialog onClose={() => setImportOpen(false)} onImported={payload => {
      setImportOpen(false);
      acceptPayload(payload, '主题已导入并应用');
    }} />}
    {renameTheme && <ThemeRenameDialog theme={renameTheme} onClose={() => setRenameTheme(null)} onDone={payload => {
      setRenameTheme(null);
      acceptPayload(payload, '已重命名');
    }} />}
    {publishOpen && <ThemePublishDialog candidates={unpublished} onClose={() => setPublishOpen(false)} onDone={payload => {
      setPublishOpen(false);
      acceptPayload(payload, '已发布到主题市场');
    }} />}
    {detailTheme && <ThemeDetailDialog key={detailTheme.id} initial={detailTheme} onClose={() => setDetailTheme(null)} onChanged={(payload, message) => {
      if (payload) acceptPayload(payload, message);
    }} />}
    {deleteTheme && <ThemeDeleteDialog theme={deleteTheme} onClose={() => setDeleteTheme(null)} onDone={payload => {
      const name = deleteTheme.name;
      setDeleteTheme(null);
      acceptPayload(payload, `已删除「${name}」`);
    }} />}
  </div>;
}
