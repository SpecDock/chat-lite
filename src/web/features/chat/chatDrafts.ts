import type { AttachmentDTO, MessageSkillRef } from '../../shared/types';

export type DraftBlock = { t: 'text'; v: string } | { t: 'skill'; id: string; name: string };

const DRAFT_PREFIX = 'chat-lite:draft:';
const PENDING_PREFIX = 'chat-lite:pending:';

function draftKey(userId: string, conversationKey: string) {
  return `${DRAFT_PREFIX}${userId}:${conversationKey}`;
}

function pendingKey(userId: string, conversationKey: string) {
  return `${PENDING_PREFIX}${userId}:${conversationKey}`;
}

function storage(): Storage | null {
  try {
    return window.localStorage;
  } catch {
    return null;
  }
}

function sanitizeBlocks(value: unknown): DraftBlock[] {
  if (!Array.isArray(value)) return [];
  const blocks: DraftBlock[] = [];
  for (const item of value) {
    if (!item || typeof item !== 'object') continue;
    const record = item as Record<string, unknown>;
    if (record.t === 'skill' && typeof record.id === 'string' && typeof record.name === 'string' && record.id && record.name) {
      blocks.push({ t: 'skill', id: record.id, name: record.name });
    } else if (record.t === 'text' && typeof record.v === 'string' && record.v) {
      const last = blocks[blocks.length - 1];
      if (last && last.t === 'text') last.v += record.v;
      else blocks.push({ t: 'text', v: record.v });
    }
  }
  return blocks;
}

export function isDraftEmpty(blocks: readonly DraftBlock[]) {
  return !blocks.some(block => block.t === 'skill' || block.v.trim().length > 0);
}

export function readDraft(userId: string, conversationKey: string): DraftBlock[] {
  const store = storage();
  if (!store || !userId || !conversationKey) return [];
  try {
    const raw = store.getItem(draftKey(userId, conversationKey));
    if (!raw) return [];
    const parsed = JSON.parse(raw) as { blocks?: unknown };
    return sanitizeBlocks(parsed?.blocks);
  } catch {
    return [];
  }
}

export function writeDraft(userId: string, conversationKey: string, blocks: readonly DraftBlock[]) {
  const store = storage();
  if (!store || !userId || !conversationKey) return;
  try {
    if (isDraftEmpty(blocks)) store.removeItem(draftKey(userId, conversationKey));
    else store.setItem(draftKey(userId, conversationKey), JSON.stringify({ blocks, updatedAt: Date.now() }));
  } catch {
    /* ignore quota or unavailable storage */
  }
}

export function removeDraft(userId: string, conversationKey: string) {
  const store = storage();
  if (!store || !userId || !conversationKey) return;
  try { store.removeItem(draftKey(userId, conversationKey)); } catch { /* ignore */ }
}

export function moveDraft(userId: string, fromKey: string, toKey: string) {
  if (!userId || fromKey === toKey) return;
  const store = storage();
  if (!store) return;
  try {
    const from = draftKey(userId, fromKey);
    const to = draftKey(userId, toKey);
    const value = store.getItem(from);
    if (value !== null) {
      store.setItem(to, value);
      store.removeItem(from);
    }
  } catch { /* ignore */ }
}

export function draftBlocksFromText(text: string, skills?: readonly MessageSkillRef[]): DraftBlock[] {
  const blocks: DraftBlock[] = [];
  (skills || []).forEach((skill, index) => {
    if (index > 0) blocks.push({ t: 'text', v: ' ' });
    blocks.push({ t: 'skill', id: skill.id, name: skill.name });
  });
  if (text) {
    if (blocks.length > 0) blocks.push({ t: 'text', v: ' ' });
    blocks.push({ t: 'text', v: text });
  }
  return blocks;
}

function sanitizeAttachments(value: unknown): AttachmentDTO[] {
  if (!Array.isArray(value)) return [];
  const out: AttachmentDTO[] = [];
  for (const item of value) {
    if (!item || typeof item !== 'object') continue;
    const record = item as Record<string, unknown>;
    if (typeof record.id === 'string' && record.id && typeof record.public_path === 'string' && record.public_path) {
      out.push({
        id: record.id,
        original_name: typeof record.original_name === 'string' ? record.original_name : record.id,
        public_path: record.public_path,
        mime_type: typeof record.mime_type === 'string' ? record.mime_type : 'application/octet-stream',
        size: typeof record.size === 'number' ? record.size : 0,
        created_at: typeof record.created_at === 'string' ? record.created_at : '',
      });
    }
  }
  return out;
}

export function readAllPending(userId: string): Record<string, AttachmentDTO[]> {
  const store = storage();
  if (!store || !userId) return {};
  const prefix = `${PENDING_PREFIX}${userId}:`;
  const out: Record<string, AttachmentDTO[]> = {};
  try {
    for (let index = store.length - 1; index >= 0; index -= 1) {
      const key = store.key(index);
      if (!key || !key.startsWith(prefix)) continue;
      const conversationKey = key.slice(prefix.length);
      if (!conversationKey) continue;
      const raw = store.getItem(key);
      if (!raw) continue;
      const parsed = JSON.parse(raw) as { attachments?: unknown };
      const attachments = sanitizeAttachments(parsed?.attachments);
      if (attachments.length) out[conversationKey] = attachments;
    }
  } catch {
    return out;
  }
  return out;
}

export function saveAllPending(userId: string, map: Record<string, AttachmentDTO[]>) {
  const store = storage();
  if (!store || !userId) return;
  const prefix = `${PENDING_PREFIX}${userId}:`;
  try {
    const existing: string[] = [];
    for (let index = 0; index < store.length; index += 1) {
      const key = store.key(index);
      if (key && key.startsWith(prefix)) existing.push(key);
    }
    for (const key of existing) store.removeItem(key);
    for (const [conversationKey, attachments] of Object.entries(map)) {
      if (!conversationKey || !attachments || attachments.length === 0) continue;
      store.setItem(pendingKey(userId, conversationKey), JSON.stringify({ attachments }));
    }
  } catch {
    /* ignore quota or unavailable storage */
  }
}
