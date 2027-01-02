import type { ArtifactDTO, AttachmentDTO, ChoiceAnswerItemDTO, ChoiceRequestDTO, ContextUsage, ConversationDTO, ConversationShareDTO, ExecutionCardDTO, MessageDTO, MonitorPayload, PersonalizationDTO, SearchMessagesResponseDTO, SharedConversationDTO, SkillDTO, SkillPayload, ThemeDTO, ThemePayload, ThemeVersionDTO, UsageDTO, UserDTO, WorkspaceFilesDTO } from '../types';

async function parse<T>(res: Response): Promise<T> {
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data as T;
}

export class StudioApiError extends Error {
  readonly status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = 'StudioApiError';
    this.status = status;
  }
}

function studioErrorMessage(data: unknown, status: number) {
  if (data && typeof data === 'object' && 'error' in data && typeof data.error === 'string' && data.error) return data.error;
  return `HTTP ${status}`;
}

async function parseStudio(res: Response): Promise<unknown> {
  const data: unknown = await res.json().catch(() => ({}));
  if (res.status === 409) throw new StudioApiError('当前已有 6 张图片正在生成，请等完成后再试。', 409);
  if (!res.ok) throw new StudioApiError(studioErrorMessage(data, res.status), res.status);
  return data;
}

export function buildSearchMessagesUrl(q: string, offset: number) {
  const params = new URLSearchParams({ q, offset: String(offset), limit: '30' });
  return `/api/search/messages?${params.toString()}`;
}

function requireConversationId(id: string | undefined): string {
  if (!id || !/^conv_[A-Za-z0-9_-]{24}$/.test(id)) throw new Error('请先创建会话');
  return id;
}

