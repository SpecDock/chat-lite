import { lazy, Suspense, useEffect, useRef, useState, type ChangeEvent, type FormEvent } from 'react';
import { createPortal } from 'react-dom';
import { Activity, Cloud, LogOut, Palette, Puzzle, SlidersHorizontal, UserRound, X } from 'lucide-react';
import { api } from '../../shared/api/client';
import type { PersonalizationDTO, UserDTO } from '../../shared/types';
import type { ViewerFile } from '../viewer/viewerFile';
import './profile-surfaces.css';

// 设置各标签页按需加载，避免技能/主题/监控面板随首屏下发。
const CloudFilesDialog = lazy(() => import('./CloudFilesDialog'));
const SkillsPanel = lazy(() => import('../skills/SkillsPanel'));
const ThemesPanel = lazy(() => import('../theme/ThemesPanel'));
const AdminMonitorPanel = lazy(() => import('../admin/AdminMonitorPanel'));

const tabFallback = <div style={{ padding: '24px 4px', color: 'var(--muted)' }} role="status">加载中...</div>;

type Tab = 'personal' | 'account' | 'files' | 'skills' | 'themes' | 'monitor' | 'logout';

const EMPTY_PREFS: PersonalizationDTO = { assistant_name: '', user_nickname: '', reply_style: '', instructions: '', persona: '' };
const REPLY_STYLES = [
  { value: '', label: '默认' },
  { value: '直言不讳，简洁直接，先给结论再给依据', label: '直言不讳' },
  { value: '温和友善，耐心解释', label: '温和友善' },
  { value: '简洁干练，只答要点', label: '简洁干练' },
  { value: '详细严谨，分点阐述', label: '详细严谨' },
  { value: '轻松幽默，活泼自然', label: '轻松幽默' },
];

