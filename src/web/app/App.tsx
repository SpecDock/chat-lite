import { useEffect, useState } from 'react';
import type { UserDTO } from '../shared/types';
import { api } from '../shared/api/client';
import LoginPage from '../features/auth/LoginPage';
import RegisterPage from '../features/auth/RegisterPage';
import ChatPage from '../features/chat/ChatPage';
import SharedConversationPage from '../features/share/SharedConversationPage';
import DownloadToaster from '../shared/DownloadToaster';
import { applyCachedTheme, refreshActiveTheme } from '../features/theme/themeRuntime';
import './appStates.css';

export default function App() {
  const [user, setUser] = useState<UserDTO | null>(null);
  const [loading, setLoading] = useState(true);
  const [mode, setMode] = useState<'login' | 'register'>('login');
  const [entry, setEntry] = useState<'resume' | 'login'>('resume');
  useEffect(() => { api.me().then(r => setUser(r.user)).catch(() => setUser(null)).finally(() => setLoading(false)); }, []);
  useEffect(() => {
    if (!user) return;
    void refreshActiveTheme();
    const refresh = () => { void refreshActiveTheme(); };
    window.addEventListener('chat-lite-themes-refresh', refresh);
    window.addEventListener('focus', refresh);
    return () => {
      window.removeEventListener('chat-lite-themes-refresh', refresh);
      window.removeEventListener('focus', refresh);
    };
  }, [user]);
  const sharedToken = typeof window !== 'undefined' ? /^\/share\/([^/]+)\/?$/.exec(window.location.pathname)?.[1] : undefined;
  if (sharedToken) return <SharedConversationPage token={decodeURIComponent(sharedToken)} />;
  if (loading) return <div className="center app-loading" role="status">加载中...</div>;
  if (!user && mode === 'register') return <RegisterPage onRegistered={u => { setEntry('login'); setUser(u); }} onLogin={() => setMode('login')} />;
  if (!user) return <LoginPage onLogin={u => { setEntry('login'); setUser(u); }} onRegister={() => setMode('register')} />;
  return <>
    <ChatPage user={user} initialScroll={entry === 'login' ? 'bottom' : 'restore'} onLogout={async () => { await api.logout(); try { window.localStorage.removeItem('chat-lite:theme'); } catch { /* ignore */ } applyCachedTheme(); setEntry('resume'); setUser(null); }} />
    <DownloadToaster />
  </>;
}
