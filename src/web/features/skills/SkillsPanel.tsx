import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import {
  Check, Download, Eye, FileText, Loader2, Pencil, Plus, RefreshCw, Search, Trash2, Undo2, Upload, X,
} from 'lucide-react';
import { api } from '../../shared/api/client';
import type { SkillDTO, SkillPayload } from '../../shared/types';
import './skills.css';

type SkillsTab = 'market' | 'installed' | 'mine';
type DialogState = { type: 'create' } | { type: 'edit'; skill: SkillDTO } | { type: 'publish' } | null;

export const SKILLS_CHANGED_EVENT = 'chat-lite-skills-changed';

function notifySkillsChanged() {
  window.dispatchEvent(new Event(SKILLS_CHANGED_EVENT));
}

const NAME_RE = /^[a-z0-9][a-z0-9-]{0,49}$/;

function sourceLabel(skill: SkillDTO) {
  if (skill.source === 'builtin') return '内置';
  if (skill.source === 'github') return skill.githubRepo ? `GitHub · ${skill.githubRepo}` : 'GitHub';
  return skill.owned ? '我的' : '用户贡献';
}

function formatSkillTime(value?: string) {
  if (!value) return '';
  const time = Date.parse(value);
  if (!Number.isFinite(time)) return value;
  const date = new Date(time);
  const pad = (part: number) => String(part).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function SkillIcon({ size = 18 }: { size?: number }) {
  return <span className="skill-icon" aria-hidden="true"><FileText size={size} /></span>;
}

function SkillRow({ skill, children, meta, description }: { skill: SkillDTO; children?: React.ReactNode; meta?: React.ReactNode; description?: boolean }) {
  return <div className="skill-row">
    <SkillIcon />
    <div className="skill-row__main">
      <div className="skill-row__title">
        <strong>{skill.name}</strong>
        <span className={`skill-tag skill-tag--${skill.source}`}>{sourceLabel(skill)}</span>
        {typeof skill.version === 'number' && <span className="skill-version-tag" title={skill.installed && skill.installedVersion && skill.installedVersion !== skill.version ? `最新 v${skill.version}，当前使用 v${skill.installedVersion}` : `当前版本 v${skill.version}`}>v{skill.version}{skill.installed && skill.installedVersion && skill.installedVersion !== skill.version ? ` · 用 v${skill.installedVersion}` : ''}</span>}
        {meta}
        <span className="skill-meta skill-usage" title="累计使用次数">使用 {skill.usageCount || 0} 次</span>
      </div>
      <p className="skill-row__desc">{description === false ? '' : (skill.description || '暂无描述')}</p>
    </div>
    <div className="skill-row__actions">{children}</div>
  </div>;
}

function SkillEditorDialog({ mode, initial, onClose, onSubmit }: {
  mode: 'create' | 'edit';
  initial?: SkillDTO;
  onClose: () => void;
  onSubmit: (values: { name: string; description: string; instructions: string }) => Promise<void>;
}) {
  const [name, setName] = useState(initial?.name || '');
  const [description, setDescription] = useState(initial?.description || '');
  const [instructions, setInstructions] = useState(initial?.instructions || '');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const titleId = 'skill-editor-title';

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !busy) {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    window.requestAnimationFrame(() => nameRef.current?.focus());
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [busy, onClose]);

  const nameValid = NAME_RE.test(name.trim());
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const trimmedName = name.trim();
    if (!trimmedName) return setError('请填写技能名称');
    if (!nameValid) return setError('仅小写字母、数字和连字符（-），需以字母或数字开头，最长 50 个字符');
    if (description.length > 500) return setError('描述不能超过 500 个字符');
    if (instructions.length > 8000) return setError('指令不能超过 8000 个字符');
    setBusy(true);
    setError('');
    try {
      await onSubmit({ name: trimmedName, description: description.trim(), instructions: instructions.trim() });
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '保存失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="skill-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <form className="skill-modal" role="dialog" aria-modal="true" aria-labelledby={titleId} onSubmit={submit} onPointerDown={event => event.stopPropagation()}>
        <header className="skill-modal__head">
          <h2 id={titleId}>{mode === 'create' ? '编写技能' : '编辑技能'}</h2>
          <button type="button" className="skill-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="skill-modal__body">
          <label className="skill-field">
            <span>技能名称</span>
            <div className="skill-field__input">
              <input ref={nameRef} type="text" value={name} maxLength={50} placeholder="weekly-status-report" onChange={event => { setName(event.target.value); setError(''); }} />
              <em>{name.length}/50</em>
            </div>
            <small>仅小写字母、数字和连字符（-），需以字母或数字开头。例：weekly-status-report</small>
          </label>
          <label className="skill-field">
            <span>描述</span>
            <div className="skill-field__input skill-field__input--area">
              <textarea rows={3} value={description} maxLength={500} placeholder="从近期工作中生成每周状态报告。当被要求提供更新或进度摘要时使用。" onChange={event => { setDescription(event.target.value); setError(''); }} />
              <em>{description.length}/500</em>
            </div>
          </label>
          <label className="skill-field">
            <span>指令</span>
            <div className="skill-field__input skill-field__input--area skill-field__input--tall">
              <textarea rows={7} value={instructions} maxLength={8000} placeholder="将近期工作总结为三部分：成果、阻碍和下一步。保持专业但不僵硬的语调…" onChange={event => { setInstructions(event.target.value); setError(''); }} />
              <em>{instructions.length}/8000</em>
            </div>
          </label>
          {error && <p className="skill-form-error" role="alert">{error}</p>}
        </div>
        <footer className="skill-modal__foot">
          <button type="button" className="skill-btn" onClick={onClose} disabled={busy}>取消</button>
          <button type="submit" className="skill-btn skill-btn--primary" disabled={busy || !name.trim()}>
            {busy ? <Loader2 size={14} className="skill-spin" aria-hidden="true" /> : null}
            {mode === 'create' ? '创建技能' : '保存修改'}
          </button>
        </footer>
      </form>
    </div>,
    document.body,
  );
}

