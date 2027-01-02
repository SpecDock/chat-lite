import { memo, useCallback, useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { api, reasoningEffort } from '../../shared/api/client';
import { gsap } from 'gsap';
import { Check, ChevronDown, FileText, FolderOpen, X } from 'lucide-react';
import { FileTypeIcon } from '../messages/fileTypeIcon';
import type { AttachmentDTO, MessageSkillRef } from '../../shared/types';
import { UPLOAD_DESCRIPTION } from '../../shared/upload-types';
import ComposerPlusMenu, { type ComposerSkillOption } from './ComposerPlusMenu';
import ContextUsageIndicator from './ContextUsageIndicator';
import type { ContextUsageState } from './useContextUsage';
import { isDraftEmpty, readDraft, removeDraft, writeDraft, type DraftBlock } from './chatDrafts';
import './composer-skills.css';

function reducedMotion() {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

const effortOptions = ['low', 'high', 'max'] as const;

function EffortMeter({ level }: { level: number }) {
  return <span className="reasoning-effort__meter" aria-hidden="true">
    {[1, 2, 3].map(bar => <span key={bar} className={bar <= level ? 'is-active' : undefined} />)}
  </span>;
}

function ReasoningEffortSelect() {
  const [effort, setEffort] = useState(reasoningEffort);
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(0);
  const [position, setPosition] = useState<{ left: number; top: number; width: number; maxHeight: number } | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const listId = useId();
  const selectedIndex = effortOptions.findIndex(option => option === effort);
  const close = () => { setOpen(false); triggerRef.current?.focus({ preventScroll: true }); };
  const choose = (index: number) => {
    const next = effortOptions[index];
    setEffort(next);
    try { localStorage.setItem('chat-lite:reasoning-effort', next); } catch { /* ignore unavailable storage */ }
    close();
  };
  const show = (index = selectedIndex) => {
    setActiveIndex(index);
    setPosition(null);
    setOpen(true);
  };

  useLayoutEffect(() => {
    if (!open) return;
    const trigger = triggerRef.current;
    const menu = menuRef.current;
    if (!trigger || !menu) return;
    const place = () => {
      const rect = trigger.getBoundingClientRect();
      const viewport = window.visualViewport;
      const leftEdge = (viewport?.offsetLeft ?? 0) + 8;
      const topEdge = (viewport?.offsetTop ?? 0) + 8;
      const rightEdge = leftEdge + (viewport?.width ?? window.innerWidth) - 16;
      const bottomEdge = topEdge + (viewport?.height ?? window.innerHeight) - 16;
      const width = Math.min(164, rightEdge - leftEdge);
      const height = menu.scrollHeight + 2;
      const above = Math.max(0, rect.top - topEdge - 8);
      const below = Math.max(0, bottomEdge - rect.bottom - 8);
      const upwards = above >= height || above >= below;
      const maxHeight = upwards ? above : below;
      setPosition({
        left: Math.max(leftEdge, Math.min(rect.right - width, rightEdge - width)),
        top: upwards ? rect.top - 8 - Math.min(height, maxHeight) : rect.bottom + 8,
        width,
        maxHeight,
      });
    };
    const dismiss = (event: Event) => {
      if (event.target instanceof Node && !trigger.contains(event.target) && !menu.contains(event.target)) setOpen(false);
    };
    place();
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(place) : null;
    observer?.observe(trigger);
    if (trigger.parentElement) observer?.observe(trigger.parentElement);
    window.addEventListener('resize', place);
    window.addEventListener('scroll', place, true);
    window.visualViewport?.addEventListener('resize', place);
    window.visualViewport?.addEventListener('scroll', place);
    document.addEventListener('pointerdown', dismiss);
    document.addEventListener('focusin', dismiss);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', place);
      window.removeEventListener('scroll', place, true);
      window.visualViewport?.removeEventListener('resize', place);
      window.visualViewport?.removeEventListener('scroll', place);
      document.removeEventListener('pointerdown', dismiss);
      document.removeEventListener('focusin', dismiss);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const menu = menuRef.current;
    const option = menu?.querySelector<HTMLElement>(`[data-index="${activeIndex}"]`);
    if (!menu || !option) return;
    const top = option.offsetTop;
    const bottom = top + option.offsetHeight;
    if (top < menu.scrollTop) menu.scrollTop = top;
    else if (bottom > menu.scrollTop + menu.clientHeight) menu.scrollTop = bottom - menu.clientHeight;
  }, [open, activeIndex]);

  return <>
    <button ref={triggerRef} type="button" className="reasoning-effort" role="combobox" aria-label={`Reasoning effort: ${effort}`} aria-haspopup="listbox" aria-expanded={open} aria-controls={open ? listId : undefined} aria-activedescendant={open ? `${listId}-${activeIndex}` : undefined}
      onClick={() => open ? close() : show()}
      onKeyDown={event => {
        const { key } = event;
        if (key === 'Tab') { setOpen(false); return; }
        if (key === 'Escape') {
          if (open) { event.preventDefault(); event.stopPropagation(); close(); }
          return;
        }
        if (!['ArrowDown', 'ArrowUp', 'Home', 'End', 'Enter', ' '].includes(key)) return;
        event.preventDefault();
        event.stopPropagation();
        if (key === 'Enter' || key === ' ') { if (open) choose(activeIndex); else show(); return; }
        const index = key === 'Home' ? 0 : key === 'End' ? effortOptions.length - 1
          : open ? Math.max(0, Math.min(effortOptions.length - 1, activeIndex + (key === 'ArrowDown' ? 1 : -1))) : selectedIndex;
        if (open) setActiveIndex(index); else show(index);
      }}>
      <EffortMeter level={selectedIndex + 1} />
      <span>{effort}</span>
      <ChevronDown className="reasoning-effort__chevron" size={12} aria-hidden="true" />
    </button>
    {open && createPortal(<div ref={menuRef} id={listId} className="reasoning-effort-menu" role="listbox" aria-label="Reasoning effort"
      style={{ ...position, visibility: position ? 'visible' : 'hidden' }}>
      {effortOptions.map((option, index) => <div key={option} id={`${listId}-${index}`} role="option" aria-selected={effort === option} data-index={index}
        className={`reasoning-effort-option${activeIndex === index ? ' is-active' : ''}`}
        onPointerMove={() => setActiveIndex(index)} onMouseDown={event => event.preventDefault()} onClick={() => choose(index)}>
        <EffortMeter level={index + 1} />
        <span>{option}</span>
        {effort === option && <Check size={15} strokeWidth={2} aria-hidden="true" />}
      </div>)}
    </div>, document.body)}
  </>;
}

const SKILL_TOKEN_CLASS = 'composer-skill-token';
const SKILL_ICON_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M14 2v4a2 2 0 0 0 2 2h4"/><path d="M10 9H8"/><path d="M16 13H8"/><path d="M16 17H8"/></svg>';

function createSkillToken(skill: MessageSkillRef): HTMLSpanElement {
  const token = document.createElement('span');
  token.className = SKILL_TOKEN_CLASS;
  token.contentEditable = 'false';
  token.dataset.skillId = skill.id;
  token.dataset.skillName = skill.name;
  token.title = skill.name;
  token.innerHTML = `${SKILL_ICON_SVG}<span class="composer-skill-token__slash" aria-hidden="true">/</span><span class="composer-skill-token__name"></span>`;
  const name = token.querySelector('.composer-skill-token__name');
  if (name) name.textContent = skill.name;
  return token;
}

function findSkillToken(root: HTMLElement, id: string): HTMLElement | null {
  return Array.from(root.querySelectorAll<HTMLElement>('.' + SKILL_TOKEN_CLASS))
    .find(node => node.dataset.skillId === id) || null;
}

type EditorSnapshot = { text: string; plain: string; refs: MessageSkillRef[] };

function serializeEditor(root: HTMLElement): EditorSnapshot {
  let text = '';
  let plain = '';
  const refs: MessageSkillRef[] = [];
  const seen = new Set<string>();
  const walk = (node: Node) => {
    node.childNodes.forEach(child => {
      if (child.nodeType === Node.TEXT_NODE) {
        const value = child.textContent || '';
        text += value;
        plain += value;
      } else if (child instanceof HTMLElement) {
        if (child.classList.contains(SKILL_TOKEN_CLASS)) {
          const id = child.dataset.skillId || '';
          const name = child.dataset.skillName || '';
          if (id && name && !seen.has(id)) {
            seen.add(id);
            refs.push({ id, name });
          }
          text += '/' + name;
        } else if (child.tagName === 'BR') {
          text += '\n';
          plain += '\n';
        } else {
          walk(child);
        }
      }
    });
  };
  walk(root);
  return { text, plain, refs };
}

function serializeBlocks(root: HTMLElement): DraftBlock[] {
  const blocks: DraftBlock[] = [];
  const pushText = (value: string) => {
    if (!value) return;
    const last = blocks[blocks.length - 1];
    if (last && last.t === 'text') last.v += value;
    else blocks.push({ t: 'text', v: value });
  };
  const walk = (node: Node) => {
    node.childNodes.forEach(child => {
      if (child.nodeType === Node.TEXT_NODE) {
        pushText(child.textContent || '');
      } else if (child instanceof HTMLElement) {
        if (child.classList.contains(SKILL_TOKEN_CLASS)) {
          const id = child.dataset.skillId || '';
          const name = child.dataset.skillName || '';
          if (id && name) blocks.push({ t: 'skill', id, name });
        } else if (child.tagName === 'BR') {
          pushText('\n');
        } else {
          walk(child);
        }
      }
    });
  };
  walk(root);
  return blocks;
}

function serializeSelection(root: HTMLElement): string | null {
  const selection = window.getSelection();
  if (!selection || !selection.rangeCount) return null;
  const range = selection.getRangeAt(0);
  if (range.collapsed) return null;
  if (!root.contains(range.startContainer) && !root.contains(range.endContainer)) return null;
  const holder = document.createElement('div');
  holder.appendChild(range.cloneContents());
  return serializeEditor(holder).text;
}

function textBeforeCaret(root: HTMLElement): string {
  const selection = window.getSelection();
  if (!selection || !selection.rangeCount || !selection.isCollapsed) return '';
  const range = selection.getRangeAt(0);
  if (!root.contains(range.startContainer)) return '';
  const before = range.cloneRange();
  before.selectNodeContents(root);
  before.setEnd(range.startContainer, range.startOffset);
  return before.toString();
}

function sameRefs(a: MessageSkillRef[], b: MessageSkillRef[]) {
  return a.length === b.length && a.every((ref, index) => ref.id === b[index].id && ref.name === b[index].name);
}

function MessageInput({ disabled, sending, refillText, refillKey, refillSkills, pending, onSend, onCancel, onImage, onRemoveImage, onPreviewImage, conversationId, draftUserId, draftConversationKey, contextUsage, onWorkspace }: { disabled?: boolean; sending?: boolean; refillText?: string; refillKey?: number; refillSkills?: MessageSkillRef[]; pending: AttachmentDTO[]; onSend: (text: string, skills: MessageSkillRef[]) => void; onCancel?: () => void; onImage: (file: File) => void | Promise<void>; onRemoveImage: (id: string) => void; onPreviewImage: (src: string, alt: string) => void; conversationId?: string; draftUserId?: string; draftConversationKey?: string; contextUsage: ContextUsageState; onWorkspace?: () => void }) {
  const [plainText, setPlainText] = useState('');
  const [dragging, setDragging] = useState(false);
  const [skills, setSkills] = useState<ComposerSkillOption[]>([]);
  const [selectedSkills, setSelectedSkills] = useState<MessageSkillRef[]>([]);
  const [slash, setSlash] = useState<{ query: string } | null>(null);
  const [slashIndex, setSlashIndex] = useState(0);
  const [slashPos, setSlashPos] = useState<{ left: number; width: number; bottom: number } | null>(null);
  const editorRef = useRef<HTMLDivElement | null>(null);
  const savedRangeRef = useRef<Range | null>(null);
  const promptCardRef = useRef<HTMLDivElement | null>(null);
  const tweenRef = useRef<gsap.core.Tween | null>(null);
  const measuredRef = useRef(false);
  const draftOwnerRef = useRef<string | undefined>(draftUserId);
  const draftKeyRef = useRef<string | undefined>(draftConversationKey);
  const draftHydratedRef = useRef(false);
  const appliedRefillKeysRef = useRef<Set<number>>(new Set());
  const hasContent = Boolean(plainText.trim() || pending.length);

  const syncFromDom = useCallback((options?: { persist?: boolean }) => {
    const editor = editorRef.current;
    if (!editor) return;
    const hasToken = Boolean(editor.querySelector('.' + SKILL_TOKEN_CLASS));
    if (!editor.textContent && !hasToken) {
      if (editor.innerHTML) editor.innerHTML = '';
    }
    const snapshot = serializeEditor(editor);
    setPlainText(snapshot.plain);
    setSelectedSkills(current => sameRefs(current, snapshot.refs) ? current : snapshot.refs);
    if (options?.persist === false) return;
    const owner = draftOwnerRef.current;
    const key = draftKeyRef.current;
    if (!owner || key === undefined) return;
    const blocks = serializeBlocks(editor);
    if (isDraftEmpty(blocks)) removeDraft(owner, key);
    else writeDraft(owner, key, blocks);
  }, []);

  const updateSlashFromCaret = useCallback(() => {
    const editor = editorRef.current;
    if (!editor) return;
    const before = textBeforeCaret(editor);
    const match = /(^|\s)\/([^\s/]*)$/.exec(before);
    setSlash(match ? { query: match[2] } : null);
  }, []);

  const refreshSkills = useCallback(async () => {
    try {
      const payload = await api.skills();
      const next = payload.installed
        .filter(skill => skill.installed && skill.enabled)
        .map(skill => ({ id: skill.id, name: skill.name, description: skill.description }));
      setSkills(next);
      const editor = editorRef.current;
      if (editor) {
        const valid = new Set(next.map(skill => skill.id));
        let removed = false;
        editor.querySelectorAll<HTMLElement>('.' + SKILL_TOKEN_CLASS).forEach(token => {
          if (!valid.has(token.dataset.skillId || '')) { token.remove(); removed = true; }
        });
        if (removed) syncFromDom();
      }
    } catch {
      /* 离线或未登录时保持现有列表 */
    }
  }, [syncFromDom]);

  useEffect(() => {
    void refreshSkills();
    const onChange = () => { void refreshSkills(); };
    window.addEventListener('chat-lite-skills-changed', onChange);
    window.addEventListener('focus', onChange);
    return () => {
      window.removeEventListener('chat-lite-skills-changed', onChange);
      window.removeEventListener('focus', onChange);
    };
  }, [refreshSkills]);

  useEffect(() => {
    const trackSelection = () => {
      const editor = editorRef.current;
      const selection = window.getSelection();
      if (!editor || !selection || !selection.rangeCount) return;
      const range = selection.getRangeAt(0);
      if (editor.contains(range.startContainer)) savedRangeRef.current = range.cloneRange();
    };
    document.addEventListener('selectionchange', trackSelection);
    return () => document.removeEventListener('selectionchange', trackSelection);
  }, []);

  const filteredSkills = slash
    ? skills.filter(skill => {
      const q = slash.query.trim().toLowerCase();
      if (!q) return true;
      return skill.name.toLowerCase().includes(q) || skill.description.toLowerCase().includes(q);
    })
    : [];

  useEffect(() => {
    setSlashIndex(0);
  }, [slash?.query]);

  const placeSlash = useCallback(() => {
    const card = promptCardRef.current;
    if (!card) return;
    const rect = card.getBoundingClientRect();
    const width = Math.min(rect.width, 620);
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    setSlashPos({ left, width, bottom: Math.max(8, window.innerHeight - rect.top + 8) });
  }, []);

  useEffect(() => {
    if (!slash) { setSlashPos(null); return; }
    placeSlash();
    window.addEventListener('resize', placeSlash);
    window.visualViewport?.addEventListener('resize', placeSlash);
    return () => {
      window.removeEventListener('resize', placeSlash);
      window.visualViewport?.removeEventListener('resize', placeSlash);
    };
  }, [slash !== null, placeSlash]);

  const focusCaretAt = useCallback((node: Node, offset: number) => {
    const range = document.createRange();
    range.setStart(node, offset);
    range.collapse(true);
    const selection = window.getSelection();
    selection?.removeAllRanges();
    selection?.addRange(range);
    savedRangeRef.current = range.cloneRange();
  }, []);

  const restoreBlocks = useCallback((blocks: readonly DraftBlock[], focus: boolean, persist: boolean) => {
    const editor = editorRef.current;
    if (!editor) return;
    editor.innerHTML = '';
    const fragment = document.createDocumentFragment();
    blocks.forEach(block => {
      if (block.t === 'skill') {
        if (block.id && block.name) fragment.appendChild(createSkillToken({ id: block.id, name: block.name }));
        return;
      }
      if (!block.v) return;
      const parts = block.v.split('\n');
      parts.forEach((part, index) => {
        if (index > 0) fragment.appendChild(document.createElement('br'));
        if (part) fragment.appendChild(document.createTextNode(part));
      });
    });
    if (fragment.childNodes.length > 0) editor.appendChild(fragment);
    setSlash(null);
    savedRangeRef.current = null;
    syncFromDom({ persist });
    if (focus) {
      const last = editor.lastChild;
      if (last) {
        if (last.nodeType === Node.TEXT_NODE) focusCaretAt(last, (last.textContent || '').length);
        else focusCaretAt(editor, editor.childNodes.length);
      }
    }
  }, [focusCaretAt, syncFromDom]);

  // Load the per-conversation draft when mounted or when switching conversations.
  useLayoutEffect(() => {
    const ownerChanged = draftOwnerRef.current !== draftUserId;
    const keyChanged = draftKeyRef.current !== draftConversationKey;
    if (draftHydratedRef.current && !ownerChanged && !keyChanged) return;
    draftOwnerRef.current = draftUserId;
    draftKeyRef.current = draftConversationKey;
    const saved = draftUserId && draftConversationKey !== undefined ? readDraft(draftUserId, draftConversationKey) : [];
    draftHydratedRef.current = true;
    restoreBlocks(saved, false, false);
  }, [draftUserId, draftConversationKey, restoreBlocks]);

  const insertPlainText = useCallback((value: string) => {
    const editor = editorRef.current;
    if (!editor) return;
    editor.focus({ preventScroll: true });
    const selection = window.getSelection();
    let range = selection && selection.rangeCount && editor.contains(selection.getRangeAt(0).startContainer)
      ? selection.getRangeAt(0)
      : null;
    if (!range) {
      range = document.createRange();
      range.selectNodeContents(editor);
      range.collapse(false);
    }
    range.deleteContents();
    const textNode = document.createTextNode(value);
    range.insertNode(textNode);
    focusCaretAt(textNode, textNode.length);
    syncFromDom();
    updateSlashFromCaret();
  }, [focusCaretAt, syncFromDom, updateSlashFromCaret]);

  const insertSkillToken = useCallback((skill: ComposerSkillOption, options?: { replaceBefore?: number; range?: Range | null }) => {
    const editor = editorRef.current;
    if (!editor) return;
    editor.focus({ preventScroll: true });
    let range: Range | null = options?.range ? options.range.cloneRange() : null;
    if (!range) {
      const selection = window.getSelection();
      if (selection && selection.rangeCount && editor.contains(selection.getRangeAt(0).startContainer)) range = selection.getRangeAt(0).cloneRange();
    }
    if (!range) {
      range = document.createRange();
      range.selectNodeContents(editor);
      range.collapse(false);
    }
    if (!range.collapsed) range.deleteContents();
    const replaceBefore = options?.replaceBefore || 0;
    if (replaceBefore > 0) {
      if (range.startContainer.nodeType === Node.TEXT_NODE) {
        const textNode = range.startContainer as Text;
        range.setStart(textNode, Math.max(0, range.startOffset - replaceBefore));
        range.deleteContents();
      } else if (range.startContainer === editor && range.startOffset > 0) {
        const previous = editor.childNodes[range.startOffset - 1];
        if (previous.nodeType === Node.TEXT_NODE) {
          const textNode = previous as Text;
          const length = (textNode.textContent || '').length;
          range.setStart(textNode, Math.max(0, length - replaceBefore));
          range.deleteContents();
        }
      }
    }
    range.collapse(true);
    if (!findSkillToken(editor, skill.id)) {
      const before = range.cloneRange();
      before.selectNodeContents(editor);
      before.setEnd(range.startContainer, range.startOffset);
      const beforeText = before.toString();
      const fragment = document.createDocumentFragment();
      if (beforeText.length > 0 && !/\s$/.test(beforeText)) fragment.appendChild(document.createTextNode(' '));
      fragment.appendChild(createSkillToken({ id: skill.id, name: skill.name }));
      const trailing = document.createTextNode(' ');
      fragment.appendChild(trailing);
      range.insertNode(fragment);
      focusCaretAt(trailing, 1);
    } else if (range.startContainer.nodeType === Node.TEXT_NODE) {
      focusCaretAt(range.startContainer, range.startOffset);
    }
    setSlash(null);
    syncFromDom();
  }, [focusCaretAt, syncFromDom]);

  const chooseSlashSkill = useCallback((skill: ComposerSkillOption) => {
    if (!slash) return;
    const editor = editorRef.current;
    const selection = window.getSelection();
    const range = editor && selection && selection.rangeCount && editor.contains(selection.getRangeAt(0).startContainer)
      ? selection.getRangeAt(0)
      : savedRangeRef.current;
    insertSkillToken(skill, { replaceBefore: slash.query.length + 1, range });
  }, [insertSkillToken, slash]);

  const addSkill = (skill: ComposerSkillOption) => {
    const editor = editorRef.current;
    const saved = savedRangeRef.current;
    insertSkillToken(skill, { range: editor && saved && editor.contains(saved.startContainer) ? saved : null });
  };

  const removeAdjacentToken = (direction: 'Backspace' | 'Delete'): boolean => {
    const editor = editorRef.current;
    if (!editor) return false;
    const selection = window.getSelection();
    if (!selection || !selection.rangeCount || !selection.isCollapsed) return false;
    const range = selection.getRangeAt(0);
    let token: HTMLElement | null = null;
    if (direction === 'Backspace') {
      if (range.startContainer.nodeType === Node.TEXT_NODE) {
        if (range.startOffset > 0) return false;
        const previous = range.startContainer.previousSibling;
        if (previous instanceof HTMLElement && previous.classList.contains(SKILL_TOKEN_CLASS)) token = previous;
      } else if (range.startContainer === editor && range.startOffset > 0) {
        const previous = editor.childNodes[range.startOffset - 1];
        if (previous instanceof HTMLElement && previous.classList.contains(SKILL_TOKEN_CLASS)) token = previous;
      }
    } else {
      if (range.startContainer.nodeType === Node.TEXT_NODE) {
        const textNode = range.startContainer as Text;
        if (range.startOffset < (textNode.textContent || '').length) return false;
        const next = textNode.nextSibling;
        if (next instanceof HTMLElement && next.classList.contains(SKILL_TOKEN_CLASS)) token = next;
      } else if (range.startContainer === editor && range.startOffset < editor.childNodes.length) {
        const next = editor.childNodes[range.startOffset];
        if (next instanceof HTMLElement && next.classList.contains(SKILL_TOKEN_CLASS)) token = next;
      }
    }
    if (!token) return false;
    const previous = token.previousSibling;
    const next = token.nextSibling;
    token.remove();
    if (previous && previous.nodeType === Node.TEXT_NODE) focusCaretAt(previous, (previous.textContent || '').length);
    else if (next && next.nodeType === Node.TEXT_NODE) focusCaretAt(next, 0);
    else if (previous) focusCaretAt(editor, Array.prototype.indexOf.call(editor.childNodes, previous) + 1);
    else focusCaretAt(editor, 0);
    syncFromDom();
    setSlash(null);
    return true;
  };

  const handleEditorInput = () => {
    syncFromDom();
    updateSlashFromCaret();
  };

  const handleEditorKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    if (slash) {
      if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); setSlash(null); return; }
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        event.preventDefault();
        if (filteredSkills.length > 0) setSlashIndex(index => (index + (event.key === 'ArrowDown' ? 1 : -1) + filteredSkills.length) % filteredSkills.length);
        return;
      }
      if (event.key === 'Enter' && !event.shiftKey && !event.nativeEvent.isComposing) {
        event.preventDefault();
        const chosen = filteredSkills[Math.min(slashIndex, filteredSkills.length - 1)];
        if (chosen) chooseSlashSkill(chosen);
        else if (!sending) event.currentTarget.closest('form')?.requestSubmit();
        return;
      }
    }
    if (event.key === 'Backspace' || event.key === 'Delete') {
      if (removeAdjacentToken(event.key)) { event.preventDefault(); return; }
    }
    if (event.key === 'Enter' && !event.nativeEvent.isComposing) {
      if (event.shiftKey) { event.preventDefault(); insertPlainText('\n'); return; }
      if (!sending || hasContent) { event.preventDefault(); event.currentTarget.closest('form')?.requestSubmit(); }
    }
  };

  const handleEditorPaste = (event: React.ClipboardEvent<HTMLDivElement>) => {
    if (event.clipboardData.files.length > 0) return;
    const plain = event.clipboardData.getData('text/plain');
    event.preventDefault();
    if (plain) insertPlainText(plain);
  };

  // Copy the canonical text form: skills serialize back to `/skill-name` so
  // selecting all and copying yields plain editable text.
  const handleEditorCopy = (event: React.ClipboardEvent<HTMLDivElement>) => {
    const editor = editorRef.current;
    if (!editor) return;
    const text = serializeSelection(editor);
    if (text === null) return;
    event.preventDefault();
    event.clipboardData.setData('text/plain', text);
  };

  const syncEditorHeight = useCallback((animate: boolean) => {
    const node = editorRef.current;
    if (!node) return;

    tweenRef.current?.kill();
    tweenRef.current = null;
    const currentHeight = node.getBoundingClientRect().height;
    const styles = window.getComputedStyle(node);
    const borderHeight = parseFloat(styles.borderTopWidth) + parseFloat(styles.borderBottomWidth);
    const minHeight = parseFloat(styles.minHeight) || 0;
    const maxHeightValue = parseFloat(styles.maxHeight);
    const maxHeight = Number.isFinite(maxHeightValue) ? maxHeightValue : Number.POSITIVE_INFINITY;

    node.style.height = 'auto';
    const naturalHeight = node.scrollHeight + borderHeight;
    const lowerBound = Math.min(minHeight, maxHeight);
    const targetHeight = Math.min(Math.max(naturalHeight, lowerBound), maxHeight);
    const overflowing = naturalHeight > maxHeight + 0.5;
    node.style.overflowY = overflowing ? 'auto' : 'hidden';
    if (!overflowing) node.scrollTop = 0;
    const empty = !node.textContent && !node.querySelector('.' + SKILL_TOKEN_CLASS);
    if (!animate || reducedMotion() || Math.abs(currentHeight - targetHeight) < 0.5) {
      node.style.height = empty ? '' : `${targetHeight}px`;
      return;
    }

    node.style.height = `${currentHeight}px`;
    tweenRef.current = gsap.to(node, {
      height: targetHeight,
      duration: 0.18,
      ease: 'power1.out',
      overwrite: 'auto',
      onComplete: () => {
        tweenRef.current = null;
        if (!editorRef.current?.textContent && !editorRef.current?.querySelector('.' + SKILL_TOKEN_CLASS)) {
          if (editorRef.current) editorRef.current.style.height = '';
        }
      }
    });
  }, []);

  useLayoutEffect(() => {
    syncEditorHeight(measuredRef.current);
    measuredRef.current = true;
    return () => {
      tweenRef.current?.kill();
      tweenRef.current = null;
    };
  }, [syncEditorHeight, plainText, selectedSkills.length]);

  useEffect(() => {
    const node = editorRef.current;
    if (!node) return;
    const container = node.closest('.chat') || node.parentElement || node;
    let frame = 0;
    const initialRect = container.getBoundingClientRect();
    let lastSize = { width: initialRect.width, height: initialRect.height };
    const scheduleViewportResize = () => {
      window.cancelAnimationFrame(frame);
      frame = window.requestAnimationFrame(() => syncEditorHeight(false));
    };
    const observer = typeof ResizeObserver !== 'undefined'
      ? new ResizeObserver(entries => {
        const rect = entries[0]?.contentRect ?? container.getBoundingClientRect();
        if (Math.abs(rect.width - lastSize.width) < 0.5 && Math.abs(rect.height - lastSize.height) < 0.5) return;
        lastSize = { width: rect.width, height: rect.height };
        syncEditorHeight(false);
      })
      : null;
    observer?.observe(container);
    window.addEventListener('resize', scheduleViewportResize);
    window.visualViewport?.addEventListener('resize', scheduleViewportResize);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', scheduleViewportResize);
      window.visualViewport?.removeEventListener('resize', scheduleViewportResize);
      window.cancelAnimationFrame(frame);
    };
  }, [syncEditorHeight]);

  // Front controller / error refill: rebuild the inline tokens + text from props.
  useEffect(() => {
    if (refillText === undefined || !refillKey) return;
    if (appliedRefillKeysRef.current.has(refillKey)) return;
    appliedRefillKeysRef.current.add(refillKey);
    const refs = refillSkills && refillSkills.length ? refillSkills : [];
    const blocks: DraftBlock[] = [];
    refs.forEach((skill, index) => {
      if (index > 0) blocks.push({ t: 'text', v: ' ' });
      blocks.push({ t: 'skill', id: skill.id, name: skill.name });
    });
    if (refillText) {
      if (refs.length > 0) blocks.push({ t: 'text', v: ' ' });
      blocks.push({ t: 'text', v: refillText });
    }
    restoreBlocks(blocks, true, true);
  }, [refillText, refillKey, refillSkills, restoreBlocks]);

  const addFiles = (files: FileList | File[]) => {
    Array.from(files).forEach(file => void onImage(file));
  };
  const submit = () => {
    const v = plainText.trim();
    const hasSubmitContent = Boolean(v || pending.length);
    // While the assistant is working: empty input + click cancels; with text the
    // parent interrupts the current reply and sends this message as the next turn.
    if (sending && !hasSubmitContent) { onCancel?.(); return; }
    if (hasSubmitContent) {
      onSend(v, selectedSkills);
      setPlainText('');
      setSelectedSkills([]);
      setSlash(null);
      savedRangeRef.current = null;
      if (editorRef.current) editorRef.current.innerHTML = '';
      if (draftOwnerRef.current && draftKeyRef.current !== undefined) {
        removeDraft(draftOwnerRef.current, draftKeyRef.current);
      }
    }
  };
  return <form
    className={dragging ? 'composer chat-composer dragging' : 'composer chat-composer'}
    onSubmit={e => { e.preventDefault(); submit(); }}
    onPaste={e => {
      const files = Array.from(e.clipboardData.files);
      if (files.length) { e.preventDefault(); addFiles(files); }
    }}
    onDragOver={e => { e.preventDefault(); setDragging(true); }}
    onDragLeave={() => setDragging(false)}
    onDrop={e => { e.preventDefault(); setDragging(false); addFiles(e.dataTransfer.files); }}
  >
    {pending.length > 0 && <div className="pending-images">{pending.map(a => {
      const isImage = a.mime_type.startsWith('image/');
      if (isImage) return <div className="attach-thumb" key={a.id}>
        <img src={a.public_path} alt={a.original_name} draggable={false} onClick={() => onPreviewImage(a.public_path, a.original_name)} onDoubleClick={() => onPreviewImage(a.public_path, a.original_name)} />
        <button type="button" className="attach-thumb__remove" aria-label={`移除图片 ${a.original_name}`} title="移除" onClick={() => onRemoveImage(a.id)} onDoubleClick={event => event.stopPropagation()}><X size={12} /></button>
      </div>;
      return <button className="pending-file" type="button" key={a.id} aria-label={`移除文件 ${a.original_name}`} onClick={() => onRemoveImage(a.id)}>
        <FileTypeIcon name={a.original_name} size={28} />
        <small>{a.original_name}</small>
        <span>×</span>
      </button>;
    })}</div>}
    <div className="prompt-card" ref={promptCardRef}>
      <div
        ref={editorRef}
        className="prompt-card__field chat-prompt prompt-editor"
        contentEditable={!disabled}
        suppressContentEditableWarning
        role="textbox"
        aria-multiline="true"
        aria-label="输入消息"
        data-placeholder={`输入消息，或粘贴/拖入${UPLOAD_DESCRIPTION}`}
        onInput={handleEditorInput}
        onKeyDown={handleEditorKeyDown}
        onPaste={handleEditorPaste}
        onCopy={handleEditorCopy}
      />
      <div className="prompt-card__toolbar">
        <div className="chat-composer__tools">
          <ComposerPlusMenu
            disabled={disabled}
            skills={skills}
            selectedSkillIds={selectedSkills.map(skill => skill.id)}
            onFile={onImage}
            onSelectSkill={addSkill}
            onManageSkills={() => window.dispatchEvent(new Event('chat-lite-open-skills'))}
          />
          <button type="button" className="workspace-trigger" onClick={onWorkspace || (() => window.dispatchEvent(new Event('chat-lite-open-workspace')))}><FolderOpen size={16} aria-hidden="true" /><span>工作区</span></button>
        </div>
        <div className="chat-composer__actions">
          <ContextUsageIndicator key={conversationId} usage={contextUsage} />
          <ReasoningEffortSelect />
          {(() => {
            const showCancel = Boolean(sending) && !hasContent;
            return <button
              className={showCancel ? 'send-button sending' : 'send-button'}
              type="submit"
              disabled={disabled || (!showCancel && !hasContent)}
              aria-label={showCancel ? '取消生成' : '发送消息'}
            >{showCancel ? <><span className="send-spinner" aria-hidden="true" />取消</> : '发送'}</button>;
          })()}
        </div>
      </div>
    </div>
    {slash && createPortal(<div
      className="composer-slash-menu"
      role="listbox"
      aria-label="选择技能"
      style={slashPos ? { left: slashPos.left, width: slashPos.width, bottom: slashPos.bottom } : { visibility: 'hidden' }}
    >
      <div className="composer-slash-menu__head">技能</div>
      <div className="composer-slash-menu__list">
        {filteredSkills.length === 0
          ? <p className="composer-menu__empty">没有匹配的技能</p>
          : filteredSkills.map((skill, index) => <button
            key={skill.id}
            type="button"
            role="option"
            aria-selected={index === slashIndex}
            className={`composer-slash-item${index === slashIndex ? ' is-active' : ''}`}
            onPointerMove={() => setSlashIndex(index)}
            onMouseDown={event => event.preventDefault()}
            onClick={() => chooseSlashSkill(skill)}
          >
            <FileText size={15} aria-hidden="true" />
            <strong>{skill.name}</strong>
            <small>{skill.description || '暂无描述'}</small>
            {selectedSkills.some(ref => ref.id === skill.id) && <Check size={14} aria-hidden="true" />}
          </button>)}
      </div>
    </div>, document.body)}
  </form>;
}

export default memo(MessageInput);
