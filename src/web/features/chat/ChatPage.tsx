import { lazy, startTransition, Suspense, useCallback, useEffect, useRef, useState, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from 'react';
import { PanelLeftClose, PanelLeftOpen } from 'lucide-react';
import type { AttachmentDTO, ChoiceAnswerItemDTO, ChoiceRequestDTO, ConversationDTO, MessageDTO, MessageSkillRef, SearchMessageResultDTO, UserDTO, WorkspaceFilesDTO } from '../../shared/types';
import type { ViewerFile } from '../viewer/viewerFile';
import { api, reasoningEffort, streamChat, type ChatStreamData } from '../../shared/api/client';
import ConversationList from './ConversationList';
import ConversationSearch from './ConversationSearch';
import DeleteConversationDialog from './DeleteConversationDialog';
import DeleteMessageDialog from './DeleteMessageDialog';
import MessageInput from './MessageInput';
import ChoicePrompt from './ChoicePrompt';
import MessageList from './MessageList';
import RenameConversationDialog from './RenameConversationDialog';
import { draftBlocksFromText, moveDraft, readAllPending, removeDraft, saveAllPending, writeDraft } from './chatDrafts';
import {
  clearConversationUnread,
  migrateConversationActivity,
  parseUnreadActivities,
  removeConversationActivity,
  serializeUnreadActivities,
  transitionConversationActivity,
  type ConversationActivities
} from './conversationActivity';
import { composeUserMessage, splitUserMessage } from './messageContent';
import {
  drainConversationDelta,
  enqueueConversationDelta,
  normalizeStreamingMarkdownInterval,
  type ConversationDeltaBufferState,
  type DeltaFlushScheduler,
} from './conversationDeltaBuffer';
import ProfileMenu from '../profile/ProfileMenu';
import { isExecutionCard } from '../../shared/execution-block';
import { getUploadValidationError } from '../../shared/upload-types';
import { compressImageFile } from '../../shared/imageCompress';
import { useContextUsage } from './useContextUsage';
import './chat-interactions.css';

// 按需加载重组件：工作室、大图预览、分享弹窗、工作区弹窗、搜索面板。
const ImageStudioPage = lazy(() => import('../studio/ImageStudioPage'));
const ImageLightbox = lazy(() => import('../messages/ImageLightbox'));
const ShareConversationDialog = lazy(() => import('./ShareConversationDialog'));
const WorkspaceDialog = lazy(() => import('./WorkspaceDialog'));
const ViewerPanel = lazy(() => import('../viewer/ViewerPanel'));

const EMPTY_CONVERSATION_KEY = '__none__';
const TEMPORARY_CONVERSATION_PREFIX = '__temporary__:';
const DRAWER_BREAKPOINT = 799;
const DRAWER_ACTIVATION_DISTANCE = 8;
const DRAWER_OPEN_THRESHOLD = 0.20;
const DRAWER_CLOSE_THRESHOLD = 0.80;
const DRAWER_INERTIA_WINDOW_MS = 160;
const DRAWER_INERTIA_MAX_DISTANCE = 200;
const DRAWER_INERTIA_MAX_SPEED = 1.1;
const DRAWER_INERTIA_SAMPLE_MAX_AGE_MS = 100;
const DRAWER_FLING_SPEED_THRESHOLD = 0.05;
const DRAWER_FLING_MIN_DISTANCE = 2;
const DRAWER_SETTLE_MIN_DURATION = 0.18;
const DRAWER_SETTLE_MAX_DURATION = 0.42;
const DRAWER_FAST_SETTLE_MIN_DURATION = 0.14;
const DRAWER_FAST_SETTLE_MAX_DURATION = 0.26;
const DRAWER_INTERACTIVE_SELECTOR = 'button, a, input, textarea, select, option, label, summary, [role="button"], [role="link"], [role="menu"], [role="menuitem"], [role="listbox"], [role="option"], [role="combobox"], [role="textbox"], [aria-haspopup="menu"], [tabindex]:not([tabindex="-1"]), [data-drawer-interactive]';
const HORIZONTAL_SCROLL_OVERFLOW = new Set(['auto', 'scroll', 'overlay']);
const CODE_BLOCK_WHITE_SPACE = new Set(['pre', 'pre-wrap', 'break-spaces']);

type DrawerGestureDirection = 'open' | 'close';
type DrawerGesturePhase = 'candidate' | 'dragging';
type DrawerPhase = 'idle' | 'candidate' | 'dragging' | 'settling';

type DrawerPointerSample = {
  clientX: number;
  clientY: number;
  time: number;
};

type DrawerGesture = {
  direction: DrawerGestureDirection;
  pointerId: number;
  pointerDownTarget: Element | null;
  startX: number;
  startY: number;
  startOffset: number;
  width: number;
  phase: DrawerGesturePhase;
  captureTarget: HTMLElement | null;
  captureFailed: boolean;
  panelTransition: string;
  backdropTransition: string;
  previousSampleX: number | null;
  previousSampleTime: number | null;
  lastSampleX: number | null;
  lastSampleTime: number | null;
  startSampleTime: number | null;
  pendingSample: DrawerPointerSample | null;
  rafId: number | null;
  panelWillChange: string;
  backdropWillChange: string;
};

type DrawerMotion = {
  initialized: boolean;
  x: number;
  progress: number;
};

type DrawerReleasePrediction = {
  progress: number;
  directionalVelocity: number;
  isFling: boolean;
};

type DrawerSettle = {
  token: number;
  targetOpen: boolean;
  targetX: number;
  targetProgress: number;
  duration: number;
  frameId: number | null;
  timerId: number | null;
};

type DrawerClickSuppression = {
  target: Element;
  expiresAt: number;
};

function clamp(value: number, min: number, max: number) {
  return Math.min(Math.max(value, min), max);
}

function clearDrawerMotionSamples(gesture: DrawerGesture) {
  gesture.previousSampleX = null;
  gesture.previousSampleTime = null;
  gesture.lastSampleX = null;
  gesture.lastSampleTime = null;
  gesture.startSampleTime = null;
}

function recordDrawerMotionSample(gesture: DrawerGesture, x: number, time: number) {
  if (gesture.phase !== 'dragging' || !Number.isFinite(x) || !Number.isFinite(time)) return;
  if (gesture.lastSampleX === null || gesture.lastSampleTime === null) {
    gesture.previousSampleX = gesture.startX;
    gesture.previousSampleTime = gesture.startSampleTime;
  } else {
    gesture.previousSampleX = gesture.lastSampleX;
    gesture.previousSampleTime = gesture.lastSampleTime;
  }
  gesture.lastSampleX = x;
  gesture.lastSampleTime = time;
}

function projectedDrawerProgress(gesture: DrawerGesture, progress: number, width: number, reduce: boolean): DrawerReleasePrediction {
  const noPrediction = { progress, directionalVelocity: 0, isFling: false };
  if (
    reduce
    || gesture.previousSampleX === null
    || gesture.previousSampleTime === null
    || gesture.lastSampleX === null
    || gesture.lastSampleTime === null
    || !Number.isFinite(width)
    || width <= 0
  ) return noPrediction;

  const elapsed = gesture.lastSampleTime - gesture.previousSampleTime;
  const sampleAge = performance.now() - gesture.lastSampleTime;
  if (
    !Number.isFinite(elapsed)
    || !Number.isFinite(sampleAge)
    || elapsed <= 0
    || sampleAge < 0
    || sampleAge > DRAWER_INERTIA_SAMPLE_MAX_AGE_MS
  ) return noPrediction;

  const velocity = (gesture.lastSampleX - gesture.previousSampleX) / elapsed;
  if (!Number.isFinite(velocity)) return noPrediction;
  const directionalVelocity = gesture.direction === 'open' ? velocity : -velocity;
  if (directionalVelocity <= 0) return noPrediction;
  const directionalDistance = gesture.direction === 'open'
    ? gesture.lastSampleX - gesture.startX
    : gesture.startX - gesture.lastSampleX;
  if (directionalVelocity >= DRAWER_FLING_SPEED_THRESHOLD && directionalDistance >= DRAWER_FLING_MIN_DISTANCE) {
    return { progress: gesture.direction === 'open' ? 1 : 0, directionalVelocity, isFling: true };
  }

  const projectionWindow = clamp(
    DRAWER_INERTIA_WINDOW_MS - sampleAge,
    0,
    DRAWER_INERTIA_WINDOW_MS,
  );
  if (!projectionWindow) return { progress, directionalVelocity, isFling: false };
  const projectedDistance = clamp(
    clamp(directionalVelocity, 0, DRAWER_INERTIA_MAX_SPEED) * projectionWindow,
    0,
    DRAWER_INERTIA_MAX_DISTANCE,
  );
  const projectedDelta = projectedDistance / width;
  return {
    progress: gesture.direction === 'open'
      ? clamp(progress + projectedDelta, 0, 1)
      : clamp(progress - projectedDelta, 0, 1),
    directionalVelocity,
    isFling: false,
  };
}

function prefersReducedMotion() {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

function registerMediaQueryChangeListener(query: MediaQueryList, listener: () => void) {
  let registration: 'eventListener' | 'listener' | null = null;

  try {
    if (
      typeof query.addEventListener === 'function'
      && typeof query.removeEventListener === 'function'
    ) {
      query.addEventListener('change', listener);
      registration = 'eventListener';
    }
  } catch { /* fall through to the legacy listener API */ }

  if (!registration) {
    try {
      if (typeof query.addListener === 'function' && typeof query.removeListener === 'function') {
        query.addListener(listener);
        registration = 'listener';
      }
    } catch { /* older WebViews may expose an incomplete listener API */ }
  }

  return () => {
    try {
      if (registration === 'eventListener' && typeof query.removeEventListener === 'function') {
        query.removeEventListener('change', listener);
      } else if (registration === 'listener' && typeof query.removeListener === 'function') {
        query.removeListener(listener);
      }
    } catch { /* cleanup must remain safe in legacy WebViews */ }
  };
}

function registerVisualViewportResizeListener(visualViewport: VisualViewport | null, listener: () => void) {
  if (!visualViewport) return () => undefined;

  try {
    if (
      typeof visualViewport.addEventListener === 'function'
      && typeof visualViewport.removeEventListener === 'function'
    ) {
      visualViewport.addEventListener('resize', listener);
      return () => {
        try {
          visualViewport.removeEventListener('resize', listener);
        } catch { /* cleanup must remain safe in legacy WebViews */ }
      };
    }
  } catch { /* fall through to the recoverable onresize fallback */ }

  const previousOnResize = visualViewport.onresize;
  const fallbackOnResize = (event: Event) => {
    try {
      previousOnResize?.call(visualViewport, event);
    } finally {
      listener();
    }
  };
  try {
    visualViewport.onresize = fallbackOnResize;
    if (visualViewport.onresize !== fallbackOnResize) return () => undefined;
  } catch {
    return () => undefined;
  }

  return () => {
    try {
      if (visualViewport.onresize === fallbackOnResize) visualViewport.onresize = previousOnResize;
    } catch { /* cleanup must remain safe in legacy WebViews */ }
  };
}

function readVisualTransformX(element: Element, fallback: number) {
  const transform = window.getComputedStyle(element).transform;
  if (!transform || transform === 'none') return fallback;
  const values = transform.slice(transform.indexOf('(') + 1, -1).split(',').map(Number);
  const xIndex = values.length === 16 ? 12 : values.length === 6 ? 4 : -1;
  return xIndex >= 0 && Number.isFinite(values[xIndex]) ? values[xIndex] : fallback;
}

function readVisualOpacity(element: Element, fallback: number) {
  const parsed = Number.parseFloat(window.getComputedStyle(element).opacity);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function normalizePointerEventTimeStamp(timestamp: number, now: number) {
  if (!Number.isFinite(timestamp) || timestamp <= 0) return now;
  const epochNow = Date.now();
  const timeOrigin = Number.isFinite(performance.timeOrigin)
    ? performance.timeOrigin
    : epochNow - now;
  const candidates = [timestamp, timestamp - timeOrigin, timestamp - (epochNow - now)]
    .filter(candidate => Number.isFinite(candidate) && candidate >= 0);
  let closest = now;
  let closestDistance = Number.POSITIVE_INFINITY;
  for (const candidate of candidates) {
    const distance = Math.abs(candidate - now);
    if (distance < closestDistance) {
      closest = candidate;
      closestDistance = distance;
    }
  }
  return closestDistance <= 10_000 ? closest : now;
}

function readLatestDrawerPointerSample(event: ReactPointerEvent<HTMLDivElement>): DrawerPointerSample {
  const nativeEvent = event.nativeEvent;
  const now = performance.now();
  let latest: PointerEvent = nativeEvent;
  try {
    if (typeof nativeEvent.getCoalescedEvents === 'function') {
      const coalesced = nativeEvent.getCoalescedEvents();
      if (coalesced.length) latest = coalesced[coalesced.length - 1];
    }
  } catch { /* older WebViews may expose an incomplete PointerEvent */ }
  return {
    clientX: latest.clientX,
    clientY: latest.clientY,
    time: normalizePointerEventTimeStamp(latest.timeStamp, now),
  };
}

function isDrawerInteractiveTarget(element: Element | null) {
  if (!element) return false;
  if (element.closest(DRAWER_INTERACTIVE_SELECTOR)) return true;
  const editable = element.closest('[contenteditable]');
  return Boolean(editable && editable.getAttribute('contenteditable') !== 'false');
}

function isTopbarTarget(element: Element | null) {
  return Boolean(element?.closest('.topbar'));
}

function isComposerTarget(element: Element | null) {
  return Boolean(element?.closest('.composer'));
}

function drawerInteractiveControl(element: Element | null) {
  if (!element) return null;
  const editable = element.closest('[contenteditable]');
  if (editable && editable.getAttribute('contenteditable') !== 'false') return editable;
  return element.closest(DRAWER_INTERACTIVE_SELECTOR);
}

function isSameDrawerClickTarget(target: Element | null, original: Element | null) {
  if (!target || !original) return false;
  if (target === original) return true;
  const targetControl = drawerInteractiveControl(target);
  const originalControl = drawerInteractiveControl(original);
  return Boolean(targetControl && originalControl && targetControl === originalControl);
}

function hasRealHorizontalScroll(element: Element, style: CSSStyleDeclaration) {
  if (!HORIZONTAL_SCROLL_OVERFLOW.has(style.overflowX) || !(element instanceof HTMLElement)) return false;
  return element.scrollWidth > element.clientWidth + 1;
}

function isCodeBlockElement(element: Element, style: CSSStyleDeclaration) {
  const tagName = element.tagName.toLowerCase();
  const isCodeBlock = tagName === 'pre'
    || tagName === 'table'
    || (tagName === 'code' && (style.display === 'block' || CODE_BLOCK_WHITE_SPACE.has(style.whiteSpace)))
    || element.firstElementChild?.tagName.toLowerCase() === 'pre';
  return isCodeBlock && hasRealHorizontalScroll(element, style);
}

function isPointerCaptureElement(target: EventTarget | null): target is HTMLElement {
  return target instanceof HTMLElement
    && typeof target.setPointerCapture === 'function'
    && typeof target.releasePointerCapture === 'function';
}

function isHorizontalScrollTarget(target: Element | null) {
  let element = target;
  while (element) {
    if (element.matches('.messages, .conv-list')) {
      element = element.parentElement;
      continue;
    }
    const style = window.getComputedStyle(element);
    if (isCodeBlockElement(element, style) || hasRealHorizontalScroll(element, style)) return true;
    element = element.parentElement;
  }
  return false;
}

function isChatContentTarget(element: Element | null) {
  return Boolean(element?.closest('main.chat'));
}

function isOpenGestureExcluded(element: Element | null) {
  return isTopbarTarget(element)
    || isComposerTarget(element)
    || isDrawerInteractiveTarget(element)
    || isHorizontalScrollTarget(element);
}

function isCloseGestureExcluded(element: Element | null) {
  return isTopbarTarget(element) || isHorizontalScrollTarget(element);
}

function safeGetItem(key: string) {
  try { return window.localStorage.getItem(key); } catch { return null; }
}

function safeSetItem(key: string, value: string) {
  try { window.localStorage.setItem(key, value); } catch { /* ignore unavailable storage */ }
}

function safeRemoveItem(key: string) {
  try { window.localStorage.removeItem(key); } catch { /* ignore unavailable storage */ }
}

function parseEventData(event: MessageEvent) {
  try {
    return JSON.parse(event.data || '{}') as { conversationId?: string; reason?: string; userMessageId?: string; messageId?: string; turnId?: string };
  } catch {
    return {};
  }
}

function replacePair(messages: MessageDTO[], userIndex: number, user: MessageDTO, assistant: MessageDTO) {
  const hasAssistant = messages[userIndex + 1]?.role === 'assistant';
  return [
    ...messages.slice(0, userIndex),
    user,
    assistant,
    ...messages.slice(userIndex + (hasAssistant ? 2 : 1))
  ];
}

function isTemporaryKey(key?: string) {
  return Boolean(key?.startsWith(TEMPORARY_CONVERSATION_PREFIX));
}

function conversationIdForKey(key?: string) {
  return key && key !== EMPTY_CONVERSATION_KEY && !isTemporaryKey(key) ? key : undefined;
}

function moveRecordValue<T>(record: Record<string, T>, fromKey: string, toKey: string): Record<string, T> {
  if (fromKey === toKey || !(fromKey in record)) return record;
  const next = { ...record, [toKey]: record[fromKey] };
  delete next[fromKey];
  return next;
}

function removeRecordValue<T>(record: Record<string, T>, key: string): Record<string, T> {
  if (!(key in record)) return record;
  const next = { ...record };
  delete next[key];
  return next;
}

type MessagePageQuery = { around?: string; before?: string; after?: string };
type MessagePage = { messages: MessageDTO[]; hasOlder: boolean; hasNewer: boolean };
type MessageWindow = { hasOlder: boolean; hasNewer: boolean };

function fetchMessagePage(conversationId: string, query?: MessagePageQuery) {
  return api.messages(conversationId, query).then(result => ({
    messages: result?.messages ?? [],
    hasOlder: result?.hasOlder === true,
    hasNewer: result?.hasNewer === true,
  }));
}

function isMissingMessage(error: unknown) {
  return error instanceof Error && /消息不存在|消息已不存在/.test(error.message);
}

function isBeforeMessage(message: MessageDTO, boundary: MessageDTO) {
  if (message.created_at !== boundary.created_at) return message.created_at < boundary.created_at;
  return message.id < boundary.id;
}

function mergeLatestMessages(existing: MessageDTO[], latest: MessageDTO[]) {
  if (latest.length === 0) return existing;
  if (existing.length === 0) return latest;
  const latestIds = new Set(latest.map(message => message.id));
  const overlapIndex = existing.findIndex(message => latestIds.has(message.id));
  if (overlapIndex >= 0) {
    const older = existing.slice(0, overlapIndex).filter(message => !latestIds.has(message.id));
    return [...older, ...latest];
  }
  const boundary = latest[0];
  const older = existing.filter(message => isBeforeMessage(message, boundary));
  return [...older, ...latest];
}

function withoutDeletedPair(messages: MessageDTO[], userMessageId: string) {
  const index = messages.findIndex(message => message.id === userMessageId);
  if (index < 0) return messages;
  const removeAssistant = messages[index + 1]?.role === 'assistant';
  return [...messages.slice(0, index), ...messages.slice(index + (removeAssistant ? 2 : 1))];
}

type ScrollIntent = 'restore' | 'bottom' | 'follow';
type EditMode = 'replace' | 'append';
type Operation = 'send' | 'edit';

type ActiveTask = ConversationDeltaBufferState & {
  controller: AbortController;
  assistantId: string;
  serverAssistantId?: string;
  turnId?: string;
  streamTerminal?: boolean;
  sentText: string;
  operation: Operation;
  cancelRequested: boolean;
  done?: Promise<void>;
  finish?: () => void;
};

const viteEnv = (import.meta as ImportMeta & { readonly env: Record<string, string | undefined> }).env;
const streamingMarkdownInterval = normalizeStreamingMarkdownInterval(viteEnv.VITE_STREAM_MARKDOWN_INTERVAL_MS);
let streamingRenderChars = 0;
function streamingFlushDelay() {
  if (typeof document !== 'undefined' && document.hidden) return 1000;
  if (streamingRenderChars > 48000) return 480;
  if (streamingRenderChars > 24000) return 300;
  if (streamingRenderChars > 12000) return 200;
  if (streamingRenderChars > 6000) return 140;
  return Math.max(streamingMarkdownInterval, 80);
}
const deltaFlushScheduler: DeltaFlushScheduler = {
  schedule: callback => window.setTimeout(callback, streamingFlushDelay()),
  cancel: handle => window.clearTimeout(handle),
};

const EMPTY_ATTACHMENTS: AttachmentDTO[] = [];

function useEvent<Args extends unknown[], Result>(callback: (...args: Args) => Result): (...args: Args) => Result {
  const ref = useRef(callback);
  ref.current = callback;
  return useCallback((...args: Args) => ref.current(...args), []);
}

type Refill = { text: string; key: number; skills?: MessageSkillRef[] };
type JumpTarget = { conversationId: string; messageId: string };
type ConversationDialogTarget = { conversation: ConversationDTO; trigger: HTMLButtonElement };
type WorkspaceState = { data?: WorkspaceFilesDTO; loading: boolean; error?: string };

type StreamOptions = {
  conversationId?: string;
  text: string;
  attachmentIds: string[];
  skills: MessageSkillRef[];
  reasoningEffort: ReturnType<typeof reasoningEffort>;
  editUserMessageId?: string;
  tempAssistantId: string;
  task: ActiveTask;
  getTargetKey: () => string;
  alignMeta: (data: ChatStreamData, assistantMessageId: string) => void;
};

function retainInterrupted(message: MessageDTO): MessageDTO {
  return { ...message, content: message.content.trim() ? message.content : '已取消', status: 'interrupted' };
}

export default function ChatPage({ user, initialScroll, onLogout }: { user: UserDTO; initialScroll: 'restore' | 'bottom'; onLogout: () => void }) {
  const storageKey = `chat-lite:last-conversation:${user.id}`;
  const activityStorageKey = `chat-lite:conversation-activity:${user.id}`;
  const studioStorageKey = `chat-lite:studio-open:${user.id}`;
  const studioSeenKey = `chat-lite:studio-seen-at:${user.id}`;
  const [profile, setProfile] = useState(user);
  const [convs, setConvs] = useState<ConversationDTO[]>([]);
  const [current, setCurrent] = useState<string>();
  const [messagesByConversation, setMessagesByConversation] = useState<Record<string, MessageDTO[]>>({});
  const [messageWindows, setMessageWindows] = useState<Record<string, MessageWindow>>({});
  const [pendingByConversation, setPendingByConversation] = useState<Record<string, AttachmentDTO[]>>(() => readAllPending(user.id));
  const [choiceRequests, setChoiceRequests] = useState<Record<string, ChoiceRequestDTO>>({});
  const [choiceSubmitting, setChoiceSubmitting] = useState(false);
  const [choiceError, setChoiceError] = useState('');
  const [refillByConversation, setRefillByConversation] = useState<Record<string, Refill>>({});
  const [errorsByConversation, setErrorsByConversation] = useState<Record<string, string>>({});
  const [activities, setActivities] = useState<ConversationActivities>(() => parseUnreadActivities(safeGetItem(activityStorageKey)));
  const [, setTaskRevision] = useState(0);
  const [editingMessageId, setEditingMessageId] = useState<string>();
  const [deleteTarget, setDeleteTarget] = useState<MessageDTO>();
  const [renameConversationTarget, setRenameConversationTarget] = useState<ConversationDialogTarget>();
  const [shareTarget, setShareTarget] = useState<ConversationDTO>();
  const [deleteConversationTarget, setDeleteConversationTarget] = useState<ConversationDialogTarget>();
  const [drawer, setDrawer] = useState(false);
  const [drawerBackdropVisible, setDrawerBackdropVisible] = useState(false);
  const [sidebarCollapsed, setSidebarCollapsed] = useState(() => safeGetItem('chat-lite:sidebar-collapsed') === '1');
  const [searchOpen, setSearchOpen] = useState(false);
  const [jumpTarget, setJumpTarget] = useState<JumpTarget>();
  const [workspaceOpen, setWorkspaceOpen] = useState(false);
  const [viewerFile, setViewerFile] = useState<ViewerFile>();
  const [workspaces, setWorkspaces] = useState<Record<string, WorkspaceState>>({});
  const [imagePreview, setImagePreview] = useState<{ src: string; alt: string }>();
  const [studioOpen, setStudioOpen] = useState(() => safeGetItem(studioStorageKey) === '1');
  const [studioUnread, setStudioUnread] = useState(false);
  const [scrollIntent, setScrollIntent] = useState<ScrollIntent>(initialScroll);
  const [bottomNonce, setBottomNonce] = useState(0);
  const restoredRef = useRef(false);
  const currentRef = useRef<string | undefined>(undefined);
  const tasksRef = useRef<Map<string, ActiveTask>>(new Map());
  const stopRequestedRef = useRef(new Map<string, Promise<void>>());
  const keyAliasesRef = useRef<Map<string, string>>(new Map());
  const refillSequenceRef = useRef(0);
  const conversationCreationsRef = useRef<Map<string, Promise<string>>>(new Map());
  const workspaceRequestsRef = useRef(new Map<string, symbol>());
  const workspaceTurnsRef = useRef(new Map<string, Set<string>>());
  const searchTriggerRef = useRef<HTMLButtonElement | null>(null);
  const searchSelectionRef = useRef(0);
  const messagesByConversationRef = useRef(messagesByConversation);
  const messageWindowsRef = useRef(messageWindows);
  const olderRequestsRef = useRef(new Set<string>());
  const newerRequestsRef = useRef(new Set<string>());
  const messageLoadEpochRef = useRef<Record<string, number>>({});
  const pendingJumpRef = useRef<{ conversationId: string; messageId: string; selectionId: number } | null>(null);
  const drawerRef = useRef<HTMLDivElement | null>(null);
  const drawerBackdropRef = useRef<HTMLButtonElement | null>(null);
  const drawerGestureRef = useRef<DrawerGesture | null>(null);
  const drawerMotionRef = useRef<DrawerMotion>({ initialized: false, x: 0, progress: 0 });
  const drawerPhaseRef = useRef<DrawerPhase>('idle');
  const drawerSettleRef = useRef<DrawerSettle | null>(null);
  const drawerSettleTokenRef = useRef(0);
  const drawerStateRef = useRef(drawer);
  const drawerClickSuppressionRef = useRef<DrawerClickSuppression | null>(null);
  const drawerClickSuppressionTimerRef = useRef<number | null>(null);
  const [jumpReady, setJumpReady] = useState(false);

  useEffect(() => { drawerStateRef.current = drawer; }, [drawer]);

  useEffect(() => { saveAllPending(user.id, pendingByConversation); }, [user.id, pendingByConversation]);

  function nextRefillKey() {
    refillSequenceRef.current += 1;
    return refillSequenceRef.current;
  }

  useEffect(() => {
    const query = window.matchMedia(`(max-width: ${DRAWER_BREAKPOINT}px)`);
    const onViewportChange = () => {
      cancelDrawerGesture();
      cancelDrawerSettle();
      syncDrawerToCommittedState();
    };
    const removeQueryListener = registerMediaQueryChangeListener(query, onViewportChange);
    window.addEventListener('resize', onViewportChange);
    window.addEventListener('orientationchange', onViewportChange);
    const visualViewport = window.visualViewport;
    const removeVisualViewportListener = registerVisualViewportResizeListener(visualViewport, onViewportChange);
    syncDrawerToCommittedState();
    return () => {
      removeQueryListener();
      window.removeEventListener('resize', onViewportChange);
      window.removeEventListener('orientationchange', onViewportChange);
      removeVisualViewportListener();
    };
  }, []);

  function writeDrawerVisual(panel: HTMLDivElement, backdrop: HTMLButtonElement | null, x: number, progress: number) {
    const safeProgress = clamp(progress, 0, 1);
    panel.style.transform = `translate3d(${x}px, 0, 0)`;
    if (backdrop) backdrop.style.opacity = String(safeProgress);
    drawerMotionRef.current = { initialized: true, x, progress: safeProgress };
  }

  function clearDrawerSettleTimers(settle: DrawerSettle) {
    if (settle.frameId !== null) window.cancelAnimationFrame(settle.frameId);
    if (settle.timerId !== null) window.clearTimeout(settle.timerId);
    settle.frameId = null;
    settle.timerId = null;
  }

  function hideDrawerBackdrop(syncReactState = true) {
    const panel = drawerRef.current;
    const backdrop = drawerBackdropRef.current;
    if (panel) {
      const width = panel.getBoundingClientRect().width;
      const fallbackX = Number.isFinite(drawerMotionRef.current.x) ? drawerMotionRef.current.x : -width;
      const x = readVisualTransformX(panel, fallbackX);
      writeDrawerVisual(panel, backdrop, x, 0);
    } else if (backdrop) {
      backdrop.style.opacity = '0';
    }
    if (backdrop) {
      backdrop.style.visibility = 'hidden';
      backdrop.style.pointerEvents = 'none';
    }
    if (syncReactState) setDrawerBackdropVisible(false);
  }

  function cancelDrawerSettle() {
    const settle = drawerSettleRef.current;
    if (!settle) return;
    const panel = drawerRef.current;
    const backdrop = drawerBackdropRef.current;
    const width = panel?.getBoundingClientRect().width || 1;
    const currentX = panel ? readVisualTransformX(panel, drawerMotionRef.current.x) : drawerMotionRef.current.x;
    const currentProgress = clamp((currentX + width) / width, 0, 1);
    const currentOpacity = backdrop ? readVisualOpacity(backdrop, currentProgress) : currentProgress;
    clearDrawerSettleTimers(settle);
    drawerSettleRef.current = null;
    drawerSettleTokenRef.current += 1;
    drawerPhaseRef.current = 'idle';
    if (panel) {
      panel.style.transition = 'none';
      writeDrawerVisual(panel, backdrop, currentX, currentProgress);
    }
    if (backdrop) {
      backdrop.style.transition = 'none';
      backdrop.style.opacity = String(currentOpacity);
    }
  }

  function completeDrawerSettle(token: number) {
    const settle = drawerSettleRef.current;
    if (!settle || settle.token !== token || drawerPhaseRef.current !== 'settling') return;
    clearDrawerSettleTimers(settle);
    drawerSettleRef.current = null;
    drawerPhaseRef.current = 'idle';
    const panel = drawerRef.current;
    const backdrop = drawerBackdropRef.current;
    if (panel) {
      panel.style.transition = '';
      writeDrawerVisual(panel, backdrop, settle.targetX, settle.targetProgress);
    }
    if (backdrop) backdrop.style.transition = '';
    if (settle.targetOpen) {
      if (backdrop) {
        backdrop.style.visibility = 'visible';
        backdrop.style.pointerEvents = 'auto';
      }
      setDrawerBackdropVisible(true);
    } else {
      hideDrawerBackdrop(true);
    }
  }

  function settleDrawer(targetOpen: boolean, fast = false) {
    const panel = drawerRef.current;
    if (!panel || !window.matchMedia(`(max-width: ${DRAWER_BREAKPOINT}px)`).matches) return;
    cancelDrawerSettle();
    const backdrop = drawerBackdropRef.current;
    const width = panel.getBoundingClientRect().width;
    if (!width) return;
    const fallbackX = Number.isFinite(drawerMotionRef.current.x)
      ? drawerMotionRef.current.x
      : (targetOpen ? -width : 0);
    const currentX = readVisualTransformX(panel, fallbackX);
    const currentProgress = clamp((currentX + width) / width, 0, 1);
    const currentOpacity = backdrop ? readVisualOpacity(backdrop, currentProgress) : currentProgress;
    const targetX = targetOpen ? 0 : -width;
    const targetProgress = targetOpen ? 1 : 0;
    const distanceRatio = clamp(Math.abs(targetX - currentX) / width, 0, 1);
    const reduce = prefersReducedMotion();
    const duration = reduce
      ? 0
      : (fast ? DRAWER_FAST_SETTLE_MIN_DURATION : DRAWER_SETTLE_MIN_DURATION)
        + ((fast ? DRAWER_FAST_SETTLE_MAX_DURATION : DRAWER_SETTLE_MAX_DURATION)
          - (fast ? DRAWER_FAST_SETTLE_MIN_DURATION : DRAWER_SETTLE_MIN_DURATION)) * distanceRatio;
    const token = ++drawerSettleTokenRef.current;
    const settle: DrawerSettle = {
      token,
      targetOpen,
      targetX,
      targetProgress,
      duration,
      frameId: null,
      timerId: null,
    };
    drawerSettleRef.current = settle;
    drawerPhaseRef.current = 'settling';
    panel.style.transition = 'none';
    if (backdrop) backdrop.style.transition = 'none';
    writeDrawerVisual(panel, backdrop, currentX, currentProgress);
    if (backdrop) {
      const visibleDuringSettle = targetOpen || currentOpacity > 0;
      backdrop.style.visibility = visibleDuringSettle ? 'visible' : 'hidden';
      backdrop.style.pointerEvents = visibleDuringSettle ? 'auto' : 'none';
      backdrop.style.opacity = String(currentOpacity);
    }
    if (targetOpen || currentOpacity > 0) setDrawerBackdropVisible(true);
    else hideDrawerBackdrop(true);
    if (duration === 0) {
      writeDrawerVisual(panel, backdrop, targetX, targetProgress);
      completeDrawerSettle(token);
      return;
    }
    const moveToTarget = () => {
      if (drawerSettleRef.current?.token !== token || drawerPhaseRef.current !== 'settling') return;
      panel.style.transition = `transform ${duration * 1000}ms ${targetOpen ? 'cubic-bezier(0.22, 1, 0.36, 1)' : 'cubic-bezier(0.45, 0, 0.55, 1)'}`;
      if (backdrop) backdrop.style.transition = `opacity ${duration * 1000}ms ${targetOpen ? 'cubic-bezier(0.22, 1, 0.36, 1)' : 'cubic-bezier(0.45, 0, 0.55, 1)'}`;
      writeDrawerVisual(panel, backdrop, targetX, targetProgress);
    };
    if (typeof window.requestAnimationFrame === 'function') {
      settle.frameId = window.requestAnimationFrame(moveToTarget);
    } else {
      moveToTarget();
    }
    settle.timerId = window.setTimeout(() => completeDrawerSettle(token), duration * 1000 + 80);
  }

  function syncDrawerToCommittedState() {
    cancelDrawerSettle();
    const panel = drawerRef.current;
    const backdrop = drawerBackdropRef.current;
    const mobile = window.matchMedia(`(max-width: ${DRAWER_BREAKPOINT}px)`).matches;
    drawerPhaseRef.current = 'idle';
    if (!panel || !mobile) {
      if (panel) {
        panel.style.transition = '';
        panel.style.transform = '';
        panel.style.willChange = '';
      }
      if (backdrop) {
        backdrop.style.transition = '';
        backdrop.style.opacity = '';
        backdrop.style.visibility = '';
        backdrop.style.pointerEvents = '';
        backdrop.style.willChange = '';
      }
      drawerMotionRef.current = { initialized: false, x: 0, progress: 0 };
      setDrawerBackdropVisible(false);
      return;
    }
    const width = panel.getBoundingClientRect().width;
    if (!width) return;
    const open = drawerStateRef.current;
    panel.style.transition = 'none';
    if (backdrop) backdrop.style.transition = 'none';
    writeDrawerVisual(panel, backdrop, open ? 0 : -width, open ? 1 : 0);
    if (open) {
      if (backdrop) {
        backdrop.style.visibility = 'visible';
        backdrop.style.pointerEvents = 'auto';
      }
      setDrawerBackdropVisible(true);
    } else {
      hideDrawerBackdrop(true);
    }
    panel.style.transition = '';
    if (backdrop) backdrop.style.transition = '';
  }

  function drawerIsVisuallyOpen() {
    const panel = drawerRef.current;
    if (!panel) return drawerStateRef.current;
    const width = panel.getBoundingClientRect().width;
    if (!width) return drawerStateRef.current;
    const x = readVisualTransformX(panel, -width);
    return clamp((x + width) / width, 0, 1) > 0.02;
  }

  function clearDrawerClickSuppression() {
    const timer = drawerClickSuppressionTimerRef.current;
    if (timer !== null) window.clearTimeout(timer);
    drawerClickSuppressionTimerRef.current = null;
    drawerClickSuppressionRef.current = null;
  }

  function suppressNextDrawerClick(target: Element | null) {
    clearDrawerClickSuppression();
    if (!target) return;
    const expiresAt = Date.now() + 450;
    drawerClickSuppressionRef.current = { target, expiresAt };
    drawerClickSuppressionTimerRef.current = window.setTimeout(() => {
      drawerClickSuppressionRef.current = null;
      drawerClickSuppressionTimerRef.current = null;
    }, expiresAt - Date.now());
  }

  function setDrawerOpen(nextOpen: boolean, fast = false) {
    if (drawerStateRef.current === nextOpen) {
      if (drawerSettleRef.current?.targetOpen === nextOpen) return;
      const visualOpen = drawerIsVisuallyOpen();
      const panel = drawerRef.current;
      const width = panel?.getBoundingClientRect().width || 0;
      const progress = panel && width ? clamp((readVisualTransformX(panel, nextOpen ? -width : 0) + width) / width, 0, 1) : (visualOpen ? 1 : 0);
      const opacity = drawerBackdropRef.current ? readVisualOpacity(drawerBackdropRef.current, visualOpen ? 1 : 0) : visualOpen ? 1 : 0;
      const atTarget = nextOpen ? progress >= 0.999 : progress <= 0.001 && opacity <= 0.001;
      if (atTarget) return;
    }
    drawerStateRef.current = nextOpen;
    setDrawer(nextOpen);
    if (window.matchMedia(`(max-width: ${DRAWER_BREAKPOINT}px)`).matches) settleDrawer(nextOpen, fast);
  }

  function setDragStyles(gesture: DrawerGesture, active: boolean) {
    const panel = drawerRef.current;
    const backdrop = drawerBackdropRef.current;
    if (panel) {
      panel.style.transition = active ? 'none' : gesture.panelTransition;
      panel.style.willChange = active ? 'transform' : gesture.panelWillChange;
    }
    if (backdrop) {
      backdrop.style.transition = active ? 'none' : gesture.backdropTransition;
      backdrop.style.willChange = active ? 'opacity' : gesture.backdropWillChange;
    }
  }

  function releaseDrawerPointer(gesture: DrawerGesture) {
    const captureTarget = gesture.captureTarget;
    if (!captureTarget) return;
    try {
      if (!gesture.captureFailed && !captureTarget.hasPointerCapture(gesture.pointerId)) return;
      captureTarget.releasePointerCapture(gesture.pointerId);
    } catch { /* pointer capture may already be gone */ }
  }

  function clearDrawerGesture(gesture: DrawerGesture) {
    if (gesture.rafId !== null) window.cancelAnimationFrame(gesture.rafId);
    gesture.rafId = null;
    gesture.pendingSample = null;
    clearDrawerMotionSamples(gesture);
    setDragStyles(gesture, false);
    releaseDrawerPointer(gesture);
  }

  function writeDrawerSample(gesture: DrawerGesture, sample: DrawerPointerSample) {
    if (drawerGestureRef.current !== gesture || gesture.phase !== 'dragging') return;
    const panel = drawerRef.current;
    if (!panel) return;
    recordDrawerMotionSample(gesture, sample.clientX, sample.time);
    const dx = sample.clientX - gesture.startX;
    const x = clamp(gesture.startOffset + dx, -gesture.width, 0);
    writeDrawerVisual(panel, drawerBackdropRef.current, x, (x + gesture.width) / gesture.width);
  }

  function flushDrawerSample(gesture: DrawerGesture) {
    if (gesture.rafId !== null) window.cancelAnimationFrame(gesture.rafId);
    gesture.rafId = null;
    const sample = gesture.pendingSample;
    gesture.pendingSample = null;
    if (sample) writeDrawerSample(gesture, sample);
  }

  function scheduleDrawerSample(gesture: DrawerGesture, sample: DrawerPointerSample) {
    gesture.pendingSample = sample;
    if (gesture.rafId !== null) return;
    if (typeof window.requestAnimationFrame !== 'function') {
      flushDrawerSample(gesture);
      return;
    }
    gesture.rafId = window.requestAnimationFrame(() => {
      gesture.rafId = null;
      if (drawerGestureRef.current !== gesture || gesture.phase !== 'dragging') {
        gesture.pendingSample = null;
        return;
      }
      const latest = gesture.pendingSample;
      gesture.pendingSample = null;
      if (latest) writeDrawerSample(gesture, latest);
    });
  }

  function drawerTargetOpen(gesture: DrawerGesture, progress: number) {
    const threshold = gesture.direction === 'open' ? DRAWER_OPEN_THRESHOLD : DRAWER_CLOSE_THRESHOLD;
    return progress >= threshold;
  }

  function cancelDrawerGesture(settleDragging = true) {
    const gesture = drawerGestureRef.current;
    if (!gesture) return;
    const dragging = gesture.phase === 'dragging';
    if (dragging) flushDrawerSample(gesture);
    const progress = clamp(drawerMotionRef.current.progress, 0, 1);
    drawerGestureRef.current = null;
    clearDrawerGesture(gesture);
    drawerPhaseRef.current = 'idle';
    if (dragging && settleDragging) setDrawerOpen(drawerTargetOpen(gesture, progress));
    else if (!dragging) setDrawerOpen(drawerStateRef.current);
  }

  function finishDrawerGesture(latestSample: DrawerPointerSample | null = null) {
    const gesture = drawerGestureRef.current;
    if (!gesture) return;
    const startedOnBackdrop = Boolean(gesture.pointerDownTarget && drawerBackdropRef.current?.contains(gesture.pointerDownTarget));
    const dragging = gesture.phase === 'dragging';
    if (dragging && latestSample) gesture.pendingSample = latestSample;
    if (dragging) flushDrawerSample(gesture);
    const progress = clamp(drawerMotionRef.current.progress, 0, 1);
    if (!dragging) {
      drawerGestureRef.current = null;
      clearDrawerGesture(gesture);
      drawerPhaseRef.current = 'idle';
      if (startedOnBackdrop) setDrawerOpen(false);
      else setDrawerOpen(drawerStateRef.current);
      return;
    }
    const prediction = projectedDrawerProgress(gesture, progress, gesture.width, prefersReducedMotion());
    const targetOpen = drawerTargetOpen(gesture, prediction.progress);
    drawerGestureRef.current = null;
    clearDrawerGesture(gesture);
    drawerPhaseRef.current = 'idle';
    suppressNextDrawerClick(gesture.pointerDownTarget);
    setDrawerOpen(targetOpen, prediction.isFling);
  }

  function handleDrawerPointerDown(event: ReactPointerEvent<HTMLDivElement>) {
    clearDrawerClickSuppression();
    if (!window.matchMedia(`(max-width: ${DRAWER_BREAKPOINT}px)`).matches || !event.isPrimary || drawerGestureRef.current) return;
    const panel = drawerRef.current;
    const target = event.target instanceof Node ? event.target : null;
    const pointerDownTarget = event.target instanceof Element ? event.target : null;
    const opening = !drawerIsVisuallyOpen();
    const element = target instanceof Element ? target : target?.parentElement || null;
    if (opening ? !isChatContentTarget(element) || isOpenGestureExcluded(element) : isCloseGestureExcluded(element)) return;
    if (!panel) return;
    const width = panel.getBoundingClientRect().width;
    if (!width) return;
    cancelDrawerSettle();
    const currentX = readVisualTransformX(panel, opening ? -width : 0);
    const gesture: DrawerGesture = {
      direction: opening ? 'open' : 'close',
      pointerId: event.pointerId,
      pointerDownTarget,
      startX: event.clientX,
      startY: event.clientY,
      startOffset: clamp(currentX, -width, 0),
      width,
      phase: 'candidate',
      captureTarget: null,
      captureFailed: false,
      panelTransition: panel.style.transition,
      backdropTransition: drawerBackdropRef.current?.style.transition || '',
      previousSampleX: null,
      previousSampleTime: null,
      lastSampleX: null,
      lastSampleTime: null,
      startSampleTime: performance.now(),
      pendingSample: null,
      rafId: null,
      panelWillChange: panel.style.willChange,
      backdropWillChange: drawerBackdropRef.current?.style.willChange || '',
    };
    drawerGestureRef.current = gesture;
    drawerPhaseRef.current = 'candidate';
    let captureTarget: HTMLElement = isPointerCaptureElement(event.target) ? event.target : event.currentTarget;
    let captureFailed = false;
    try {
      captureTarget.setPointerCapture(event.pointerId);
    } catch {
      if (captureTarget !== event.currentTarget) {
        captureTarget = event.currentTarget;
        try {
          captureTarget.setPointerCapture(event.pointerId);
        } catch {
          captureFailed = true;
        }
      } else {
        captureFailed = true;
      }
    }
    gesture.captureTarget = captureTarget;
    gesture.captureFailed = captureFailed;
  }

  function handleDrawerPointerMove(event: ReactPointerEvent<HTMLDivElement>) {
    const gesture = drawerGestureRef.current;
    if (!gesture || gesture.pointerId !== event.pointerId) return;
    const sample = readLatestDrawerPointerSample(event);
    const dx = sample.clientX - gesture.startX;
    const dy = sample.clientY - gesture.startY;
    if (gesture.phase === 'candidate') {
      if (Math.max(Math.abs(dx), Math.abs(dy)) < DRAWER_ACTIVATION_DISTANCE) return;
      if (Math.abs(dy) > Math.abs(dx) || (gesture.direction === 'open' ? dx <= 0 : dx >= 0)) {
        cancelDrawerGesture(false);
        return;
      }
      gesture.phase = 'dragging';
      drawerPhaseRef.current = 'dragging';
      setDragStyles(gesture, true);
      const backdrop = drawerBackdropRef.current;
      if (backdrop) {
        backdrop.style.visibility = 'visible';
        backdrop.style.pointerEvents = gesture.direction === 'open' ? 'none' : 'auto';
      }
    }
    event.preventDefault();
    event.stopPropagation();
    setDragStyles(gesture, true);
    scheduleDrawerSample(gesture, sample);
  }

  function handleDrawerPointerUp(event: ReactPointerEvent<HTMLDivElement>) {
    const gesture = drawerGestureRef.current;
    if (!gesture || gesture.pointerId !== event.pointerId) return;
    finishDrawerGesture(gesture.phase === 'dragging' ? readLatestDrawerPointerSample(event) : null);
  }

  function handleDrawerPointerCancel(event: ReactPointerEvent<HTMLDivElement>) {
    const gesture = drawerGestureRef.current;
    if (!gesture || gesture.pointerId !== event.pointerId) return;
    cancelDrawerGesture(true);
  }

  function handleDrawerLostPointerCapture(event: ReactPointerEvent<HTMLDivElement>) {
    const gesture = drawerGestureRef.current;
    if (!gesture || gesture.pointerId !== event.pointerId) return;
    cancelDrawerGesture(true);
  }

  function suppressDrawerClick(event: ReactMouseEvent<HTMLDivElement>) {
    const suppression = drawerClickSuppressionRef.current;
    if (!suppression) return;
    if (Date.now() >= suppression.expiresAt) {
      clearDrawerClickSuppression();
      return;
    }
    const target = event.target instanceof Element ? event.target : null;
    if (!isSameDrawerClickTarget(target, suppression.target)) {
      clearDrawerClickSuppression();
      return;
    }
    clearDrawerClickSuppression();
    event.preventDefault();
    event.stopPropagation();
  }

  useEffect(() => {
    if (!drawer) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      setDrawerOpen(false);
    };
    document.addEventListener('keydown', onKeyDown);
    return () => document.removeEventListener('keydown', onKeyDown);
  }, [drawer]);

  useEffect(() => () => {
    clearDrawerClickSuppression();
    cancelDrawerGesture(false);
    cancelDrawerSettle();
  }, []);

  const currentKey = current || EMPTY_CONVERSATION_KEY;
  const currentConversationId = conversationIdForKey(current);
  const workspace = currentConversationId ? workspaces[currentConversationId] : undefined;
  const { usage: contextUsage, refresh: refreshContextUsage, acceptStream: acceptContextUsage, forget: forgetContextUsage } = useContextUsage(currentConversationId);
  const messages = messagesByConversation[currentKey] || [];
  const pending = pendingByConversation[currentKey] || EMPTY_ATTACHMENTS;
  const refill = refillByConversation[currentKey];
  const currentTask = tasksRef.current.get(currentKey);
  const hasStreamingMessage = messages.some(message => message.status === 'streaming');
  const conversationStreaming = activities[currentKey]?.status === 'streaming' || hasStreamingMessage;
  const interactionBusy = Boolean(currentTask) || conversationStreaming;
  const actionsDisabled = interactionBusy || Boolean(editingMessageId) || Boolean(deleteTarget);
  const err = errorsByConversation[currentKey] || '';

  const loadWorkspace = useCallback(async (conversationId: string, supersede = false) => {
    const requests = workspaceRequestsRef.current;
    if (!supersede && requests.has(conversationId)) return;
    const request = Symbol();
    requests.set(conversationId, request);
    setWorkspaces(cache => ({ ...cache, [conversationId]: { data: cache[conversationId]?.data, loading: true } }));
    try {
      const nextWorkspace = (await api.workspace(conversationId)).workspace;
      if (requests.get(conversationId) !== request) return;
      if (nextWorkspace.conversationId !== conversationId) throw new Error('工作区会话不匹配');
      setWorkspaces(cache => ({ ...cache, [conversationId]: { data: nextWorkspace, loading: false } }));
    } catch (error) {
      if (requests.get(conversationId) !== request) return;
      const message = error instanceof Error ? error.message : '工作区读取失败';
      setWorkspaces(cache => ({ ...cache, [conversationId]: { data: cache[conversationId]?.data, loading: false, error: message } }));
    } finally {
      if (requests.get(conversationId) === request) requests.delete(conversationId);
    }
  }, []);

  const refreshWorkspaceAfterTurn = useCallback((conversationId: string, turnId?: string) => {
    if (turnId) {
      const turns = workspaceTurnsRef.current.get(conversationId) || new Set<string>();
      if (turns.has(turnId)) return;
      turns.add(turnId);
      if (turns.size > 64) turns.delete(turns.values().next().value!);
      workspaceTurnsRef.current.set(conversationId, turns);
    }
    // A request started before the server finished may not include its outputs.
    void loadWorkspace(conversationId, true);
  }, [loadWorkspace]);

  function openWorkspace() {
    if (!currentConversationId) return;
    setWorkspaceOpen(true);
  }

  function openViewerFile(file: ViewerFile) {
    setWorkspaceOpen(false);
    setViewerFile(file);
    // 窄桌面下先收起左侧栏，避免三段并排把聊天区压得过窄。
    if (typeof window !== 'undefined' && window.innerWidth >= 800 && window.innerWidth < 1240) setSidebarCollapsed(true);
  }

  async function uploadImage(file: File) {
    const uploadKey = currentRef.current || EMPTY_CONVERSATION_KEY;
    // 上传前先压缩大图（最长边 2048、WebP），失败时回退原文件。
    const uploadFile = await compressImageFile(file);
    const validationError = getUploadValidationError(uploadFile);
    if (validationError) {
      setConversationError(resolveKey(uploadKey), validationError);
      return;
    }
    try {
      const conversationId = await ensureUploadConversation(uploadKey);
      const result = await api.upload(uploadFile, conversationId);
      const targetKey = resolveKey(uploadKey);
      setPendingByConversation(cache => ({ ...cache, [targetKey]: [...(cache[targetKey] || []), result.attachment] }));
    } catch (cause) {
      setConversationError(resolveKey(uploadKey), cause instanceof Error ? `上传失败：${cause.message}` : '上传失败，请重试');
    }
  }

  async function createNewConversation() {
    const conversation = (await api.createConversation()).conversation;
    setConvs(currentConversations => [
      ...currentConversations.filter(candidate => candidate.pinned_at),
      conversation,
      ...currentConversations.filter(candidate => !candidate.pinned_at),
    ]);
    selectConversation(conversation.id);
  }

  useEffect(() => {
    if (workspaceOpen && currentConversationId) void loadWorkspace(currentConversationId);
  }, [workspaceOpen, currentConversationId, loadWorkspace]);

  function bumpTasks() {
    setTaskRevision(revision => revision + 1);
  }

  function updateMessages(key: string, update: (messages: MessageDTO[]) => MessageDTO[]) {
    const next = { ...messagesByConversationRef.current, [key]: update(messagesByConversationRef.current[key] || []) };
    messagesByConversationRef.current = next;
    setMessagesByConversation(next);
  }

  function commitMessages(key: string, messages: MessageDTO[]) {
    const next = { ...messagesByConversationRef.current, [key]: messages };
    messagesByConversationRef.current = next;
    setMessagesByConversation(next);
  }

  function commitWindow(key: string, messageWindow: MessageWindow) {
    const next = { ...messageWindowsRef.current, [key]: messageWindow };
    messageWindowsRef.current = next;
    setMessageWindows(next);
  }

  function bumpMessageEpoch(conversationId: string) {
    const next = (messageLoadEpochRef.current[conversationId] || 0) + 1;
    messageLoadEpochRef.current[conversationId] = next;
    return next;
  }

  function noteMessageLoadError(conversationId: string, error: unknown) {
    if (error instanceof Error && /404|会话不存在|文件不存在/.test(error.message)) clearDeletedConversation(conversationId);
  }

  function applyMessageActivity(conversationId: string, loaded: MessageDTO[]) {
    const stillStreaming = loaded.some(message => message.status === 'streaming');
    setActivities(currentActivities => {
      if (stillStreaming) {
        return transitionConversationActivity(currentActivities, conversationId, 'streaming', currentRef.current === conversationId);
      }
      if (currentActivities[conversationId]?.status !== 'streaming') return currentActivities;
      const latestAssistant = [...loaded].reverse().find(message => message.role === 'assistant');
      if (latestAssistant?.status === 'completed') {
        return transitionConversationActivity(currentActivities, conversationId, 'completed', currentRef.current === conversationId);
      }
      if (latestAssistant?.status === 'error' || latestAssistant?.status === 'interrupted') {
        return transitionConversationActivity(currentActivities, conversationId, 'error', currentRef.current === conversationId);
      }
      return currentActivities;
    });
  }

  function flushTaskDelta(task: ActiveTask) {
    const pending = drainConversationDelta(task, deltaFlushScheduler);
    if (!pending) return;
    const targetKey = resolveKey(pending.targetKey);
    const targetMessages = messagesByConversationRef.current[targetKey] || [];
    const current = targetMessages.find(message => message.id === pending.assistantId);
    // 内容越长，单次 Markdown 解析越重；按体积降低刷新频率，避免长时间占满主线程。
    streamingRenderChars = (current?.content.length || 0) + pending.text.length;
    // 流式增量属于非紧急更新，交给过渡调度，保证输入与滚动始终可响应。
    startTransition(() => {
      updateMessages(targetKey, currentMessages => currentMessages.map(message => message.id === pending.assistantId
        ? { ...message, content: message.content + pending.text }
        : message));
    });
  }

  function queueTaskDelta(task: ActiveTask, text: string, targetKey: string, assistantId: string) {
    const delta = { text, targetKey: resolveKey(targetKey), assistantId };
    if (!enqueueConversationDelta(task, delta, deltaFlushScheduler, () => flushTaskDelta(task))) {
      flushTaskDelta(task);
      enqueueConversationDelta(task, delta, deltaFlushScheduler, () => flushTaskDelta(task));
    }
  }

  function setConversationError(key: string, error: string) {
    setErrorsByConversation(errors => error
      ? { ...errors, [key]: error }
      : removeRecordValue(errors, key));
  }

  function resolveKey(key: string) {
    let resolved = key;
    const visited = new Set<string>();
    while (keyAliasesRef.current.has(resolved) && !visited.has(resolved)) {
      visited.add(resolved);
      resolved = keyAliasesRef.current.get(resolved) as string;
    }
    return resolved;
  }

  function setActivity(key: string, status: 'streaming' | 'completed' | 'error') {
    const isOpen = (currentRef.current || EMPTY_CONVERSATION_KEY) === key;
    setActivities(currentActivities => transitionConversationActivity(currentActivities, key, status, isOpen));
  }

  function removeTask(task: ActiveTask) {
    flushTaskDelta(task);
    for (const [key, candidate] of tasksRef.current) {
      if (candidate === task) {
        tasksRef.current.delete(key);
        bumpTasks();
        return;
      }
    }
  }

  function migrateConversationKey(fromKey: string, toKey: string) {
    if (fromKey === toKey) return;
    moveDraft(user.id, fromKey, toKey);
    keyAliasesRef.current.set(fromKey, toKey);
    const creation = conversationCreationsRef.current.get(fromKey);
    if (creation) {
      conversationCreationsRef.current.delete(fromKey);
      conversationCreationsRef.current.set(toKey, creation);
    }
    const movedMessages = moveRecordValue(messagesByConversationRef.current, fromKey, toKey);
    messagesByConversationRef.current = movedMessages;
    setMessagesByConversation(movedMessages);
    const movedWindows = moveRecordValue(messageWindowsRef.current, fromKey, toKey);
    messageWindowsRef.current = movedWindows;
    setMessageWindows(movedWindows);
    if (fromKey in messageLoadEpochRef.current) {
      messageLoadEpochRef.current[toKey] = messageLoadEpochRef.current[fromKey];
      delete messageLoadEpochRef.current[fromKey];
    }
    setPendingByConversation(cache => moveRecordValue(cache, fromKey, toKey));
    setRefillByConversation(cache => moveRecordValue(cache, fromKey, toKey));
    setErrorsByConversation(cache => moveRecordValue(cache, fromKey, toKey));
    setActivities(currentActivities => migrateConversationActivity(currentActivities, fromKey, toKey));
    const task = tasksRef.current.get(fromKey);
    if (task) {
      tasksRef.current.delete(fromKey);
      tasksRef.current.set(toKey, task);
      bumpTasks();
    }
    if ((currentRef.current || EMPTY_CONVERSATION_KEY) === fromKey) {
      currentRef.current = toKey;
      setCurrent(toKey);
    }
  }

  async function ensureUploadConversation(uploadKey: string) {
    uploadKey = resolveKey(uploadKey);
    const existing = conversationIdForKey(uploadKey);
    if (existing) return existing;
    if (!conversationCreationsRef.current.has(uploadKey)) {
      conversationCreationsRef.current.set(uploadKey, (async () => {
        const conversation = (await api.createConversation()).conversation;
        setConvs(currentConversations => [conversation, ...currentConversations]);
        migrateConversationKey(resolveKey(uploadKey), conversation.id);
        return conversation.id;
      })());
    }
    const pending = conversationCreationsRef.current.get(uploadKey)!;
    try {
      return await pending;
    } finally {
      for (const [key, creation] of conversationCreationsRef.current) {
        if (creation === pending) conversationCreationsRef.current.delete(key);
      }
    }
  }

  function removeConversationState(key: string) {
    removeDraft(user.id, key);
    const task = tasksRef.current.get(key);
    if (task) {
      flushTaskDelta(task);
      task.controller.abort();
      task.finish?.();
    }
    tasksRef.current.delete(key);
    bumpMessageEpoch(key);
    const remainingMessages = removeRecordValue(messagesByConversationRef.current, key);
    messagesByConversationRef.current = remainingMessages;
    setMessagesByConversation(remainingMessages);
    const remainingWindows = removeRecordValue(messageWindowsRef.current, key);
    messageWindowsRef.current = remainingWindows;
    setMessageWindows(remainingWindows);
    setPendingByConversation(cache => removeRecordValue(cache, key));
    setRefillByConversation(cache => removeRecordValue(cache, key));
    setErrorsByConversation(cache => removeRecordValue(cache, key));
    setActivities(currentActivities => removeConversationActivity(currentActivities, key));
    bumpTasks();
  }

  function clearDeletedConversation(conversationId: string) {
    forgetContextUsage(conversationId);
    workspaceRequestsRef.current.delete(conversationId);
    workspaceTurnsRef.current.delete(conversationId);
    setWorkspaces(cache => removeRecordValue(cache, conversationId));
    removeConversationState(conversationId);
    if (currentRef.current === conversationId) {
      currentRef.current = undefined;
      keyAliasesRef.current.delete(EMPTY_CONVERSATION_KEY);
      safeRemoveItem(storageKey);
      setCurrent(undefined);
      setWorkspaceOpen(false);
    }
  }

  const refreshConversations = async () => {
    const result = await api.listConversations();
    setConvs(result.conversations);
    return result.conversations;
  };

  async function loadLatest(conversationId?: string, propagateError = false, isRelevant?: () => boolean) {
    if (!conversationId) return;
    if (tasksRef.current.has(conversationId)) return messagesByConversationRef.current[conversationId];
    const epoch = bumpMessageEpoch(conversationId);
    let result: MessagePage | undefined;
    try {
      result = await fetchMessagePage(conversationId);
    } catch (error) {
      if (isRelevant && !isRelevant()) return;
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      noteMessageLoadError(conversationId, error);
      if (propagateError) throw error;
      return;
    }
    if (!result || (isRelevant && !isRelevant())) return result?.messages;
    if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return result.messages;
    if (tasksRef.current.has(conversationId) || stopRequestedRef.current.has(conversationId)) return result.messages;
    commitMessages(conversationId, result.messages);
    commitWindow(conversationId, { hasOlder: result.hasOlder, hasNewer: result.hasNewer });
    applyMessageActivity(conversationId, result.messages);
    return result.messages;
  }

  const refreshMessages = async (conversationId?: string, propagateError = false, isRelevant?: () => boolean) => {
    if (!conversationId) return;
    if (tasksRef.current.has(conversationId)) return messagesByConversationRef.current[conversationId];
    if (messageWindowsRef.current[conversationId]?.hasNewer) return messagesByConversationRef.current[conversationId];
    const epoch = messageLoadEpochRef.current[conversationId] || 0;
    let result: MessagePage | undefined;
    try {
      result = await fetchMessagePage(conversationId);
    } catch (error) {
      if (isRelevant && !isRelevant()) return;
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      noteMessageLoadError(conversationId, error);
      if (propagateError) throw error;
      return;
    }
    if (!result || (isRelevant && !isRelevant())) return result?.messages;
    if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return result.messages;
    if (tasksRef.current.has(conversationId) || stopRequestedRef.current.has(conversationId)) return result.messages;
    if (messageWindowsRef.current[conversationId]?.hasNewer) return messagesByConversationRef.current[conversationId];
    const existing = messagesByConversationRef.current[conversationId] || [];
    const merged = result.messages.length === 0 ? [] : mergeLatestMessages(existing, result.messages);
    const keptOlder = result.messages.length > 0 && merged[0]?.id !== result.messages[0]?.id;
    const previous = messageWindowsRef.current[conversationId];
    commitMessages(conversationId, merged);
    commitWindow(conversationId, {
      hasOlder: result.messages.length === 0 ? false : (keptOlder ? previous?.hasOlder === true : result.hasOlder),
      hasNewer: result.messages.length === 0 ? false : result.hasNewer,
    });
    applyMessageActivity(conversationId, result.messages);
    return merged;
  };

  async function reconcileLostTerminal(conversationId: string, task: ActiveTask) {
    const { serverAssistantId, turnId } = task;
    if (!serverAssistantId || task.streamTerminal) return;
    const isPending = () => !task.controller.signal.aborted &&
      !(turnId && workspaceTurnsRef.current.get(conversationId)?.has(turnId)) &&
      conversationId in messagesByConversationRef.current &&
      !tasksRef.current.has(conversationId);
    // A failed reader is not a server terminal event. Check the acknowledged
    // assistant row rather than taking a workspace snapshot before publication.
    for (const delay of [1000, 2000, 4000, 8000, 16000]) {
      if (!isPending()) return;
      await new Promise<void>(resolve => window.setTimeout(resolve, delay));
      if (!isPending()) return;
      try {
        const { messages: loaded } = await fetchMessagePage(conversationId, { around: serverAssistantId });
        if (!isPending()) return;
        const status = loaded.find(message => message.id === serverAssistantId && message.role === 'assistant')?.status;
        if (status === 'completed' || status === 'interrupted' || status === 'error') {
          refreshWorkspaceAfterTurn(conversationId, turnId);
          await refreshMessages(conversationId);
          return;
        }
      } catch (error) {
        if (isMissingMessage(error) || (error instanceof Error && /会话不存在/.test(error.message))) return;
      }
    }
  }

  async function loadAround(conversationId: string, messageId: string, isViewCurrent: () => boolean, isSelectionActive: () => boolean) {
    const epoch = bumpMessageEpoch(conversationId);
    let result: MessagePage | undefined;
    try {
      result = await fetchMessagePage(conversationId, { around: messageId });
    } catch (error) {
      if (!isSelectionActive()) return;
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      const message = error instanceof Error ? error.message : '消息加载失败';
      const conversationMissing = /404|会话不存在|文件不存在/.test(message);
      const messageMissing = /消息不存在|消息已不存在/.test(message);
      if (conversationMissing && !messageMissing) noteMessageLoadError(conversationId, error);
      setJumpTarget(currentTarget => currentTarget?.conversationId === conversationId && currentTarget.messageId === messageId ? undefined : currentTarget);
      setJumpReady(false);
      const targetKey = currentRef.current === conversationId ? conversationId : EMPTY_CONVERSATION_KEY;
      setConversationError(targetKey, conversationMissing || messageMissing ? '消息已不存在' : message);
      return;
    }
    if (!isViewCurrent() || (messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
    if (tasksRef.current.has(conversationId)) return;
    if (!result.messages.some(message => message.id === messageId)) {
      setJumpTarget(currentTarget => currentTarget?.conversationId === conversationId && currentTarget.messageId === messageId ? undefined : currentTarget);
      setJumpReady(false);
      setConversationError(conversationId, '消息已不存在');
      return;
    }
    commitMessages(conversationId, result.messages);
    commitWindow(conversationId, { hasOlder: result.hasOlder, hasNewer: result.hasNewer });
    setJumpReady(true);
  }

  async function loadOlder(conversationId: string) {
    if (olderRequestsRef.current.has(conversationId)) return;
    if (!messageWindowsRef.current[conversationId]?.hasOlder) return;
    const existing = messagesByConversationRef.current[conversationId] || [];
    const earliest = existing[0];
    if (!earliest) return;
    const epoch = messageLoadEpochRef.current[conversationId] || 0;
    olderRequestsRef.current.add(conversationId);
    try {
      const result = await fetchMessagePage(conversationId, { before: earliest.id });
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      const current = messagesByConversationRef.current[conversationId] || [];
      if (current[0]?.id !== earliest.id) return;
      const seen = new Set(current.map(message => message.id));
      const older = result.messages.filter(message => !seen.has(message.id));
      if (older.length > 0) commitMessages(conversationId, [...older, ...current]);
      commitWindow(conversationId, {
        hasOlder: result.hasOlder,
        hasNewer: messageWindowsRef.current[conversationId]?.hasNewer === true,
      });
    } catch (error) {
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      if (isMissingMessage(error)) {
        commitWindow(conversationId, {
          hasOlder: false,
          hasNewer: messageWindowsRef.current[conversationId]?.hasNewer === true,
        });
        return;
      }
      noteMessageLoadError(conversationId, error);
    } finally {
      olderRequestsRef.current.delete(conversationId);
    }
  }

  async function loadNewer(conversationId: string) {
    if (newerRequestsRef.current.has(conversationId)) return;
    if (!messageWindowsRef.current[conversationId]?.hasNewer) return;
    const existing = messagesByConversationRef.current[conversationId] || [];
    const latest = existing[existing.length - 1];
    if (!latest) return;
    const epoch = messageLoadEpochRef.current[conversationId] || 0;
    newerRequestsRef.current.add(conversationId);
    try {
      const result = await fetchMessagePage(conversationId, { after: latest.id });
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      const current = messagesByConversationRef.current[conversationId] || [];
      if (current[current.length - 1]?.id !== latest.id) return;
      const seen = new Set(current.map(message => message.id));
      const newer = result.messages.filter(message => !seen.has(message.id));
      if (newer.length > 0) commitMessages(conversationId, [...current, ...newer]);
      commitWindow(conversationId, {
        hasOlder: messageWindowsRef.current[conversationId]?.hasOlder === true,
        hasNewer: result.hasNewer,
      });
    } catch (error) {
      if ((messageLoadEpochRef.current[conversationId] || 0) !== epoch) return;
      if (isMissingMessage(error)) {
        commitWindow(conversationId, {
          hasOlder: messageWindowsRef.current[conversationId]?.hasOlder === true,
          hasNewer: false,
        });
        return;
      }
      noteMessageLoadError(conversationId, error);
    } finally {
      newerRequestsRef.current.delete(conversationId);
    }
  }

  useEffect(() => {
    if (!currentConversationId || tasksRef.current.has(currentConversationId)) return;
    if (!messages.some(message => message.status === 'streaming')) return;
    const conversationId = currentConversationId;
    const timer = window.setInterval(() => {
      if (tasksRef.current.has(conversationId) || stopRequestedRef.current.has(conversationId)) return;
      void refreshMessages(conversationId);
    }, 1500);
    return () => window.clearInterval(timer);
  }, [currentConversationId, messages]);

  const refreshAll = async () => {
    const list = await refreshConversations();
    const active = conversationIdForKey(currentRef.current);
    if (active && !list.some(conversation => conversation.id === active)) {
      clearDeletedConversation(active);
      return;
    }
    await Promise.all([refreshMessages(active), active ? refreshContextUsage(active) : undefined]);
  };

  useEffect(() => { currentRef.current = current; }, [current]);

  useEffect(() => {
    if (currentConversationId) safeSetItem(storageKey, currentConversationId);
  }, [currentConversationId, storageKey]);

  useEffect(() => {
    safeSetItem(activityStorageKey, serializeUnreadActivities(activities));
  }, [activities, activityStorageKey]);

  useEffect(() => {
    if (studioOpen) safeSetItem(studioStorageKey, '1');
    else safeRemoveItem(studioStorageKey);
  }, [studioOpen, studioStorageKey]);

  function toggleSidebar() {
    const next = !sidebarCollapsed;
    setSidebarCollapsed(next);
    safeSetItem('chat-lite:sidebar-collapsed', next ? '1' : '0');
  }

  useEffect(() => {
    const markSeen = () => {
      try { localStorage.setItem(studioSeenKey, String(Date.now())); } catch { /* ignore */ }
      setStudioUnread(false);
    };
    markSeen();
    if (studioOpen) return;
    let stopped = false;
    const check = async () => {
      if (document.visibilityState !== 'visible') return;
      try {
        const data = await api.listStudioImages({ limit: 6 }) as { images?: Array<{ status?: string; created_at?: string }> };
        const images = Array.isArray(data.images) ? data.images : [];
        const seenAt = Number(localStorage.getItem(studioSeenKey)) || 0;
        const fresh = images.some(image => {
          if (image.status !== 'succeeded') return false;
          const created = Date.parse(String(image.created_at || ''));
          return Number.isFinite(created) && created > seenAt;
        });
        if (!stopped) setStudioUnread(fresh);
      } catch { /* ignore polling errors */ }
    };
    const onVisibility = () => { if (document.visibilityState === 'visible') void check(); };
    const timer = window.setInterval(check, 15000);
    document.addEventListener('visibilitychange', onVisibility);
    void check();
    return () => {
      stopped = true;
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [studioOpen, studioSeenKey]);

  useEffect(() => {
    if (!current) return;
    setActivities(currentActivities => clearConversationUnread(currentActivities, current));
  }, [current]);

  useEffect(() => {
    if (restoredRef.current) return;
    restoredRef.current = true;
    void (async () => {
      const list = await refreshConversations();
      const saved = safeGetItem(storageKey);
      if (saved && list.some(conversation => conversation.id === saved)) {
        setScrollIntent('bottom');
        currentRef.current = saved;
        setCurrent(saved);
      } else if (!saved && list.length === 1) {
        setScrollIntent('bottom');
        currentRef.current = list[0].id;
        setCurrent(list[0].id);
      }
    })().catch(error => setConversationError(EMPTY_CONVERSATION_KEY, error instanceof Error ? error.message : '会话加载失败'));
  }, [storageKey]);

  useEffect(() => {
    setEditingMessageId(undefined);
    setDeleteTarget(undefined);
    const conversationId = conversationIdForKey(current);
    if (!conversationId) return;
    const pending = pendingJumpRef.current;
    if (pending && pending.conversationId === conversationId) {
      pendingJumpRef.current = null;
      const selectionId = pending.selectionId;
      const isSelectionActive = () => searchSelectionRef.current === selectionId;
      const isViewCurrent = () => isSelectionActive() && currentRef.current === conversationId;
      const cached = messagesByConversationRef.current[conversationId] || [];
      if (cached.some(message => message.id === pending.messageId)) {
        setJumpReady(true);
        return;
      }
      void loadAround(conversationId, pending.messageId, isViewCurrent, isSelectionActive);
      return;
    }
    void loadLatest(conversationId);
  }, [current]);

  useEffect(() => {
    const onThemeAi = (event: Event) => {
      const detail = (event as CustomEvent<{ mode?: string; themeId?: string; themeName?: string }>).detail || {};
      const prompt = detail.mode === 'edit'
        ? `请用内置创建主题技能修改主题「${detail.themeName || ''}」（唯一标识 id=${detail.themeId || ''}）：`
        : '请用内置创建主题技能帮我创建一套新的界面主题：';
      void (async () => {
        try {
          await api.installSkill('builtin_theme_creator');
          window.dispatchEvent(new Event('chat-lite-skills-changed'));
          const conversation = (await api.createConversation('主题设计')).conversation;
          setConvs(current => [
            ...current.filter(item => item.pinned_at),
            conversation,
            ...current.filter(item => !item.pinned_at),
          ]);
          selectConversation(conversation.id);
          setRefillByConversation(cache => ({
            ...cache,
            [conversation.id]: {
              text: prompt,
              key: nextRefillKey(),
              skills: [{ id: 'builtin_theme_creator', name: 'theme-creator' }],
            },
          }));
          window.setTimeout(() => { document.querySelector<HTMLTextAreaElement>('.chat-prompt')?.focus(); }, 120);
        } catch (cause) {
          setConversationError(currentRef.current || EMPTY_CONVERSATION_KEY, cause instanceof Error ? cause.message : '打开 AI 主题会话失败');
        }
      })();
    };
    window.addEventListener('chat-lite-theme-ai', onThemeAi);
    return () => window.removeEventListener('chat-lite-theme-ai', onThemeAi);
  }, []);

  useEffect(() => {
    let lastFocusRefresh = 0;
    // 窗口聚焦/回到前台时才刷新，并做 5 秒节流，避免连续切换窗口反复拉取列表、消息和用量。
    const refreshOnReturn = () => {
      if (document.visibilityState !== 'visible') return;
      const now = Date.now();
      if (now - lastFocusRefresh < 5000) return;
      lastFocusRefresh = now;
      void refreshAll().catch(() => undefined);
    };

    if (typeof EventSource === 'undefined') {
      window.addEventListener('focus', refreshOnReturn);
      document.addEventListener('visibilitychange', refreshOnReturn);
      return () => {
        window.removeEventListener('focus', refreshOnReturn);
        document.removeEventListener('visibilitychange', refreshOnReturn);
      };
    }

    const events = new EventSource('/api/events', { withCredentials: true });
    const onConversationsChanged = () => { void refreshConversations().catch(() => undefined); };
    const onMessagesChanged = (event: MessageEvent) => {
      const data = parseEventData(event);
      const conversationId = data.conversationId;
      if (!conversationId) return;
      const localTask = tasksRef.current.get(conversationId);
      const isTerminal = data.reason === 'assistant_completed' || data.reason === 'assistant_error' || data.reason === 'assistant_interrupted';
      if (isTerminal) {
        if (conversationId === currentRef.current) void refreshContextUsage(conversationId);
        // Closing or cancelling the local reader must not hide the actual server terminal.
        refreshWorkspaceAfterTurn(conversationId, data.turnId);
      }
      if (!localTask) {
        if (data.reason === 'user_message' || data.reason === 'user_message_edited') setActivity(conversationId, 'streaming');
        if (data.reason === 'assistant_completed') setActivity(conversationId, 'completed');
        if (data.reason === 'assistant_error' || data.reason === 'assistant_interrupted') setActivity(conversationId, 'error');
        if (data.reason === 'pair_deleted') {
          const removedIds = new Set([data.userMessageId, data.messageId].filter((id): id is string => typeof id === 'string' && id.length > 0));
          const currentMessages = messagesByConversationRef.current[conversationId] || [];
          if (removedIds.size > 0 && currentMessages.some(message => removedIds.has(message.id))) {
            commitMessages(conversationId, currentMessages.filter(message => !removedIds.has(message.id)));
          }
        }
        const stopping = isTerminal ? stopRequestedRef.current.get(conversationId) : undefined;
        if (stopping) void stopping.then(() => refreshMessages(conversationId)).catch(() => undefined);
        else void refreshMessages(conversationId).catch(() => undefined);
      }
      void refreshConversations().catch(() => undefined);
    };
    const onConversationDeleted = (event: MessageEvent) => {
      const data = parseEventData(event);
      if (!data.conversationId) return;
      clearDeletedConversation(data.conversationId);
      void refreshConversations().catch(() => undefined);
    };
    events.addEventListener('conversations_changed', onConversationsChanged);
    events.addEventListener('messages_changed', onMessagesChanged);
    events.addEventListener('conversation_deleted', onConversationDeleted);
    window.addEventListener('focus', refreshOnReturn);
    document.addEventListener('visibilitychange', refreshOnReturn);
    events.onerror = () => { /* EventSource auto-reconnects; focus refresh remains as fallback. */ };

    return () => {
      events.close();
      window.removeEventListener('focus', refreshOnReturn);
      document.removeEventListener('visibilitychange', refreshOnReturn);
    };
  }, [storageKey, refreshContextUsage, refreshWorkspaceAfterTurn]);

  useEffect(() => {
    const abortTasks = () => {
      for (const task of tasksRef.current.values()) {
        flushTaskDelta(task);
        task.controller.abort();
      }
      tasksRef.current.clear();
    };
    window.addEventListener('pagehide', abortTasks);
    return () => {
      window.removeEventListener('pagehide', abortTasks);
      abortTasks();
    };
  }, []);

  async function consumeStream(options: StreamOptions) {
    let assistantMessageId = options.tempAssistantId;
    let thinkStarted = false;
    let thinkClosed = false;

    try {
      await streamChat(options.conversationId, options.text, options.attachmentIds, options.skills.map(skill => skill.id), options.reasoningEffort, (...[event, data]) => {
      if (options.task.controller.signal.aborted) return;
      const isTerminal = event === 'done' || event === 'cancelled' || event === 'error';
      if (options.task.cancelRequested && !isTerminal && event !== 'meta') return;
      if (event === 'context_usage') {
        const conversationId = conversationIdForKey(options.getTargetKey());
        if (conversationId) acceptContextUsage(conversationId, data);
        return;
      }
      if (event !== 'delta') flushTaskDelta(options.task);
      if (event === 'meta') {
        assistantMessageId = data.messageId || assistantMessageId;
        options.task.assistantId = assistantMessageId;
        options.task.serverAssistantId = data.messageId;
        options.task.turnId = data.turnId;
        options.alignMeta(data, assistantMessageId);
        if (options.task.cancelRequested) {
          const conversationId = conversationIdForKey(options.getTargetKey());
          if (conversationId) stopGeneration(conversationId);
        }
      }
      const targetKey = options.getTargetKey();
      if (event === 'choice_request') {
        const request = data as unknown as ChoiceRequestDTO;
        if (request?.id && Array.isArray(request.questions)) {
          setChoiceError('');
          setChoiceRequests(current => ({ ...current, [targetKey]: request }));
        }
        return;
      }
      if (isTerminal) {
        setChoiceRequests(current => {
          if (!current[targetKey]) return current;
          const next = { ...current };
          delete next[targetKey];
          return next;
        });
        const conversationId = conversationIdForKey(targetKey);
        if (!options.task.streamTerminal && conversationId) {
          refreshWorkspaceAfterTurn(conversationId, options.task.turnId);
        }
        options.task.streamTerminal = true;
        window.dispatchEvent(new Event('chat-lite-themes-refresh'));
      }
      if (event === 'think') {
        const reopenThink = thinkStarted && thinkClosed;
        const firstThink = !thinkStarted;
        thinkStarted = true;
        if (reopenThink) thinkClosed = false;
        updateMessages(targetKey, currentMessages => currentMessages.map(message => {
          if (message.id !== assistantMessageId) return message;
          const prefix = firstThink || reopenThink ? '<think>\n' : '';
          return { ...message, content: `${message.content}${prefix}${data.text || ''}\n` };
        }));
      }
      if (event === 'delta') {
        const prefix = thinkStarted && !thinkClosed ? '</think>\n\n' : '';
        thinkClosed = thinkStarted || thinkClosed;
        queueTaskDelta(options.task, prefix + (data.text || ''), targetKey, assistantMessageId);
      }
      if (event === 'execution' && isExecutionCard(data)) {
        updateMessages(targetKey, currentMessages => currentMessages.map(message => {
          if (message.id !== assistantMessageId) return message;
          const cards = message.executionCards || [];
          const exists = cards.some(card => card.executionId === data.executionId);
          return { ...message, executionCards: exists
            ? cards.map(card => card.executionId === data.executionId ? data : card)
            : [...cards, data] };
        }));
      }
      if (event === 'done') {
        updateMessages(targetKey, currentMessages => currentMessages.map(message => {
          if (message.id !== assistantMessageId) return message;
          const content = thinkStarted && !thinkClosed ? `${message.content}</think>` : message.content;
          return { ...message, content, status: 'completed' };
        }));
        setActivity(targetKey, 'completed');
        window.setTimeout(() => { void refreshConversations().catch(() => undefined); }, 1600);
        window.setTimeout(() => { void refreshConversations().catch(() => undefined); }, 5000);
      }
      if (event === 'cancelled') {
        updateMessages(targetKey, currentMessages => currentMessages.map(message => message.id === assistantMessageId
          ? retainInterrupted(message)
          : message));
        setActivity(targetKey, 'error');
      }
      if (event === 'error') {
        const errorText = data.error || '请求失败';
        setConversationError(targetKey, errorText);
        updateMessages(targetKey, currentMessages => currentMessages.map(message => {
          if (message.id !== assistantMessageId) return message;
          const content = `${thinkStarted && !thinkClosed ? `${message.content}</think>\n\n` : message.content}${errorText}`;
          return { ...message, content, status: 'error' };
        }));
        setActivity(targetKey, 'error');
      }
      }, options.task.controller.signal, options.editUserMessageId);
    } finally {
      flushTaskDelta(options.task);
    }

    if (!options.task.streamTerminal && !options.task.controller.signal.aborted) throw new Error('回答连接已中断');
    return assistantMessageId;
  }

  function releaseStreaming(key: string) {
    const task = tasksRef.current.get(key);
    updateMessages(key, currentMessages => currentMessages.map(message => {
      if ((task && message.id === task.assistantId) || message.status === 'streaming') {
        return retainInterrupted(message);
      }
      return message;
    }));
    setActivity(key, 'error');
    const conversationId = conversationIdForKey(key);
    // If our own request has not been acknowledged, send the stop from meta
    // rather than racing the server's generation registration.
    if (conversationId && (!task || task.serverAssistantId)) stopGeneration(conversationId);
  }

  function stopGeneration(conversationId: string) {
    const stops = stopRequestedRef.current;
    if (stops.has(conversationId)) return;
    const stopping = api.stopGeneration(conversationId).then(() => undefined, () => undefined).finally(() => {
      stops.delete(conversationId);
    });
    stops.set(conversationId, stopping);
  }

  async function respondToChoice(request: ChoiceRequestDTO, action: 'submit' | 'cancel', answers?: ChoiceAnswerItemDTO[]) {
    const key = currentRef.current || EMPTY_CONVERSATION_KEY;
    const conversationId = conversationIdForKey(key);
    if (!conversationId) {
      setChoiceError('会话尚未建立，请重试');
      return;
    }
    setChoiceSubmitting(true);
    setChoiceError('');
    try {
      await api.answerConversationChoice(conversationId, request.id, { action, answers });
      setChoiceRequests(current => {
        if (!current[key]) return current;
        const next = { ...current };
        delete next[key];
        return next;
      });
    } catch (cause) {
      setChoiceError(cause instanceof Error ? cause.message : '提交失败，请重试');
    } finally {
      setChoiceSubmitting(false);
    }
  }

  function cancelCurrentRequest() {
    const key = currentRef.current || EMPTY_CONVERSATION_KEY;
    setChoiceRequests(current => {
      if (!current[key]) return current;
      const next = { ...current };
      delete next[key];
      return next;
    });
    const task = tasksRef.current.get(key);
    if (!task) {
      releaseStreaming(key);
      return;
    }
    if (task.cancelRequested) return;
    flushTaskDelta(task);
    task.cancelRequested = true;
    // Keep the stream open for the server's terminal event. /stop requests
    // cancellation, but its response does not mean cleanup is done.
    releaseStreaming(key);
  }

  async function send(text: string, skills: MessageSkillRef[] = []) {
    let targetKey = currentRef.current || EMPTY_CONVERSATION_KEY;
    let conversationId = conversationIdForKey(targetKey);
    const activeTask = tasksRef.current.get(targetKey);
    if (!activeTask) {
      const targetMessages = messagesByConversation[targetKey] || [];
      if (activities[targetKey]?.status === 'streaming' || targetMessages.some(message => message.status === 'streaming')) return;
    }
    // Snapshot before asynchronous conversation creation; selector changes apply to the next send.
    const effort = reasoningEffort();
    const requestedKey = targetKey;
    const attachments = pendingByConversation[requestedKey] || pendingByConversation[currentRef.current || EMPTY_CONVERSATION_KEY] || pending;
    setPendingByConversation(cache => ({ ...cache, [requestedKey]: [] }));
    if (activeTask) {
      // Sending while the assistant is working interrupts the running reply first,
      // then sends this message as the next turn.
      if (!activeTask.cancelRequested) {
        flushTaskDelta(activeTask);
        activeTask.cancelRequested = true;
        releaseStreaming(targetKey);
      }
      if (activeTask.done) await activeTask.done;
      targetKey = resolveKey(targetKey);
      conversationId = conversationIdForKey(targetKey);
    }

    if (!conversationId) {
      const temporaryKey = `${TEMPORARY_CONVERSATION_PREFIX}${crypto.randomUUID()}`;
      migrateConversationKey(targetKey, temporaryKey);
      targetKey = temporaryKey;
    }

    setScrollIntent('follow');
    setConversationError(targetKey, '');
    const controller = new AbortController();
    const userText = text.trim();
    const now = new Date().toISOString();
    const tempUser: MessageDTO = { id: crypto.randomUUID(), conversation_id: conversationId || '', role: 'user', content: userText, attachments, skills: skills.length ? skills : undefined, status: 'completed', created_at: now };
    const tempAssistant: MessageDTO = { id: crypto.randomUUID(), conversation_id: conversationId || '', role: 'assistant', content: '', status: 'streaming', created_at: now };
    let finishTask!: () => void;
    const taskDone = new Promise<void>(resolve => { finishTask = resolve; });
    const task: ActiveTask = {
      controller,
      assistantId: tempAssistant.id,
      sentText: userText,
      operation: 'send',
      cancelRequested: false,
      pendingDelta: '',
      deltaFlushHandle: null,
      done: taskDone,
      finish: finishTask,
    };
    tasksRef.current.set(targetKey, task);
    bumpTasks();
    setActivity(targetKey, 'streaming');
    setBottomNonce(nonce => nonce + 1);
    if (messageWindowsRef.current[targetKey]?.hasNewer) {
      bumpMessageEpoch(targetKey);
      commitMessages(targetKey, [tempUser, tempAssistant]);
      commitWindow(targetKey, { hasOlder: false, hasNewer: false });
    } else {
      updateMessages(targetKey, currentMessages => [...currentMessages, tempUser, tempAssistant]);
    }

    try {
      if (!conversationId) {
        conversationId = await ensureUploadConversation(targetKey);
        targetKey = resolveKey(targetKey);
        updateMessages(targetKey, currentMessages => currentMessages.map(message =>
          message.id === tempUser.id || message.id === tempAssistant.id
            ? { ...message, conversation_id: conversationId! }
            : message));
      }
      // Creating the DB row may finish after cancellation, but chat must not run.
      if (task.cancelRequested || controller.signal.aborted) return;
      await consumeStream({
        conversationId,
        text: userText,
        attachmentIds: attachments.map(attachment => attachment.id),
        skills,
        reasoningEffort: effort,
        tempAssistantId: tempAssistant.id,
        task,
        getTargetKey: () => targetKey,
        alignMeta: (data, assistantMessageId) => {
          if (data.conversationId && data.conversationId !== targetKey) {
            const previousKey = targetKey;
            targetKey = data.conversationId;
            migrateConversationKey(previousKey, targetKey);
          }
          updateMessages(targetKey, currentMessages => currentMessages.map(message => {
            if (message.id === tempUser.id) return { ...message, id: data.userMessageId || message.id, conversation_id: data.conversationId || message.conversation_id };
            if (message.id === tempAssistant.id) return { ...message, id: assistantMessageId, conversation_id: data.conversationId || message.conversation_id };
            return message;
          }));
        }
      });
      await refreshConversations();
    } catch (cause) {
      flushTaskDelta(task);
      const cancelled = task.cancelRequested || (cause instanceof DOMException && cause.name === 'AbortError');
      if (cancelled) {
        updateMessages(targetKey, currentMessages => currentMessages.map(message => message.id === task.assistantId
          ? retainInterrupted(message)
          : message));
      } else {
        const errorText = cause instanceof Error ? cause.message : '发送失败';
        const restoreKey = resolveKey(targetKey);
        setPendingByConversation(cache => ({ ...cache, [restoreKey]: attachments }));
        const restoredBlocks = draftBlocksFromText(userText, skills);
        if (restoredBlocks.length > 0) writeDraft(user.id, restoreKey, restoredBlocks);
        if (resolveKey(currentRef.current || EMPTY_CONVERSATION_KEY) === restoreKey) {
          setRefillByConversation(cache => ({
            ...cache,
            [restoreKey]: { text: userText, key: nextRefillKey(), skills: skills.length ? skills : undefined },
          }));
        }
        setConversationError(restoreKey, errorText);
        updateMessages(restoreKey, currentMessages => currentMessages.map(message => message.id === task.assistantId
          ? { ...message, content: message.content || errorText, status: 'error' }
          : message));
      }
      setActivity(targetKey, 'error');
    } finally {
      flushTaskDelta(task);
      removeTask(task);
      const resolvedConversationId = conversationIdForKey(targetKey);
      if (resolvedConversationId) {
        const stopping = stopRequestedRef.current.get(resolvedConversationId);
        if (stopping) await stopping;
        await refreshMessages(resolvedConversationId).catch(() => undefined);
        void reconcileLostTerminal(resolvedConversationId, task);
      }
      task.finish?.();
    }
  }

  function startEdit(message: MessageDTO) {
    if (message.role !== 'user' || actionsDisabled) return;
    setConversationError(message.conversation_id, '');
    setEditingMessageId(message.id);
  }

  async function confirmEdit(message: MessageDTO, text: string) {
    const targetKey = message.conversation_id;
    const baseMessages = messagesByConversation[targetKey] || [];
    if (tasksRef.current.has(targetKey) || activities[targetKey]?.status === 'streaming' || baseMessages.some(candidate => candidate.status === 'streaming')) return;
    const userIndex = baseMessages.findIndex(candidate => candidate.id === message.id && candidate.role === 'user');
    if (userIndex < 0) return;
    const parts = splitUserMessage(message);
    const editedText = text.trim();
    if (!editedText && parts.references.length === 0) return;
    const effort = reasoningEffort();

    const viewingHistory = messageWindowsRef.current[targetKey]?.hasNewer === true;
    const latestUserIndex = baseMessages.reduce((latest, candidate, index) => candidate.role === 'user' ? index : latest, -1);
    const optimisticMode: EditMode = !viewingHistory && latestUserIndex === userIndex ? 'replace' : 'append';
    const now = new Date().toISOString();
    const editedContent = composeUserMessage(editedText, parts.references);
    const replacementUser: MessageDTO = { ...message, content: editedContent, status: 'completed' };
    const appendedUser: MessageDTO = { ...replacementUser, id: crypto.randomUUID(), created_at: now };
    const tempAssistant: MessageDTO = { id: crypto.randomUUID(), conversation_id: targetKey, role: 'assistant', content: '', status: 'streaming', created_at: now };
    const optimisticUserId = optimisticMode === 'replace' ? replacementUser.id : appendedUser.id;
    const controller = new AbortController();
    let finishTask!: () => void;
    const taskDone = new Promise<void>(resolve => { finishTask = resolve; });
    const task: ActiveTask = {
      controller,
      assistantId: tempAssistant.id,
      sentText: editedText,
      operation: 'edit',
      cancelRequested: false,
      pendingDelta: '',
      deltaFlushHandle: null,
      done: taskDone,
      finish: finishTask,
    };
    let editAcknowledged = false;

    setEditingMessageId(undefined);
    setDeleteTarget(undefined);
    setConversationError(targetKey, '');
    setScrollIntent(optimisticMode === 'append' ? 'follow' : 'bottom');
    setBottomNonce(nonce => nonce + 1);
    commitMessages(targetKey, optimisticMode === 'replace'
      ? replacePair(baseMessages, userIndex, replacementUser, tempAssistant)
      : viewingHistory
        ? [appendedUser, tempAssistant]
        : [...baseMessages, appendedUser, tempAssistant]);
    if (viewingHistory) {
      bumpMessageEpoch(targetKey);
      commitWindow(targetKey, { hasOlder: false, hasNewer: false });
    }
    tasksRef.current.set(targetKey, task);
    bumpTasks();
    setActivity(targetKey, 'streaming');

    try {
      await consumeStream({
        conversationId: targetKey,
        text: editedText,
        attachmentIds: [],
        skills: message.skills || [],
        reasoningEffort: effort,
        editUserMessageId: message.id,
        tempAssistantId: tempAssistant.id,
        task,
        getTargetKey: () => targetKey,
        alignMeta: (data, assistantMessageId) => {
          editAcknowledged = true;
          const actualMode = data.mode || optimisticMode;
          const realConversationId = data.conversationId || targetKey;
          if (actualMode !== optimisticMode) {
            const realUser = actualMode === 'replace'
              ? { ...replacementUser, id: data.userMessageId || replacementUser.id, conversation_id: realConversationId }
              : { ...appendedUser, id: data.userMessageId || appendedUser.id, conversation_id: realConversationId };
            const currentAssistant = (messagesByConversationRef.current[targetKey] || []).find(candidate => candidate.id === tempAssistant.id);
            const realAssistant = {
              ...tempAssistant,
              content: currentAssistant?.content || tempAssistant.content,
              executionCards: currentAssistant?.executionCards,
              id: assistantMessageId,
              conversation_id: realConversationId,
            };
            commitMessages(targetKey, actualMode === 'replace'
              ? replacePair(baseMessages, userIndex, realUser, realAssistant)
              : [...baseMessages, realUser, realAssistant]);
            return;
          }
          updateMessages(targetKey, currentMessages => currentMessages.map(candidate => {
            if (candidate.id === optimisticUserId) return { ...candidate, id: data.userMessageId || candidate.id, conversation_id: realConversationId };
            if (candidate.id === tempAssistant.id) return { ...candidate, id: assistantMessageId, conversation_id: realConversationId };
            return candidate;
          }));
        }
      });
      await refreshConversations();
    } catch (cause) {
      flushTaskDelta(task);
      if (task.cancelRequested || (cause instanceof DOMException && cause.name === 'AbortError')) {
        updateMessages(targetKey, currentMessages => currentMessages.map(candidate => candidate.id === task.assistantId
          ? retainInterrupted(candidate)
          : candidate));
      } else {
        const errorText = cause instanceof Error ? cause.message : '编辑失败';
        setConversationError(targetKey, errorText);
        updateMessages(targetKey, currentMessages => currentMessages.map(candidate => candidate.id === task.assistantId
          ? { ...candidate, content: candidate.content || errorText, status: 'error' }
          : candidate));
      }
      setActivity(targetKey, 'error');
    } finally {
      flushTaskDelta(task);
      removeTask(task);
      const stopping = stopRequestedRef.current.get(targetKey);
      if (stopping) await stopping;
      if (editAcknowledged) await refreshMessages(targetKey).catch(() => undefined);
      else if (viewingHistory) await loadLatest(targetKey).catch(() => undefined);
      void reconcileLostTerminal(targetKey, task);
      task.finish?.();
    }
  }

  function requestDelete(message: MessageDTO) {
    if (message.role !== 'user' || actionsDisabled) return;
    setConversationError(message.conversation_id, '');
    setDeleteTarget(message);
  }

  async function deleteMessage() {
    const target = deleteTarget;
    const conversationId = target?.conversation_id;
    if (!target || !conversationId || tasksRef.current.has(conversationId) || activities[conversationId]?.status === 'streaming') {
      throw new Error('当前无法删除消息');
    }
    try {
      const result = await api.deleteMessage(conversationId, target.id);
      if (result.conversationDeleted) {
        clearDeletedConversation(conversationId);
        await refreshConversations();
        return;
      }
      const nextMessages = withoutDeletedPair(messagesByConversationRef.current[conversationId] || [], target.id);
      if (nextMessages.length === 0) {
        await Promise.all([loadLatest(conversationId), refreshConversations()]);
      } else {
        commitMessages(conversationId, nextMessages);
        await Promise.all([refreshMessages(conversationId), refreshConversations()]);
      }
    } catch (cause) {
      setConversationError(conversationId, cause instanceof Error ? cause.message : '删除失败');
      throw cause;
    }
  }

  function openStudio() {
    setStudioOpen(true);
    setWorkspaceOpen(false);
    setViewerFile(undefined);
    setDrawerOpen(false);
  }

  function selectConversation(id: string) {
    if (currentRef.current === id) void refreshContextUsage(id);
    setStudioOpen(false);
    setViewerFile(undefined);
    pendingJumpRef.current = null;
    searchSelectionRef.current += 1;
    setEditingMessageId(undefined);
    setDeleteTarget(undefined);
    setJumpTarget(undefined);
    setJumpReady(false);
    setScrollIntent('bottom');
    currentRef.current = id;
    setCurrent(id);
    setActivities(currentActivities => clearConversationUnread(currentActivities, id));
    setDrawerOpen(false);
  }

  async function pinConversation(id: string, pinned: boolean) {
    const errorKey = currentRef.current || EMPTY_CONVERSATION_KEY;
    setConversationError(errorKey, '');
    try {
      await api.pinConversation(id, pinned);
      await refreshConversations();
    } catch (cause) {
      setConversationError(errorKey, cause instanceof Error ? cause.message : '置顶操作失败');
      throw cause;
    }
  }

  async function renameConversation(id: string, title: string) {
    const errorKey = currentRef.current || EMPTY_CONVERSATION_KEY;
    setConversationError(errorKey, '');
    try {
      await api.renameConversation(id, title);
      await refreshConversations();
    } catch (cause) {
      setConversationError(errorKey, cause instanceof Error ? cause.message : '重命名失败');
      throw cause;
    }
  }

  async function deleteConversation(id: string) {
    const errorKey = currentRef.current || EMPTY_CONVERSATION_KEY;
    if (activities[id]?.status === 'streaming') throw new Error('请先停止生成');
    setConversationError(errorKey, '');
    try {
      await api.deleteConversation(id);
      clearDeletedConversation(id);
      await refreshConversations();
    } catch (cause) {
      setConversationError(errorKey, cause instanceof Error ? cause.message : '删除会话失败');
      throw cause;
    }
  }

  function selectSearchResult(result: SearchMessageResultDTO) {
    const conversationId = result.conversationId;
    const messageId = result.messageId;
    const selectionId = ++searchSelectionRef.current;
    const isSelectionActive = () => searchSelectionRef.current === selectionId;
    const isViewCurrent = () => isSelectionActive() && currentRef.current === conversationId;
    const alreadyViewing = currentRef.current === conversationId;
    setSearchOpen(false);
    setStudioOpen(false);
    setDrawerOpen(false);
    setEditingMessageId(undefined);
    setDeleteTarget(undefined);
    setJumpReady(false);
    setScrollIntent('restore');
    setConversationError(conversationId, '');
    setJumpTarget({ conversationId, messageId });
    currentRef.current = conversationId;
    setCurrent(conversationId);
    setActivities(currentActivities => clearConversationUnread(currentActivities, conversationId));

    if (alreadyViewing) {
      const cached = messagesByConversationRef.current[conversationId] || [];
      if (cached.some(message => message.id === messageId)) {
        setJumpReady(true);
        return;
      }
      void loadAround(conversationId, messageId, isViewCurrent, isSelectionActive);
      return;
    }

    pendingJumpRef.current = { conversationId, messageId, selectionId };
  }

  function abortAllTasks() {
    for (const task of tasksRef.current.values()) {
      flushTaskDelta(task);
      task.controller.abort();
    }
    tasksRef.current.clear();
    bumpTasks();
  }

  const stableSend = useEvent(send);
  const stableCancel = useEvent(cancelCurrentRequest);
  const stableUploadImage = useEvent(uploadImage);
  const stableOpenWorkspace = useEvent(openWorkspace);
  const stableImageClick = useEvent((src: string, alt: string) => setImagePreview({ src, alt }));
  const stableRemoveImage = useEvent((id: string) => setPendingByConversation(cache => ({
    ...cache,
    [currentKey]: (cache[currentKey] || []).filter(attachment => attachment.id !== id)
  })));
  const stableOpenViewerFile = useEvent(openViewerFile);
  const stableOpenStudio = useEvent(openStudio);
  const stableOpenSearch = useEvent(() => setSearchOpen(true));
  const stableSelectConversation = useEvent(selectConversation);
  const stableNewConversation = useEvent(createNewConversation);
  const stablePinConversation = useEvent(pinConversation);
  const stableRenameConversation = useEvent((conversation: ConversationDTO, trigger: HTMLButtonElement) => setRenameConversationTarget({ conversation, trigger }));
  const stableShareConversation = useEvent((conversation: ConversationDTO) => setShareTarget(conversation));
  const stableDeleteConversation = useEvent((conversation: ConversationDTO, trigger: HTMLButtonElement) => setDeleteConversationTarget({ conversation, trigger }));
  const stableLogout = useEvent(() => { abortAllTasks(); onLogout(); });
  const stableCloseViewer = useEvent(() => setViewerFile(undefined));

  return (
    <div
      className="app"
      onPointerDown={handleDrawerPointerDown}
      onPointerMove={handleDrawerPointerMove}
      onPointerUp={handleDrawerPointerUp}
      onPointerCancel={handleDrawerPointerCancel}
      onLostPointerCapture={handleDrawerLostPointerCapture}
      onClickCapture={suppressDrawerClick}
    >
      <header className="topbar">
        <button className="icon-button menu-button" aria-label={drawer ? '关闭会话' : '打开会话'} aria-expanded={drawer} onClick={() => setDrawerOpen(!drawer)}>☰</button>
        <button
          type="button"
          className="icon-button sidebar-toggle"
          aria-label={sidebarCollapsed ? '展开侧边栏' : '收起侧边栏'}
          aria-expanded={!sidebarCollapsed}
          title={sidebarCollapsed ? '展开侧边栏' : '收起侧边栏'}
          onClick={toggleSidebar}
        >
          {sidebarCollapsed ? <PanelLeftOpen size={18} /> : <PanelLeftClose size={18} />}
        </button>
        <strong className="brand">chat-lite</strong>
        <span className="user-email">{profile.email}</span>
        <ProfileMenu user={profile} onUserChange={setProfile} onLogout={stableLogout} onOpenFile={stableOpenViewerFile} />
      </header>
      <div className={`layout${sidebarCollapsed ? ' sidebar-collapsed' : ''}`}>
        <button ref={drawerBackdropRef} className={drawerBackdropVisible ? 'drawer-backdrop is-open' : 'drawer-backdrop'} aria-label="关闭会话" onClick={() => setDrawerOpen(false)} />
        <div ref={drawerRef} className={drawer ? 'drawer open' : 'drawer'}>
          <ConversationList
            conversations={convs}
            currentId={currentConversationId}
            statuses={activities}
            searchTriggerRef={searchTriggerRef}
            studioOpen={studioOpen}
            studioUnread={studioUnread}
            onOpenStudio={stableOpenStudio}
            onSearch={stableOpenSearch}
            onSelect={stableSelectConversation}
            onNew={stableNewConversation}
            onPin={stablePinConversation}
            onRename={stableRenameConversation}
            onShare={stableShareConversation}
            onDelete={stableDeleteConversation}
          />
        </div>
        <main className="chat">
          {studioOpen
            ? <Suspense fallback={<div className="center app-loading" role="status">加载中...</div>}><ImageStudioPage /></Suspense>
            : <>
          {err && <div className="error app-error">{err}</div>}
          <MessageList
            messages={messages}
            conversationId={current}
            storageKey={`chat-lite:scroll:${user.id}:${currentKey}`}
            scrollIntent={scrollIntent}
            editingMessageId={editingMessageId}
            actionsDisabled={actionsDisabled}
            editorDisabled={interactionBusy}
            onEdit={startEdit}
            onCancelEdit={() => setEditingMessageId(undefined)}
            onConfirmEdit={(message, text) => void confirmEdit(message, text)}
            onDelete={requestDelete}
            onImageClick={stableImageClick}
            onOpenFile={stableOpenViewerFile}
            jumpMessageId={jumpTarget && jumpTarget.conversationId === currentConversationId ? jumpTarget.messageId : undefined}
            jumpReady={jumpReady}
            hasOlder={messageWindows[currentKey]?.hasOlder === true}
            hasNewer={messageWindows[currentKey]?.hasNewer === true}
            bottomNonce={bottomNonce}
            onLoadOlder={() => { if (currentConversationId) void loadOlder(currentConversationId); }}
            onLoadNewer={() => { if (currentConversationId) void loadNewer(currentConversationId); }}
            onJumpComplete={found => {
              const target = jumpTarget;
              setJumpTarget(undefined);
              setJumpReady(false);
              if (!found && target) setConversationError(target.conversationId, '消息已不存在');
            }}
          />
          <div className="chat-dock">
            {choiceRequests[currentKey] ? <ChoicePrompt
              key={choiceRequests[currentKey].id}
              request={choiceRequests[currentKey]}
              busy={choiceSubmitting}
              error={choiceError}
              onSubmit={answers => void respondToChoice(choiceRequests[currentKey], 'submit', answers)}
              onCancel={() => void respondToChoice(choiceRequests[currentKey], 'cancel')}
            /> : <MessageInput
              conversationId={currentConversationId}
              contextUsage={contextUsage}
              onWorkspace={stableOpenWorkspace}
              disabled={Boolean(editingMessageId) || Boolean(deleteTarget)}
              sending={Boolean(currentTask) || conversationStreaming}
              refillText={refill?.text}
              refillKey={refill?.key ?? 0}
              refillSkills={refill?.skills}
              draftUserId={user.id}
              draftConversationKey={currentKey}
              pending={pending}
              onSend={stableSend}
              onCancel={stableCancel}
              onRemoveImage={stableRemoveImage}
              onPreviewImage={stableImageClick}
              onImage={stableUploadImage}
            />}
          </div>
        {workspaceOpen && Boolean(currentConversationId) && <Suspense fallback={null}><WorkspaceDialog
          open
          conversationId={currentConversationId}
          workspace={workspace?.data}
          loading={!workspace?.data && (workspace?.loading ?? Boolean(currentConversationId))}
          error={workspace?.error}
          onClose={() => setWorkspaceOpen(false)}
          onRefresh={() => { if (currentConversationId) void loadWorkspace(currentConversationId); }}
          onOpenFile={stableOpenViewerFile}
        /></Suspense>}
        {imagePreview && <Suspense fallback={null}><ImageLightbox src={imagePreview.src} alt={imagePreview.alt} onClose={() => setImagePreview(undefined)} /></Suspense>}
          </>}
        </main>
        {viewerFile && <Suspense fallback={null}><ViewerPanel file={viewerFile} onClose={stableCloseViewer} /></Suspense>}
      </div>
      <ConversationSearch
        open={searchOpen}
        triggerRef={searchTriggerRef}
        onClose={() => setSearchOpen(false)}
        onSelect={selectSearchResult}
      />
      {renameConversationTarget && <RenameConversationDialog
        key={renameConversationTarget.conversation.id}
        open
        conversation={renameConversationTarget.conversation}
        trigger={renameConversationTarget.trigger}
        onClose={() => setRenameConversationTarget(undefined)}
        onConfirm={title => renameConversation(renameConversationTarget.conversation.id, title)}
      />}
      {shareTarget && <Suspense fallback={null}><ShareConversationDialog
        key={shareTarget.id}
        conversation={shareTarget}
        onClose={() => setShareTarget(undefined)}
      /></Suspense>}
      {deleteConversationTarget && <DeleteConversationDialog
        key={deleteConversationTarget.conversation.id}
        open
        conversation={deleteConversationTarget.conversation}
        trigger={deleteConversationTarget.trigger}
        streaming={activities[deleteConversationTarget.conversation.id]?.status === 'streaming'}
        onClose={() => setDeleteConversationTarget(undefined)}
        onConfirm={() => deleteConversation(deleteConversationTarget.conversation.id)}
      />}
      <DeleteMessageDialog key={deleteTarget?.id || 'closed'} open={Boolean(deleteTarget)} onClose={() => setDeleteTarget(undefined)} onConfirm={deleteMessage} />
    </div>
  );
}