function SkillPublishDialog({ candidates, onClose, onSubmit }: {
  candidates: SkillDTO[];
  onClose: () => void;
  onSubmit: (id: string, authorName: string) => Promise<void>;
}) {
  const [selectedId, setSelectedId] = useState(candidates[0]?.id || '');
  const [authorName, setAuthorName] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const titleId = 'skill-publish-title';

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
    if (!selectedId) return setError('请选择要发布的技能');
    if (authorName.trim().length > 40) return setError('贡献者名称不能超过 40 个字符');
    setBusy(true);
    setError('');
    try {
      await onSubmit(selectedId, authorName.trim());
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '发布失败');
    } finally {
      setBusy(false);
    }
  };

  return createPortal(
    <div className="skill-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget && !busy) onClose(); }}>
      <form className="skill-modal skill-modal--narrow" role="dialog" aria-modal="true" aria-labelledby={titleId} onSubmit={submit} onPointerDown={event => event.stopPropagation()}>
        <header className="skill-modal__head">
          <h2 id={titleId}>发布技能到市场</h2>
          <button type="button" className="skill-modal__close" onClick={onClose} disabled={busy} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="skill-modal__body">
          <div className="skill-field">
            <span>选择要发布的技能</span>
            {candidates.length === 0 ? <p className="skill-publish-empty">你还没有未发布的自建技能，请先在「我的」或通过「创建」新建技能。</p> : <div className="skill-publish-list" role="radiogroup" aria-label="选择要发布的技能">
              {candidates.map(skill => <button
                key={skill.id}
                type="button"
                role="radio"
                aria-checked={selectedId === skill.id}
                className={`skill-publish-item${selectedId === skill.id ? ' is-selected' : ''}`}
                onClick={() => { setSelectedId(skill.id); setError(''); }}
              >
                <span className="skill-publish-item__radio" aria-hidden="true">{selectedId === skill.id ? <Check size={12} /> : null}</span>
                <span className="skill-publish-item__text">
                  <strong>{skill.name}</strong>
                  <small>{skill.description || '暂无描述'}</small>
                </span>
              </button>)}
            </div>}
          </div>
          <label className="skill-field">
            <span>贡献者名称（可选）</span>
            <div className="skill-field__input">
              <input type="text" value={authorName} maxLength={40} placeholder="匿名" onChange={event => { setAuthorName(event.target.value); setError(''); }} />
              <em>{authorName.length}/40</em>
            </div>
            <small>留空默认显示为“匿名”，填写后将作为贡献者显示在技能市场。</small>
          </label>
          {error && <p className="skill-form-error" role="alert">{error}</p>}
        </div>
        <footer className="skill-modal__foot">
          <button type="button" className="skill-btn" onClick={onClose} disabled={busy}>取消</button>
          <button type="submit" className="skill-btn skill-btn--primary" disabled={busy || candidates.length === 0}>
            {busy ? <Loader2 size={14} className="skill-spin" aria-hidden="true" /> : <Upload size={14} aria-hidden="true" />}
            发布
          </button>
        </footer>
      </form>
    </div>,
    document.body,
  );
}

