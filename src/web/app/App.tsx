import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import type { UserDTO } from '../shared/types';
import { api } from '../shared/api/client';
import DownloadToaster from '../shared/DownloadToaster';
import { applyCachedTheme, refreshActiveTheme } from '../features/theme/themeRuntime';
import './appStates.css';

// 首屏只加载路由壳与必要代码；登录、聊天、分享页按需加载。
const LoginPage = lazy(() => import('../features/auth/LoginPage'));
const RegisterPage = lazy(() => import('../features/auth/RegisterPage'));
const ChatPage = lazy(() => import('../features/chat/ChatPage'));
const SharedConversationPage = lazy(() => import('../features/share/SharedConversationPage'));

const THEME_FOCUS_REFRESH_MS = 15000;
const loadingNode = <div className="center app-loading" role="status">加载中...</div>;

function readSharedToken() {
  if (typeof window === 'undefined') return undefined;
  return /^\/share\/([^/]+)\/?$/.exec(window.location.pathname)?.[1];
}

export default function App() {
  const sharedToken = readSharedToken();
  const [user, setUser] = useState<UserDTO | null>(null);
  const [loading, setLoading] = useState(!sharedToken);
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [entry, setEntry] = useState<'resume' | 'login'>('resume');
  const lastThemeRefreshRef = useRef(0);

  useEffect(() => {
    if (sharedToken) return;
    let active = true;
    api.me()
      .then(r => { if (active) setUser(r.user); })
      .catch(() => { if (active) setUser(null); })
      .finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [sharedToken]);

  useEffect(() => {
    if (!user || sharedToken) return;
    lastThemeRefreshRef.current = Date.now();
    void refreshActiveTheme();
    const refresh = (force: boolean) => {
      if (!force) {
        if (document.visibilityState !== 'visible') return;
        const now = Date.now();
        if (now - lastThemeRefreshRef.current < THEME_FOCUS_REFRESH_MS) return;
        lastThemeRefreshRef.current = now;
      }
      void refreshActiveTheme();
    };
    const onEvent = () => refresh(true);
    const onFocus = () => refresh(false);
    const onVisibility = () => { if (document.visibilityState === 'visible') refresh(false); };
    window.addEventListener('chat-lite-themes-refresh', onEvent);
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.removeEventListener('chat-lite-themes-refresh', onEvent);
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [user, sharedToken]);

  if (sharedToken) {
    return <Suspense fallback={loadingNode}><SharedConversationPage token={decodeURIComponent(sharedToken)} /></Suspense>;
  }
  if (loading) return loadingNode;
  return <Suspense fallback={loadingNode}>
    {!user && mode === 'register'
      ? <RegisterPage onRegistered={u => { setEntry('login'); setUser(u); }} onLogin={() => setMode('login')} />
      : !user
        ? <LoginPage onLogin={u => { setEntry('login'); setUser(u); }} onRegister={() => setMode('register')} />
        : <>
          <ChatPage user={user} initialScroll={entry === 'login' ? 'bottom' : 'restore'} onLogout={async () => { await api.logout(); try { window.localStorage.removeItem('chat-lite:theme'); } catch { /* ignore */ } applyCachedTheme(); setEntry('resume'); setUser(null); }} />
          <DownloadToaster />
        </>}
  </Suspense>;
}