export default function SettingsDialog({ user, onUserChange, onLogout, onClose, returnFocus, initialTab, onOpenFile }: {
  user: UserDTO;
  onUserChange: (user: UserDTO) => void;
  onLogout?: () => void | Promise<void>;
  onClose: () => void;
  returnFocus?: HTMLElement | null;
  initialTab?: Tab;
  onOpenFile?: (file: ViewerFile) => void;
}) {
  const [tab, setTab] = useState<Tab>(initialTab || 'personal');
  const [prefs, setPrefs] = useState<PersonalizationDTO>(EMPTY_PREFS);
  const [prefsLoaded, setPrefsLoaded] = useState(false);
  const [prefsBusy, setPrefsBusy] = useState(false);
  const [prefsMsg, setPrefsMsg] = useState<{ text: string; ok: boolean } | null>(null);
  const [avatarFile, setAvatarFile] = useState<File | null>(null);
  const [avatarMsg, setAvatarMsg] = useState('');
  const [avatarBusy, setAvatarBusy] = useState(false);
  const [passwordCode, setPasswordCode] = useState('');
  const [passwordCooldown, setPasswordCooldown] = useState(0);
  const [passwordCodeSending, setPasswordCodeSending] = useState(false);
  const [newPassword, setNewPassword] = useState('');
  const [confirmPassword, setConfirmPassword] = useState('');
  const [passwordMsg, setPasswordMsg] = useState('');
  const [passwordBusy, setPasswordBusy] = useState(false);
  const [logoutMsg, setLogoutMsg] = useState('');
  const [logoutBusy, setLogoutBusy] = useState(false);
  const panelRef = useRef<HTMLElement>(null);
  const nicknameRef = useRef<HTMLInputElement>(null);
  const assistantNameRef = useRef<HTMLInputElement>(null);
  const instructionsRef = useRef<HTMLTextAreaElement>(null);
  const personaRef = useRef<HTMLTextAreaElement>(null);
  const passwordMismatch = Boolean(newPassword && confirmPassword && newPassword !== confirmPassword);

  useEffect(() => {
    let active = true;
    api.getPreferences().then(data => {
      if (!active) return;
      setPrefs({ ...EMPTY_PREFS, ...(data.preferences || {}) });
      setPrefsLoaded(true);
    }).catch(cause => {
      if (!active) return;
      setPrefsLoaded(true);
      setPrefsMsg({ text: cause instanceof Error ? cause.message : '个性化设置读取失败', ok: false });
    });
    return () => { active = false; };
  }, []);

  useEffect(() => {
    if (passwordCooldown <= 0) return;
    const timer = window.setTimeout(() => setPasswordCooldown(value => Math.max(0, value - 1)), 1000);
    return () => window.clearTimeout(timer);
  }, [passwordCooldown]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        if (!(tab === 'logout' && logoutBusy)) onClose();
      }
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      if (returnFocus?.isConnected) window.requestAnimationFrame(() => returnFocus.focus({ preventScroll: true }));
    };
  }, [onClose, returnFocus, tab, logoutBusy]);

  const setField = (key: keyof PersonalizationDTO, value: string) => {
    setPrefs(current => ({ ...current, [key]: value }));
    setPrefsMsg(null);
  };

  async function savePreferences(event: FormEvent) {
    event.preventDefault();
    if (prefsBusy) return;
    setPrefsBusy(true);
    setPrefsMsg(null);
    try {
      const result = await api.savePreferences(prefs);
      setPrefs({ ...EMPTY_PREFS, ...(result.preferences || prefs) });
      setPrefsMsg({ text: '已保存，下一轮对话生效', ok: true });
    } catch (cause) {
      setPrefsMsg({ text: cause instanceof Error ? cause.message : '保存失败', ok: false });
    } finally {
      setPrefsBusy(false);
    }
  }

  async function submitAvatar(event: FormEvent) {
    event.preventDefault();
    setAvatarMsg('');
    if (!avatarFile) return setAvatarMsg('请选择头像图片');
    if (!avatarFile.type.startsWith('image/')) return setAvatarMsg('仅支持图片文件');
    if (avatarFile.size > 5 * 1024 * 1024) return setAvatarMsg('图片不能超过 5MB');
    setAvatarBusy(true);
    try {
      const result = await api.updateAvatar(avatarFile);
      onUserChange({ ...user, ...result.user });
      setAvatarMsg('修改成功');
      setAvatarFile(null);
    } catch (cause) {
      setAvatarMsg(cause instanceof Error ? cause.message : '头像上传失败');
    } finally {
      setAvatarBusy(false);
    }
  }

  async function sendPasswordCode() {
    if (passwordCodeSending || passwordCooldown > 0) return;
    setPasswordMsg('');
    setPasswordCodeSending(true);
    try {
      await api.sendPasswordChangeCode();
      setPasswordCooldown(60);
      setPasswordMsg('验证码已发送到当前绑定邮箱');
    } catch (cause) {
      setPasswordMsg(cause instanceof Error ? cause.message : '验证码发送失败');
    } finally {
      setPasswordCodeSending(false);
    }
  }

  async function submitPassword(event: FormEvent) {
    event.preventDefault();
    setPasswordMsg('');
    if (!/^\d{6}$/.test(passwordCode.trim())) return setPasswordMsg('请输入 6 位邮箱验证码');
    if (passwordMismatch) return setPasswordMsg('两次新密码不一致');
    if (newPassword.length < 8) return setPasswordMsg('新密码至少 8 位');
    setPasswordBusy(true);
    try {
      await api.changePassword({ code: passwordCode.trim(), newPassword, confirmPassword });
      setPasswordMsg('修改成功');
      window.setTimeout(() => window.location.reload(), 650);
    } catch (cause) {
      setPasswordMsg(cause instanceof Error ? cause.message : '修改失败');
    } finally {
      setPasswordBusy(false);
    }
  }

  async function submitLogout() {
    if (logoutBusy) return;
    setLogoutMsg('');
    setLogoutBusy(true);
    try {
      if (onLogout) {
        await onLogout();
        onClose();
        return;
      }
      await api.logout();
      window.location.reload();
    } catch (cause) {
      setLogoutMsg(cause instanceof Error ? cause.message : '退出登录失败');
    } finally {
      setLogoutBusy(false);
    }
  }

  const styleOptions = REPLY_STYLES.some(item => item.value === prefs.reply_style)
    ? REPLY_STYLES
    : [...REPLY_STYLES, { value: prefs.reply_style, label: '自定义' }];

  return createPortal(
    <div className="modal-backdrop profile-backdrop" onPointerDown={event => {
      if (event.target === event.currentTarget && !(tab === 'logout' && logoutBusy)) onClose();
    }}>
      <section ref={panelRef} className="profile-modal settings-dialog" role="dialog" aria-modal="true" aria-label="设置">
        <header>
          <strong>设置</strong>
          <button type="button" className="icon-button" onClick={onClose} disabled={tab === 'logout' && logoutBusy} aria-label="关闭设置" title="关闭"><X size={19} /></button>
        </header>
        <div className="settings-dialog__body">
          <nav className="settings-dialog__nav" aria-label="设置分类">
            <button type="button" className={tab === 'personal' ? 'is-active' : ''} onClick={() => setTab('personal')}><SlidersHorizontal size={16} aria-hidden="true" />个性化</button>
            <button type="button" className={tab === 'account' ? 'is-active' : ''} onClick={() => setTab('account')}><UserRound size={16} aria-hidden="true" />账号与安全</button>
            <button type="button" className={tab === 'files' ? 'is-active' : ''} onClick={() => setTab('files')}><Cloud size={16} aria-hidden="true" />云文件</button>
            <button type="button" className={tab === 'skills' ? 'is-active' : ''} onClick={() => setTab('skills')}><Puzzle size={16} aria-hidden="true" />技能</button>
            <button type="button" className={tab === 'themes' ? 'is-active' : ''} onClick={() => setTab('themes')}><Palette size={16} aria-hidden="true" />主题</button>
            {user.is_admin && <button type="button" className={tab === 'monitor' ? 'is-active' : ''} onClick={() => setTab('monitor')}><Activity size={16} aria-hidden="true" />监控</button>}
            <button type="button" className={`settings-dialog__logout${tab === 'logout' ? ' is-active' : ''}`} onClick={() => setTab('logout')}><LogOut size={16} aria-hidden="true" />退出登录</button>
          </nav>
          <div className="settings-dialog__content">
            {tab === 'personal' ? <form className="settings-personal" onSubmit={savePreferences}>
              <section className="settings-card">
                <div className="settings-card__row">
                  <div><strong>Chat Lite 对你的称呼</strong><p>希望助手怎么称呼你。</p></div>
                  <div className="settings-card__control">
                    <input ref={nicknameRef} type="text" maxLength={60} placeholder="暂无内容，点击编辑添加" value={prefs.user_nickname} onChange={event => setField('user_nickname', event.target.value)} aria-label="对你的称呼" />
                    <button type="button" className="settings-card__edit" onClick={() => nicknameRef.current?.focus()}>编辑</button>
                  </div>
                </div>
                <div className="settings-card__row">
                  <div><strong>Chat Lite 的名字</strong><p>给助手起个名字。</p></div>
                  <div className="settings-card__control">
                    <input ref={assistantNameRef} type="text" maxLength={60} placeholder="暂无内容，点击编辑添加" value={prefs.assistant_name} onChange={event => setField('assistant_name', event.target.value)} aria-label="助手的名字" />
                    <button type="button" className="settings-card__edit" onClick={() => assistantNameRef.current?.focus()}>编辑</button>
                  </div>
                </div>
              </section>

              <section className="settings-card">
                <div className="settings-card__row">
                  <div><strong>回复风格</strong><p>选择 Chat Lite 回复的默认语气。</p></div>
                  <select className="settings-card__select" value={prefs.reply_style} onChange={event => setField('reply_style', event.target.value)} aria-label="回复风格">
                    {styleOptions.map(option => <option key={option.label} value={option.value}>{option.label}</option>)}
                  </select>
                </div>
              </section>

              <section className="settings-card">
                <div className="settings-card__head">
                  <div><strong>给 Chat Lite 的指令</strong><p>写下你希望 Chat Lite 一直遵守的要求，之后每次对话和任务都会默认生效。</p></div>
                  <button type="button" className="settings-card__edit" onClick={() => instructionsRef.current?.focus()}>编辑</button>
                </div>
                <textarea ref={instructionsRef} maxLength={8000} rows={5} placeholder="例如：回答尽量简洁，先给结论" value={prefs.instructions} onChange={event => setField('instructions', event.target.value)} aria-label="给助手的指令" />
              </section>

              <section className="settings-card">
                <div className="settings-card__head">
                  <div><strong>人设设定</strong><p>设定 Chat Lite 的身份、性格与表达风格，对所有回复生效。</p></div>
                  <button type="button" className="settings-card__edit" onClick={() => personaRef.current?.focus()}>编辑</button>
                </div>
                <textarea ref={personaRef} maxLength={8000} rows={5} placeholder="例如：你是一位耐心的技术搭档，回答务实、有条理" value={prefs.persona} onChange={event => setField('persona', event.target.value)} aria-label="人设设定" />
              </section>

              <div className="settings-personal__actions">
                {prefsMsg && <span className={prefsMsg.ok ? 'hint' : 'error'} role="status">{prefsMsg.text}</span>}
                <button type="button" className="secondary" disabled={prefsBusy || !prefsLoaded} onClick={() => { setPrefs(EMPTY_PREFS); setPrefsMsg({ text: '已清空，点击保存生效', ok: true }); }}>恢复默认</button>
                <button type="submit" disabled={prefsBusy || !prefsLoaded}>{prefsBusy ? '保存中' : '保存设置'}</button>
              </div>
            </form> : tab === 'account' ? <div className="settings-account">
              <section className="settings-card">
                <h3>更改头像</h3>
                <form onSubmit={submitAvatar}>
                  <label className="avatar-drop">
                    {avatarFile ? <span>{avatarFile.name}</span> : <span>选择图片，不能超过 5MB</span>}
                    <input type="file" accept="image/jpeg,image/png,image/webp" onChange={(event: ChangeEvent<HTMLInputElement>) => setAvatarFile(event.target.files?.[0] || null)} />
                  </label>
                  {avatarMsg && <div className={avatarMsg === '修改成功' ? 'hint' : 'error'}>{avatarMsg}</div>}
                  <button type="submit" disabled={avatarBusy}>{avatarBusy ? '提交中' : '提交'}</button>
                </form>
              </section>
              <section className="settings-card">
                <h3>更改密码</h3>
                <form onSubmit={submitPassword}>
                  <p className="password-email-note">验证码将发送到 <strong>{user.email}</strong></p>
                  <div className="password-code-row"><label className="auth-field"><span>邮箱验证码</span><input inputMode="numeric" autoComplete="one-time-code" maxLength={6} placeholder="6 位验证码" value={passwordCode} onChange={event => setPasswordCode(event.target.value.replace(/\D/g, '').slice(0, 6))} /></label><button type="button" onClick={() => { void sendPasswordCode(); }} disabled={passwordCodeSending || passwordCooldown > 0}>{passwordCodeSending ? '发送中' : passwordCooldown > 0 ? `${passwordCooldown}s` : '发送验证码'}</button></div>
                  <label className="auth-field"><span>新密码</span><input type="password" autoComplete="new-password" placeholder="密码至少 8 位" value={newPassword} onChange={event => setNewPassword(event.target.value)} /></label>
                  <label className="auth-field"><span>确认新密码</span><input type="password" autoComplete="new-password" placeholder="再次输入新密码" value={confirmPassword} onChange={event => setConfirmPassword(event.target.value)} /></label>
                  {passwordMismatch && <div className="error">两次新密码不一致</div>}
                  {passwordMsg && <div className={passwordMsg === '修改成功' ? 'hint' : 'error'}>{passwordMsg}</div>}
                  <button type="submit" disabled={passwordBusy || passwordCodeSending || passwordMismatch}>{passwordBusy ? '修改中' : '提交'}</button>
                </form>
              </section>
            </div> : tab === 'files' ? <Suspense fallback={tabFallback}><CloudFilesDialog onOpenFile={onOpenFile ? file => { onOpenFile(file); onClose(); } : undefined} /></Suspense> : tab === 'skills' ? <Suspense fallback={tabFallback}><SkillsPanel isAdmin={Boolean(user.is_admin)} /></Suspense> : tab === 'themes' ? <Suspense fallback={tabFallback}><ThemesPanel isAdmin={Boolean(user.is_admin)} /></Suspense> : tab === 'monitor' ? <Suspense fallback={tabFallback}><AdminMonitorPanel currentEmail={user.email} /></Suspense> : <div className="logout-confirm">
              <p>确定退出当前账号吗？你的会话工作区和文件会保留。</p>
              {logoutMsg && <div className="error" role="alert">{logoutMsg}</div>}
              <div className="logout-confirm__actions"><button type="button" className="secondary" onClick={() => setTab('personal')} disabled={logoutBusy}>取消</button><button type="button" className="danger-button" onClick={() => { void submitLogout(); }} disabled={logoutBusy}>{logoutBusy ? '退出中' : '确认退出'}</button></div>
            </div>}
          </div>
        </div>
      </section>
    </div>,
    document.body
  );
}