function SkillDetailDialog({ initial, onClose, onChanged }: { initial: SkillDTO; onClose: () => void; onChanged?: () => void | Promise<void> }) {
  const [skill, setSkill] = useState<SkillDTO>(initial);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState('');
  const [actionNotice, setActionNotice] = useState('');
  const titleId = 'skill-detail-title';

  const load = useCallback(async (version?: number) => {
    setLoading(true);
    try {
      const result = await api.skillDetail(initial.id, version);
      setSkill(current => ({ ...current, ...result.skill }));
      setError('');
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '技能详情读取失败');
    } finally {
      setLoading(false);
    }
  }, [initial]);

  useEffect(() => {
    void load(undefined);
  }, [load]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        event.stopPropagation();
        onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown, true);
    return () => document.removeEventListener('keydown', onKeyDown, true);
  }, [onClose]);

  const viewedVersion = skill.viewedVersion || skill.version || 1;
  const installedVersion = skill.installedVersion || 0;
  const versions = skill.versions || [];
  const canUseViewed = !skill.installed || installedVersion !== viewedVersion;
  const useViewedVersion = async () => {
    if (busy || !canUseViewed) return;
    setBusy(true);
    setActionError('');
    setActionNotice('');
    try {
      await api.installSkill(initial.id, viewedVersion);
      await load(viewedVersion);
      await onChanged?.();
      setActionNotice(skill.installed ? `已切换到 v${viewedVersion}` : `已安装 v${viewedVersion}`);
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : '切换版本失败');
    } finally {
      setBusy(false);
    }
  };

  const instructions = skill.instructions || '';
  return createPortal(
    <div className="skill-modal-backdrop" role="presentation" onPointerDown={event => { if (event.target === event.currentTarget) onClose(); }}>
      <div className="skill-modal skill-modal--detail" role="dialog" aria-modal="true" aria-labelledby={titleId} onPointerDown={event => event.stopPropagation()}>
        <header className="skill-modal__head">
          <h2 id={titleId}>{skill.name}{skill.viewedVersion ? <span className="skill-detail__version">v{skill.viewedVersion}</span> : null}</h2>
          <button type="button" className="skill-modal__close" onClick={onClose} aria-label="关闭"><X size={18} /></button>
        </header>
        <div className="skill-modal__body skill-detail">
          <div className="skill-detail__tags">
            <span className={`skill-tag skill-tag--${skill.source}`}>{sourceLabel(skill)}</span>
            {skill.builtin && <span className="skill-tag">内置</span>}
            {skill.owned && skill.source === 'user' && <span className="skill-tag skill-tag--user">我的</span>}
            {skill.installed && <span className="skill-tag">{skill.enabled ? '已启用' : '已停用'}</span>}
            {skill.published && <span className="skill-tag">已发布到市场</span>}
          </div>
          {error && <p className="skill-form-error" role="alert">{error}</p>}
          {versions.length > 0 && <section className="skill-detail__section">
            <h3>版本</h3>
            <div className="skill-version-list" role="listbox" aria-label="技能版本">
              {versions.map(item => <button
                key={item.version}
                type="button"
                role="option"
                aria-selected={viewedVersion === item.version}
                className={`skill-version-pill${viewedVersion === item.version ? ' is-active' : ''}`}
                disabled={loading || busy}
                onClick={() => { if (viewedVersion !== item.version) { setActionError(''); setActionNotice(''); void load(item.version); } }}
              >
                v{item.version}
                {item.current ? ' · 最新' : ''}
                {installedVersion === item.version ? ' · 使用中' : ''}
                {!item.public ? ' · 草稿' : ''}
              </button>)}
            </div>
            <p className="skill-version-hint">每次编辑会自动生成新版本；已发布技能的新版本会自动公开，你的已选版本不会被别人修改。</p>
            {canUseViewed && <div className="skill-version-action">
              <button type="button" className="skill-btn skill-btn--sm skill-btn--primary" disabled={loading || busy} onClick={() => { void useViewedVersion(); }}>
                {busy ? <Loader2 size={13} className="skill-spin" aria-hidden="true" /> : null}
                {skill.installed ? `切换使用 v${viewedVersion}` : `安装 v${viewedVersion}`}
              </button>
            </div>}
            {actionNotice && <p className="skill-version-notice" role="status">{actionNotice}</p>}
            {actionError && <p className="skill-form-error" role="alert">{actionError}</p>}
          </section>}
          <section className="skill-detail__section">
            <h3>描述</h3>
            <p>{skill.description || '暂无描述'}</p>
          </section>
          <section className="skill-detail__section">
            <h3>指令</h3>
            {loading
              ? <p className="skill-detail__loading"><Loader2 size={14} className="skill-spin" aria-hidden="true" /> 正在读取技能详情…</p>
              : <pre className="skill-detail__instructions">{instructions || '该技能暂无指令内容。'}</pre>}
          </section>
          <section className="skill-detail__section">
            <h3>信息</h3>
            <dl className="skill-detail__meta">
              <div><dt>技能标识</dt><dd><code>{skill.id}</code></dd></div>
              {typeof skill.version === 'number' && <div><dt>版本</dt><dd>最新 v{skill.version} · 正在查看 v{viewedVersion}{installedVersion > 0 ? ` · 使用 v${installedVersion}` : ''}</dd></div>}
              {skill.githubRepo && <div><dt>GitHub 仓库</dt><dd>{skill.githubRepo}{skill.githubStars ? ` · ★ ${skill.githubStars}` : ''}</dd></div>}
              {skill.source === 'user' && <div><dt>贡献者</dt><dd>{skill.authorName || '匿名'}</dd></div>}
              <div><dt>使用次数</dt><dd>{skill.usageCount || 0} 次</dd></div>
              {skill.updatedAt && <div><dt>当前版本时间</dt><dd>{formatSkillTime(skill.updatedAt)}</dd></div>}
            </dl>
          </section>
        </div>
        <footer className="skill-modal__foot">
          <button type="button" className="skill-btn" onClick={onClose}>关闭</button>
        </footer>
      </div>
    </div>,
    document.body,
  );
}

