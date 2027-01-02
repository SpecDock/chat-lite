export type Role = 'user' | 'assistant' | 'system' | 'tool';
export type MessageStatus = 'streaming' | 'completed' | 'interrupted' | 'error';

export interface UserDTO { id: string; email: string; created_at?: string; avatar_url?: string | null; is_admin?: boolean }
export interface PersonalizationDTO {
  assistant_name: string;
  user_nickname: string;
  reply_style: string;
  instructions: string;
  persona: string;
}
export interface ConversationDTO { id: string; title: string; pinned_at: string | null; created_at: string; updated_at: string }
export interface ContextUsage {
  model: string;
  capturedAt: string;
  promptTokens: number;
  tokenLimit: number;
  estimated: boolean;
  cachedTokens: number | null;
  breakdown: Record<'messages' | 'tools' | 'memory' | 'skills' | 'system' | 'other', number>;
}
export interface AttachmentDTO { id: string; original_name: string; public_path: string; mime_type: string; size: number; created_at: string }
export interface ExecutionCardDTO {
  executionId: string;
  status: string;
  language: 'bash';
  code?: string;
  output?: string;
  exitCode: number | null;
  durationMs: number;
  truncated: boolean;
  infrastructureError?: string;
  oomKilled?: boolean;
  showCode: boolean;
  showStdout: boolean;
  showStderr: boolean;
  sourceSnapshots?: { path: string; content: string }[];
}
export interface MessageSkillRef { id: string; name: string; version?: number }
export interface MessageDTO { id: string; conversation_id: string; role: Role; content: string; status: MessageStatus; created_at: string; attachments?: AttachmentDTO[]; executionCards?: ExecutionCardDTO[]; skills?: MessageSkillRef[] }
export type SkillSource = 'builtin' | 'github' | 'user';
export interface SkillVersionDTO {
  version: number;
  createdAt: string;
  publishedAt?: string;
  public: boolean;
  current: boolean;
}
export interface SkillDTO {
  id: string;
  name: string;
  description: string;
  instructions?: string;
  source: SkillSource;
  builtin: boolean;
  owned: boolean;
  installed: boolean;
  enabled: boolean;
  published: boolean;
  authorName: string;
  githubRepo?: string;
  githubStars?: number;
  createdAt: string;
  updatedAt: string;
  installedAt?: string;
  usageCount?: number;
  version?: number;
  installedVersion?: number;
  viewedVersion?: number;
  versions?: SkillVersionDTO[];
}
export interface SkillPayload {
  marketGithub: SkillDTO[];
  marketContributed: SkillDTO[];
  installed: SkillDTO[];
  mine: SkillDTO[];
}
export type WorkspaceBucket = 'input' | 'output';
export interface WorkspaceFileDTO {
  name: string;
  mimeType: string;
  size: number;
  createdAt: string;
  bucket: WorkspaceBucket;
  attachmentId?: string;
  url: string;
  previewUrl?: string;
  downloadUrl: string;
}
export interface WorkspaceFilesDTO {
  conversationId: string;
  input: WorkspaceFileDTO[];
  output: WorkspaceFileDTO[];
}
export interface SearchMessageResultDTO { messageId: string; conversationId: string; conversationTitle: string; role: Extract<Role, 'user' | 'assistant'>; snippet: string; createdAt: string }
export interface SearchMessagesResponseDTO { items: SearchMessageResultDTO[]; hasMore: boolean; nextOffset: number | null }
export type MessageSearchItemDTO = SearchMessageResultDTO;
export type MessageSearchResponse = SearchMessagesResponseDTO;
export interface UsageDayDTO { date: string; label: string; value: number }
export interface TokenUsageDayDTO {
  date: string;
  label: string;
  inputValue: number;
  outputValue: number;
  cachedValue: number;
  cacheRate: number | null;
  value: number;
}
export interface UsageDTO {
  token: {
    inputTotal: number;
    outputTotal: number;
    cachedTotal: number;
    days: TokenUsageDayDTO[];
    total: number;
  };
  image: { total: number; days: UsageDayDTO[] };
}