export const api = {
  me: () => fetch('/api/auth/me', { credentials: 'include' }).then(r => parse<{ user: UserDTO }>(r)),
  sendCode: (email: string, inviteCode: string) => fetch('/api/auth/send-code', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ email, inviteCode }) }).then(r => parse<{ ok: boolean }>(r)),
  register: (body: { email: string; password: string; code: string; inviteCode: string }) => fetch('/api/auth/register', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ user: UserDTO }>(r)),
  login: (email: string, password: string) => fetch('/api/auth/login', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ email, password }) }).then(r => parse<{ user: UserDTO }>(r)),
  passwordCaptcha: () => fetch('/api/auth/password-captcha', { credentials: 'include' }).then(r => parse<{ challengeId: string; expression: string }>(r)),
  sendPasswordResetCode: (body: { email: string; challengeId: string; captchaAnswer: number }) => fetch('/api/auth/password/send-code', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean }>(r)),
  resetPassword: (body: { email: string; code: string; newPassword: string; confirmPassword: string }) => fetch('/api/auth/password/reset', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean }>(r)),
  logout: () => fetch('/api/auth/logout', { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  updateAvatar: (file: File) => { const fd = new FormData(); fd.append('avatar', file); return fetch('/api/profile/avatar', { method: 'POST', credentials: 'include', body: fd }).then(r => parse<{ ok: boolean; user: UserDTO }>(r)); },
  sendPasswordChangeCode: () => fetch('/api/profile/password/send-code', { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  changePassword: (body: { code: string; newPassword: string; confirmPassword: string }) => fetch('/api/profile/password', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean }>(r)),
  getPreferences: () => fetch('/api/profile/preferences', { credentials: 'include' }).then(r => parse<{ preferences: PersonalizationDTO }>(r)),
  savePreferences: (preferences: PersonalizationDTO) => fetch('/api/profile/preferences', { method: 'PUT', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(preferences) }).then(r => parse<{ ok: boolean; preferences: PersonalizationDTO }>(r)),
  listConversations: () => fetch('/api/conversations', { credentials: 'include' }).then(r => parse<{ conversations: ConversationDTO[] }>(r)),
  createConversation: (title = '新会话') => fetch('/api/conversations', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ title }) }).then(r => parse<{ conversation: ConversationDTO }>(r)),
  pinConversation: (id: string, pinned: boolean) => fetch(`/api/conversations/${id}`, { method: 'PATCH', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ pinned }) }).then(r => parse<{ conversation: ConversationDTO }>(r)),
  renameConversation: (id: string, title: string) => fetch(`/api/conversations/${id}`, { method: 'PATCH', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ title }) }).then(r => parse<{ conversation: ConversationDTO }>(r)),
  deleteConversation: (id: string) => fetch(`/api/conversations/${id}`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  stopGeneration: (id: string) => fetch(`/api/conversations/${id}/stop`, { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  answerConversationChoice: (conversationId: string, questionId: string, body: { action: 'submit' | 'cancel'; answers?: ChoiceAnswerItemDTO[] }) => fetch(`/api/conversations/${conversationId}/questions/${questionId}/answer`, { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json', 'X-Conversation-ID': conversationId }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean }>(r)),
  contextUsage: (id: string, signal: AbortSignal) => fetch(`/api/conversations/${id}/context-usage`, { credentials: 'include', cache: 'no-store', signal }).then(r => parse<{ contextUsage: ContextUsage | null }>(r)),
  deleteMessage: (conversationId: string, userMessageId: string) => fetch(`/api/conversations/${conversationId}/messages/${userMessageId}`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean; conversationDeleted: boolean }>(r)),
  conversationShare: (id: string) => fetch(`/api/conversations/${id}/share`, { credentials: 'include', cache: 'no-store' }).then(r => parse<ConversationShareDTO>(r)),
  enableConversationShare: (id: string) => fetch(`/api/conversations/${id}/share`, { method: 'POST', credentials: 'include' }).then(r => parse<ConversationShareDTO>(r)),
  disableConversationShare: (id: string) => fetch(`/api/conversations/${id}/share`, { method: 'DELETE', credentials: 'include' }).then(r => parse<ConversationShareDTO>(r)),
  sharedConversation: (token: string, signal?: AbortSignal) => fetch(`/api/shared/${encodeURIComponent(token)}`, { cache: 'no-store', signal }).then(r => parse<SharedConversationDTO>(r)),
  messages: (id: string, cursor?: { around?: string; before?: string; after?: string }) => {
    const params = new URLSearchParams();
    if (cursor?.around) params.set('around', cursor.around);
    if (cursor?.before) params.set('before', cursor.before);
    if (cursor?.after) params.set('after', cursor.after);
    const query = params.toString();
    return fetch(`/api/conversations/${id}/messages${query ? `?${query}` : ''}`, { credentials: 'include' }).then(r => parse<{ messages: MessageDTO[]; hasOlder: boolean; hasNewer: boolean }>(r));
  },
  workspace: (id: string) => fetch(`/api/conversations/${id}/workspace`, { credentials: 'include' }).then(r => parse<{ workspace: WorkspaceFilesDTO }>(r)),
  searchMessages: (q: string, offset: number, signal?: AbortSignal) => fetch(buildSearchMessagesUrl(q, offset), { credentials: 'include', signal }).then(r => parse<SearchMessagesResponseDTO>(r)),
  upload: (file: File, conversationId?: string) => { const id = requireConversationId(conversationId); const fd = new FormData(); fd.append('file', file); fd.append('conversationId', id); return fetch('/api/upload', { method: 'POST', credentials: 'include', headers: { 'X-Conversation-ID': id }, body: fd }).then(r => parse<{ attachment: AttachmentDTO }>(r)); },
  usage: () => fetch('/api/usage', { credentials: 'include' }).then(r => parse<UsageDTO>(r)),
  cloudFiles: () => fetch('/api/cloud-files', { credentials: 'include' }).then(r => parse<{ used: number; limit: number; files: { id: string; name: string; mimeType: string; size: number; createdAt: string; kind: string; url: string; downloadUrl: string; preview: boolean }[] }>(r)),
  listStudioImages: (params?: { limit?: number; before?: string; status?: string; q?: string; pinned?: boolean }) => {
    const query = new URLSearchParams();
    if (params?.limit) query.set('limit', String(params.limit));
    if (params?.before) query.set('before', params.before);
    if (params?.status) query.set('status', params.status);
    if (params?.q) query.set('q', params.q);
    if (params?.pinned) query.set('pinned', 'true');
    const qs = query.toString();
    return fetch(`/api/studio/images${qs ? `?${qs}` : ''}`, { credentials: 'include' }).then(parseStudio);
  },
  toggleStudioPin: (id: string, pinned: boolean) => fetch(`/api/studio/images/${encodeURIComponent(id)}`, { method: 'PATCH', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ pinned }) }).then(parseStudio),
  createStudioImage: (input: { prompt: string; aspectRatio: string; quality: string; style: string; images: File[]; sourceId?: string }) => {
    const body = new FormData();
    body.append('prompt', input.prompt);
    body.append('aspectRatio', input.aspectRatio);
    body.append('quality', input.quality);
    body.append('style', input.style);
    if (input.sourceId) body.append('sourceId', input.sourceId);
    for (const image of input.images) body.append('images', image);
    return fetch('/api/studio/images', { method: 'POST', credentials: 'include', body }).then(parseStudio);
  },
  deleteStudioImage: (id: string) => fetch(`/api/studio/images/${encodeURIComponent(id)}`, { method: 'DELETE', credentials: 'include' }).then(parseStudio),
  skills: () => fetch('/api/skills', { credentials: 'include', cache: 'no-store' }).then(r => parse<SkillPayload>(r)),
  skillDetail: (id: string, version?: number) => fetch(`/api/skills/${encodeURIComponent(id)}${version ? `?version=${version}` : ''}`, { credentials: 'include', cache: 'no-store' }).then(r => parse<{ skill: SkillDTO }>(r)),
  createSkill: (body: { name: string; description: string; instructions: string }) => fetch('/api/skills', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean; id: string; skill: SkillDTO }>(r)),
  updateSkill: (id: string, body: { name: string; description: string; instructions: string }) => fetch(`/api/skills/${encodeURIComponent(id)}`, { method: 'PUT', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean; skill: SkillDTO }>(r)),
  deleteSkill: (id: string) => fetch(`/api/skills/${encodeURIComponent(id)}`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  installSkill: (id: string, version?: number) => fetch(`/api/skills/${encodeURIComponent(id)}/install`, { method: 'POST', credentials: 'include', headers: version ? { 'content-type': 'application/json' } : undefined, body: version ? JSON.stringify({ version }) : undefined }).then(r => parse<{ ok: boolean; version?: number }>(r)),
  uninstallSkill: (id: string) => fetch(`/api/skills/${encodeURIComponent(id)}/install`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  toggleSkill: (id: string, enabled: boolean) => fetch(`/api/skills/${encodeURIComponent(id)}/install`, { method: 'PATCH', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ enabled }) }).then(r => parse<{ ok: boolean }>(r)),
  publishSkill: (id: string, authorName: string) => fetch(`/api/skills/${encodeURIComponent(id)}/publish`, { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ authorName }) }).then(r => parse<{ ok: boolean }>(r)),
  unpublishSkill: (id: string) => fetch(`/api/skills/${encodeURIComponent(id)}/unpublish`, { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  themes: () => fetch('/api/themes', { credentials: 'include', cache: 'no-store' }).then(r => parse<ThemePayload>(r)),
  themeDetail: (id: string, version?: number) => fetch(`/api/themes/${encodeURIComponent(id)}${version ? `?version=${version}` : ''}`, { credentials: 'include', cache: 'no-store' }).then(r => parse<{ theme: ThemeDTO; versions: ThemeVersionDTO[] }>(r)),
  activeTheme: () => fetch('/api/themes/active', { credentials: 'include', cache: 'no-store' }).then(r => parse<{ theme: ThemeDTO }>(r)),
  createTheme: (body: { name: string; scheme: 'light' | 'dark'; tokens: Record<string, string>; version?: number }) => fetch('/api/themes', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean; id: string; theme: ThemeDTO }>(r)),
  importTheme: (body: { version?: number; name: string; scheme: 'light' | 'dark'; tokens: Record<string, string> }) => fetch('/api/themes/import', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean; id: string; theme: ThemeDTO }>(r)),
  updateTheme: (id: string, body: { name?: string; scheme?: 'light' | 'dark'; tokens?: Record<string, string> }) => fetch(`/api/themes/${encodeURIComponent(id)}`, { method: 'PUT', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) }).then(r => parse<{ ok: boolean; theme: ThemeDTO }>(r)),
  deleteTheme: (id: string) => fetch(`/api/themes/${encodeURIComponent(id)}`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  applyTheme: (id: string, version?: number) => fetch(`/api/themes/${encodeURIComponent(id)}/apply`, { method: 'POST', credentials: 'include', headers: version ? { 'content-type': 'application/json' } : undefined, body: version ? JSON.stringify({ version }) : undefined }).then(r => parse<{ ok: boolean; version?: number }>(r)),
  removeAppliedTheme: (id: string) => fetch(`/api/themes/${encodeURIComponent(id)}/apply`, { method: 'DELETE', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  publishTheme: (id: string, authorName: string) => fetch(`/api/themes/${encodeURIComponent(id)}/publish`, { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ authorName }) }).then(r => parse<{ ok: boolean }>(r)),
  unpublishTheme: (id: string) => fetch(`/api/themes/${encodeURIComponent(id)}/unpublish`, { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  adminMonitor: (signal?: AbortSignal) => fetch('/api/admin/monitor', { credentials: 'include', cache: 'no-store', signal }).then(r => parse<MonitorPayload>(r)),
  adminUnpublishTheme: (id: string) => fetch(`/api/admin/themes/${encodeURIComponent(id)}/unpublish`, { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r)),
  adminUnpublishSkill: (id: string) => fetch(`/api/admin/skills/${encodeURIComponent(id)}/unpublish`, { method: 'POST', credentials: 'include' }).then(r => parse<{ ok: boolean }>(r))
};

export type ChatStreamData = Partial<ExecutionCardDTO> & {
  conversationId?: string;
  userMessageId?: string;
  messageId?: string;
  turnId?: string;
  mode?: 'replace' | 'append';
  text?: string;
  error?: string;
  ok?: boolean;
};

type ChatStreamEvent = [event: 'context_usage', data: ContextUsage]
  | [event: 'choice_request', data: ChoiceRequestDTO]
  | [event: 'artifact', data: ArtifactDTO]
  | [event: 'meta' | 'think' | 'delta' | 'execution' | 'done' | 'cancelled' | 'error', data: ChatStreamData];

export function reasoningEffort() {
  try {
    const saved = localStorage.getItem('chat-lite:reasoning-effort');
    if (saved === 'low' || saved === 'high' || saved === 'max') return saved;
  } catch { /* ignore unavailable storage */ }
  return 'high';
}

export async function streamChat(conversationId: string | undefined, message: string, attachmentIds: string[], skillIds: string[], effort: ReturnType<typeof reasoningEffort>, onEvent: (...event: ChatStreamEvent) => void, signal?: AbortSignal, editUserMessageId?: string) {
  conversationId = requireConversationId(conversationId);
  const body = { conversationId, content: message, attachmentIds, skillIds, reasoningEffort: effort, ...(editUserMessageId ? { editUserMessageId } : {}) };
  const res = await fetch('/api/chat', { method: 'POST', credentials: 'include', headers: { 'content-type': 'application/json', 'X-Conversation-ID': conversationId }, body: JSON.stringify(body), signal });
  if (!res.ok || !res.body) throw new Error((await res.json().catch(() => ({}))).error || '发送失败');
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  while (true) {
    const { done, value } = await reader.read();
    if (done) break;
    buf += decoder.decode(value, { stream: true });
    const parts = buf.split('\n\n');
    buf = parts.pop() || '';
    for (const part of parts) {
      const event = part.match(/^event: (.+)$/m)?.[1] || 'message';
      const data = JSON.parse(part.match(/^data: (.+)$/m)?.[1] || '{}');
      switch (event) {
        case 'context_usage':
          onEvent(event, data);
          break;
        case 'choice_request':
        case 'artifact':
        case 'meta':
        case 'think':
        case 'delta':
        case 'execution':
        case 'done':
        case 'cancelled':
        case 'error':
          onEvent(event, data);
      }
    }
  }
}