export default function SkillsPanel({ isAdmin = false }: { isAdmin?: boolean }) {
  const [tab, setTab] = useState<SkillsTab>('market');
  const [marketTab, setMarketTab] = useState<'github' | 'contributed'>('github');
  const [data, setData] = useState<SkillPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busyId, setBusyId] = useState<string | null>(null);
  const [dialog, setDialog] = useState<DialogState>(null);
  const [detailSkill, setDetailSkill] = useState<SkillDTO | null>(null);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string | null>(null);
  const [notice, setNotice] = useState('');
  const [query, setQuery] = useState('');
  const noticeTimer = useRef<number | null>(null);

  const refresh = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const payload = await api.skills();
      setData(payload);
      setError('');
      notifySkillsChanged();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '技能读取失败');
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
    return () => {
      if (noticeTimer.current !== null) window.clearTimeout(noticeTimer.current);
    };
  }, [refresh]);

  useEffect(() => {
    if (!notice) return;
    if (noticeTimer.current !== null) window.clearTimeout(noticeTimer.current);
    noticeTimer.current = window.setTimeout(() => setNotice(''), 2200);
  }, [notice]);

  const run = async (id: string, action: () => Promise<unknown>, okText?: string) => {
    if (busyId) return;
    setBusyId(id);
    setError('');
    try {
      await action();
      await refresh(true);
      if (okText) setNotice(okText);
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : '操作失败');
    } finally {
      setBusyId(null);
    }
  };

  const toggleEnabled = (skill: SkillDTO) => run(skill.id, () => api.toggleSkill(skill.id, !skill.enabled));
  const install = (skill: SkillDTO) => run(skill.id, () => api.installSkill(skill.id), '已安装');
  const uninstall = (skill: SkillDTO) => run(skill.id, () => api.uninstallSkill(skill.id), '已卸载');
  const unpublish = (skill: SkillDTO) => run(skill.id, () => api.unpublishSkill(skill.id), '已从市场撤回');
  const adminUnpublish = (skill: SkillDTO) => {
    if (!window.confirm(`确定将「${skill.name}」从技能市场下架吗？作者自己的技能和已安装用户不会受影响。`)) return;
    void run(skill.id, () => api.adminUnpublishSkill(skill.id), '已从技能市场下架');
  };
  const removeMine = (skill: SkillDTO) => {
    setConfirmDeleteId(null);
    void run(skill.id, () => api.deleteSkill(skill.id), '已删除');
  };

  const unpublished = (data?.mine || []).filter(skill => !skill.published);
  const selectedTab = tab;
  const keyword = query.trim().toLowerCase();
  const matchesQuery = (skill: SkillDTO) => !keyword || [skill.name, skill.description, skill.authorName, skill.githubRepo || '']
    .some(value => (value || '').toLowerCase().includes(keyword));
  const filteredGithub = (data?.marketGithub || []).filter(matchesQuery);
  const filteredContributed = (data?.marketContributed || []).filter(matchesQuery);
  const filteredInstalled = (data?.installed || []).filter(matchesQuery);
  const filteredMine = (data?.mine || []).filter(matchesQuery);
  const noMatchText = `没有找到匹配「${query.trim()}」的技能`;

  const renderMarket = () => {
    const githubEmpty = keyword
      ? (filteredContributed.length > 0 ? `「GitHub 热门」中没有匹配「${query.trim()}」的技能，可切换到「用户贡献」查看。` : `${noMatchText}，请换个关键词试试。`)
      : '暂无 GitHub 技能，后台同步完成后会自动出现。';
    const contributedEmpty = keyword
      ? (filteredGithub.length > 0 ? `「用户贡献」中没有匹配「${query.trim()}」的技能，可切换到「GitHub 热门」查看。` : `${noMatchText}，请换个关键词试试。`)
      : '还没有用户贡献的技能。';
    return <div className="skill-market">
      <div className="skill-market__tabs" role="tablist" aria-label="技能市场分类">
        {([['github', 'GitHub 热门'], ['contributed', '用户贡献']] as const).map(([value, label]) => <button
          key={value}
          type="button"
          role="tab"
          aria-selected={marketTab === value}
          className={`skill-market__tab${marketTab === value ? ' is-active' : ''}`}
          onClick={() => setMarketTab(value)}
        >{label}</button>)}
      </div>
      {marketTab === 'github'
        ? <section className="skill-section">
          <div className="skill-section__head">
            <h3>GitHub 热门技能</h3>
            <span>按关键词与 Star 每日更新前 30 个</span>
          </div>
          {filteredGithub.length === 0 ? <p className="skill-empty">{githubEmpty}</p> : <div className="skill-list">
            {filteredGithub.map(skill => <SkillRow key={skill.id} skill={skill} meta={<span className="skill-meta">{skill.githubStars ? `★ ${skill.githubStars}` : ''}</span>}>
              <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" onClick={() => setDetailSkill(skill)}><Eye size={13} aria-hidden="true" />详情</button>
              {skill.installed
                ? <span className="skill-installed-flag"><Check size={13} aria-hidden="true" />已安装</span>
                : <button type="button" className="skill-btn skill-btn--primary skill-btn--sm" disabled={busyId === skill.id} onClick={() => { void install(skill); }}>{busyId === skill.id ? <Loader2 size={13} className="skill-spin" aria-hidden="true" /> : <Download size={13} aria-hidden="true" />}安装</button>}
            </SkillRow>)}
          </div>}
        </section>
        : <section className="skill-section">
          <div className="skill-section__head">
            <h3>用户贡献</h3>
            <span>其他用户发布到技能市场的技能</span>
          </div>
          {filteredContributed.length === 0 ? <p className="skill-empty">{contributedEmpty}</p> : <div className="skill-list">
            {filteredContributed.map(skill => <SkillRow
              key={skill.id}
              skill={skill}
              meta={<span className="skill-meta">贡献者：{skill.authorName || '匿名'}{skill.owned ? ' · 我发布的' : ''}</span>}
            >
              {isAdmin && !skill.owned && <button type="button" className="skill-btn skill-btn--sm skill-btn--danger" disabled={busyId === skill.id} title="从技能市场下架，不影响作者自己的技能" onClick={() => adminUnpublish(skill)}><Undo2 size={13} aria-hidden="true" />下架</button>}
              <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" onClick={() => setDetailSkill(skill)}><Eye size={13} aria-hidden="true" />详情</button>
              {skill.installed
                ? <span className="skill-installed-flag"><Check size={13} aria-hidden="true" />已安装</span>
                : <button type="button" className="skill-btn skill-btn--primary skill-btn--sm" disabled={busyId === skill.id} onClick={() => { void install(skill); }}>{busyId === skill.id ? <Loader2 size={13} className="skill-spin" aria-hidden="true" /> : <Download size={13} aria-hidden="true" />}安装</button>}
            </SkillRow>)}
          </div>}
        </section>}
    </div>;
  };

  const renderInstalled = () => filteredInstalled.length === 0
    ? <p className="skill-empty">{keyword ? `${noMatchText}，请换个关键词试试。` : '还没有安装任何技能，去「技能市场」看看吧。'}</p>
    : <div className="skill-list">
      {filteredInstalled.map(skill => <SkillRow key={skill.id} skill={skill} meta={skill.builtin ? <span className="skill-meta">内置 · 默认启用，不可停用或删除</span> : undefined}>
        <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" onClick={() => setDetailSkill(skill)}><Eye size={13} aria-hidden="true" />详情</button>
        {skill.builtin
          ? <span className="skill-installed-flag"><Check size={13} aria-hidden="true" />已启用</span>
          : <>
            <label className="skill-switch" title={skill.enabled ? '点击停用' : '点击启用'}>
              <input type="checkbox" checked={skill.enabled} disabled={busyId === skill.id} onChange={() => { void toggleEnabled(skill); }} aria-label={`${skill.enabled ? '停用' : '启用'} ${skill.name}`} />
              <span aria-hidden="true" />
            </label>
            <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" disabled={busyId === skill.id} onClick={() => { void uninstall(skill); }}>卸载</button>
          </>}
      </SkillRow>)}
    </div>;

  const renderMine = () => filteredMine.length === 0
    ? <p className="skill-empty">{keyword ? `${noMatchText}，请换个关键词试试。` : '你还没有创建技能。点击右上角「创建」，或选中内置“skill-creator”后在对话里让助手帮你创建。'}</p>
    : <div className="skill-list">
      {filteredMine.map(skill => <SkillRow
        key={skill.id}
        skill={skill}
        meta={<>{skill.published && <span className="skill-meta skill-meta--ok"><Check size={12} aria-hidden="true" />已发布 · 贡献者：{skill.authorName || '匿名'}</span>}{!skill.installed && <span className="skill-meta">未安装</span>}</>}
      >
        <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" onClick={() => setDetailSkill(skill)}><Eye size={13} aria-hidden="true" />详情</button>
        <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" disabled={busyId === skill.id} onClick={() => setDialog({ type: 'edit', skill })}><Pencil size={13} aria-hidden="true" />编辑</button>
        {skill.published
          ? <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" disabled={busyId === skill.id} onClick={() => { void unpublish(skill); }}><Undo2 size={13} aria-hidden="true" />撤回</button>
          : <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" disabled={busyId === skill.id} onClick={() => setDialog({ type: 'publish' })}><Upload size={13} aria-hidden="true" />发布</button>}
        {confirmDeleteId === skill.id
          ? <button type="button" className="skill-btn skill-btn--sm skill-btn--danger" disabled={busyId === skill.id} onClick={() => removeMine(skill)}>确认删除</button>
          : <button type="button" className="skill-btn skill-btn--sm skill-btn--ghost" disabled={busyId === skill.id} onClick={() => setConfirmDeleteId(skill.id)}><Trash2 size={13} aria-hidden="true" />删除</button>}
      </SkillRow>)}
    </div>;

  return <div className="skills-panel">
    <div className="skills-panel__head">
      <div className="skills-tabs" role="tablist" aria-label="技能分类">
        {([['market', '技能市场'], ['installed', '已安装'], ['mine', '我的']] as const).map(([value, label]) => <button
          key={value}
          type="button"
          role="tab"
          aria-selected={selectedTab === value}
          className={`skills-tab${selectedTab === value ? ' is-active' : ''}`}
          onClick={() => setTab(value)}
        >{label}</button>)}
      </div>
      <div className="skills-actions">
        <button type="button" className="skill-btn skills-actions__create" onClick={() => setDialog({ type: 'create' })}><Plus size={14} aria-hidden="true" />创建</button>
        <button type="button" className="skill-btn skills-actions__publish" onClick={() => setDialog({ type: 'publish' })}><Upload size={14} aria-hidden="true" />发布</button>
      </div>
    </div>
    <div className="skills-search">
      <Search size={15} aria-hidden="true" />
      <input
        type="search"
        value={query}
        placeholder="搜索技能名称、描述、贡献者或仓库"
        aria-label="搜索技能"
        onChange={event => setQuery(event.target.value)}
        onKeyDown={event => { if (event.key === 'Escape' && query) { event.preventDefault(); setQuery(''); } }}
      />
      {query && <button type="button" className="skills-search__clear" aria-label="清空搜索" onClick={() => setQuery('')}><X size={14} aria-hidden="true" /></button>}
    </div>
    {error && <p className="skill-error" role="alert">{error}</p>}
    {notice && <p className="skill-notice" role="status">{notice}</p>}
    <div className="skills-panel__body">
      {loading && !data ? <p className="skill-empty"><Loader2 size={15} className="skill-spin" aria-hidden="true" /> 正在读取技能…</p> : selectedTab === 'market' ? renderMarket() : selectedTab === 'installed' ? renderInstalled() : renderMine()}
    </div>
    {dialog?.type === 'create' && <SkillEditorDialog mode="create" onClose={() => setDialog(null)} onSubmit={async values => {
      await api.createSkill(values);
      setDialog(null);
      setTab('mine');
      await refresh(true);
      setNotice('技能已创建并自动安装');
    }} />}
    {dialog?.type === 'edit' && <SkillEditorDialog mode="edit" initial={dialog.skill} onClose={() => setDialog(null)} onSubmit={async values => {
      await api.updateSkill(dialog.skill.id, values);
      setDialog(null);
      await refresh(true);
      setNotice('技能已更新');
    }} />}
    {dialog?.type === 'publish' && <SkillPublishDialog candidates={unpublished} onClose={() => setDialog(null)} onSubmit={async (id, authorName) => {
      await api.publishSkill(id, authorName);
      setDialog(null);
      await refresh(true);
      setNotice('已发布到技能市场');
    }} />}
    {detailSkill && <SkillDetailDialog initial={detailSkill} onClose={() => setDetailSkill(null)} onChanged={() => refresh(true)} />}
  </div>;
}