export type ThemeScheme = 'light' | 'dark';
export interface ThemeVersionDTO {
  version: number;
  createdAt: string;
  publishedAt?: string;
  public: boolean;
  current: boolean;
}
export interface ThemeDTO {
  id: string;
  name: string;
  scheme: ThemeScheme;
  tokens: Record<string, string>;
  source: 'builtin' | 'user';
  builtin: boolean;
  owned: boolean;
  applied: boolean;
  active: boolean;
  published: boolean;
  authorName: string;
  createdAt: string;
  updatedAt: string;
  version?: number;
  installedVersion?: number;
  viewedVersion?: number;
  versions?: ThemeVersionDTO[];
}
export interface ThemePayload {
  myThemes: ThemeDTO[];
  market: ThemeDTO[];
  activeThemeId: string;
  activeTheme: ThemeDTO;
  activeVersion?: number;
}

export interface MonitorCPU { usagePercent: number; cores: number; load1: number }
export interface MonitorMemory { total: number; used: number; available: number; usagePercent: number; swapTotal: number; swapUsed: number }
export interface MonitorDisk { total: number; used: number; available: number; usagePercent: number }
export interface MonitorNetwork { interface: string; rxBytesPerSec: number; txBytesPerSec: number; rxTotal: number; txTotal: number }
export interface MonitorSandbox { running: number; stopped: number; abnormal: number; total: number; concurrencyLimit: number; cpuPercent: number; memoryBytes: number }
export interface MonitorSnapshot {
  name: string;
  hostname: string;
  collectedAt: string;
  cpu: MonitorCPU;
  memory: MonitorMemory;
  disk: MonitorDisk;
  network: MonitorNetwork;
  sandbox: MonitorSandbox;
}
export interface MonitorServer {
  id: string;
  name: string;
  url: string;
  online: boolean;
  error?: string;
  snapshot?: MonitorSnapshot;
  updatedAt?: string;
}
export interface MonitorTokenRankingItem { userId: string; email: string; totalTokens: number; promptTokens: number; completionTokens: number; requests: number }
export interface MonitorImageRankingItem { userId: string; email: string; totalImages: number }
export interface MonitorPayload {
  servers: MonitorServer[];
  tokenRanking: MonitorTokenRankingItem[];
  imageRanking: MonitorImageRankingItem[];
  summary: { userCount: number; totalTokens: number; totalImages: number };
  collectedAt: string;
}

export interface ConversationShareDTO {
  shared: boolean;
  token?: string;
  path?: string;
  sharedAt?: string;
}

export interface SharedAttachmentDTO {
  id: string;
  name: string;
  mimeType: string;
  size: number;
  url: string;
  createdAt: string;
}

export interface SharedMessageDTO {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  status: MessageStatus;
  createdAt: string;
  executionCards?: ExecutionCardDTO[];
  skills?: MessageSkillRef[];
  attachments?: SharedAttachmentDTO[];
}

export interface SharedConversationDTO {
  title: string;
  createdAt: string;
  updatedAt: string;
  sharedAt: string;
  messages: SharedMessageDTO[];
}

export interface ChoiceOptionDTO {
  label: string;
  description?: string;
}

export interface ChoiceQuestionDTO {
  id: string;
  header?: string;
  question: string;
  multiSelect: boolean;
  options: ChoiceOptionDTO[];
}

export interface ArtifactDTO {
  name: string;
  url: string;
  downloadUrl: string;
  size?: number;
  mimeType?: string;
}

export interface ChoiceRequestDTO {
  id: string;
  questions: ChoiceQuestionDTO[];
}

export interface ChoiceAnswerItemDTO {
  questionId: string;
  selected?: string[];
  other?: string;
}
