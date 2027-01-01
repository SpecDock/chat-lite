CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  avatar_attachment_id TEXT,
  email_verified_at TEXT,
  is_admin BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TEXT NOT NULL
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS is_admin BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS sessions (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  expires_at TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user_id ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_expires_at ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS user_preferences (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  assistant_name TEXT NOT NULL DEFAULT '',
  user_nickname TEXT NOT NULL DEFAULT '',
  reply_style TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL DEFAULT '',
  persona TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS email_codes (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL,
  code_hash TEXT NOT NULL,
  purpose TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  used_at TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_email_codes_email_purpose ON email_codes(email, purpose);

CREATE TABLE IF NOT EXISTS conversations (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title TEXT NOT NULL,
  pinned_at TEXT,
  title_manually_set BOOLEAN NOT NULL DEFAULT FALSE,
  context_usage JSONB,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS context_usage JSONB;
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS share_token TEXT;
ALTER TABLE conversations ADD COLUMN IF NOT EXISTS shared_at TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversations_share_token ON conversations(share_token) WHERE share_token IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_conversations_user_updated ON conversations(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_conversations_user_pinned_updated ON conversations(user_id, pinned_at DESC, updated_at DESC);

-- Sandbox ownership is not container liveness. Keep assignments across idle
-- expiry and session deletion; gateways never reassign an ID to another node.
CREATE TABLE IF NOT EXISTS public.sandbox_ownership (
  conversation_id TEXT PRIMARY KEY CHECK (conversation_id ~ '^[A-Za-z0-9_-]{1,80}$'),
  worker_id TEXT NOT NULL CHECK (worker_id ~ '^[A-Za-z0-9_-]{1,80}$')
);

CREATE TABLE IF NOT EXISTS conversation_context_states (
  conversation_id TEXT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  summary_text TEXT NOT NULL DEFAULT '',
  summary_token_estimate INTEGER NOT NULL DEFAULT 0,
  summarized_through_created_at TEXT,
  summarized_through_message_id TEXT,
  last_user_message_at TEXT,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_conversation_context_states_user_id ON conversation_context_states(user_id);

CREATE TABLE IF NOT EXISTS conversation_context_snapshots (
  id TEXT PRIMARY KEY,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  version INTEGER NOT NULL CHECK (version > 0),
  covered_message_id TEXT NOT NULL,
  covered_message_created_at TEXT NOT NULL,
  context_json JSONB NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'current', 'superseded', 'invalid')),
  created_at TEXT NOT NULL,
  source_version INTEGER,
  UNIQUE (conversation_id, user_id, version)
);
CREATE INDEX IF NOT EXISTS idx_conversation_context_snapshots_owner
  ON conversation_context_snapshots(conversation_id, user_id, covered_message_created_at, covered_message_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversation_context_snapshots_current
  ON conversation_context_snapshots(conversation_id, user_id)
  WHERE status = 'current';
ALTER TABLE conversation_context_snapshots
  ADD COLUMN IF NOT EXISTS source_version INTEGER;

CREATE TABLE IF NOT EXISTS messages (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('user','assistant','system','tool')),
  content TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'completed' CHECK (status IN ('streaming','completed','interrupted','error')),
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(user_id, conversation_id, created_at);

ALTER TABLE messages ADD COLUMN IF NOT EXISTS execution_cards JSONB NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE messages ADD COLUMN IF NOT EXISTS skill_refs JSONB NOT NULL DEFAULT '[]'::jsonb;

-- 技能：全局只存一份定义；每个用户只保存引用与启用状态（引用计数销毁）。
CREATE TABLE IF NOT EXISTS skills (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL DEFAULT '',
  source TEXT NOT NULL CHECK (source IN ('builtin','github','user')),
  owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  author_name TEXT NOT NULL DEFAULT '',
  published BOOLEAN NOT NULL DEFAULT FALSE,
  published_at TEXT,
  market_visible BOOLEAN NOT NULL DEFAULT TRUE,
  github_repo TEXT NOT NULL DEFAULT '',
  github_stars INTEGER NOT NULL DEFAULT 0,
  sort_order INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_skills_owner ON skills(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_skills_market ON skills(source, market_visible, published, sort_order);
CREATE INDEX IF NOT EXISTS idx_skills_name ON skills(name);

CREATE TABLE IF NOT EXISTS user_skills (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
  enabled BOOLEAN NOT NULL DEFAULT TRUE,
  installed_at TEXT NOT NULL,
  PRIMARY KEY (user_id, skill_id)
);
CREATE INDEX IF NOT EXISTS idx_user_skills_skill ON user_skills(skill_id);

-- 技能版本快照：内容以版本表为准，实体表保留最新一份用于检索；版本号由服务端在事务里自增。
ALTER TABLE skills ADD COLUMN IF NOT EXISTS current_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE user_skills ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
CREATE TABLE IF NOT EXISTS skill_versions (
  skill_id TEXT NOT NULL REFERENCES skills(id) ON DELETE CASCADE,
  version INTEGER NOT NULL CHECK (version > 0),
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  instructions TEXT NOT NULL DEFAULT '',
  published_at TEXT,
  created_at TEXT NOT NULL,
  PRIMARY KEY (skill_id, version)
);
INSERT INTO skill_versions (skill_id, version, name, description, instructions, published_at, created_at)
SELECT id, COALESCE(NULLIF(current_version, 0), 1), name, description, instructions,
       CASE WHEN source = 'user' AND published THEN published_at ELSE NULL END,
       created_at
FROM skills
ON CONFLICT (skill_id, version) DO NOTHING;

-- Private application records; this database is never mounted into a worker.
CREATE TABLE IF NOT EXISTS execution_records (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  command TEXT NOT NULL,
  cwd TEXT NOT NULL,
  source_snapshots JSONB NOT NULL DEFAULT '[]'::jsonb,
  status TEXT NOT NULL CHECK (status IN ('running','succeeded','failed','timeout','cancelled','interrupted','oom')),
  exit_code INTEGER,
  stdout TEXT NOT NULL DEFAULT '',
  stderr TEXT NOT NULL DEFAULT '',
  duration_ms BIGINT NOT NULL DEFAULT 0,
  truncated BOOLEAN NOT NULL DEFAULT FALSE,
  infrastructure_error TEXT NOT NULL DEFAULT '',
  oom_killed BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TEXT NOT NULL,
  finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_execution_records_owner ON execution_records(user_id, conversation_id, created_at);

CREATE TABLE IF NOT EXISTS message_search_documents (
  message_id TEXT PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
  role TEXT NOT NULL CHECK (role IN ('user','assistant')),
  search_text TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_message_search_documents_user_created
  ON message_search_documents(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_message_search_trgm
  ON message_search_documents USING gin (search_text gin_trgm_ops);

CREATE TABLE IF NOT EXISTS attachments (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  conversation_id TEXT REFERENCES conversations(id) ON DELETE SET NULL,
  message_id TEXT REFERENCES messages(id) ON DELETE SET NULL,
  original_name TEXT,
  file_path TEXT NOT NULL,
  public_path TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  size INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_status TEXT;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_chars INTEGER;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS pdf_inline TEXT;
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS ref_count INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_attachments_user ON attachments(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_attachments_message ON attachments(message_id) WHERE message_id IS NOT NULL;

ALTER TABLE users
  DROP CONSTRAINT IF EXISTS users_avatar_attachment_id_fkey;
ALTER TABLE users
  ADD CONSTRAINT users_avatar_attachment_id_fkey
  FOREIGN KEY (avatar_attachment_id) REFERENCES attachments(id) ON DELETE SET NULL;

CREATE TABLE IF NOT EXISTS image_generations (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  prompt TEXT NOT NULL,
  model TEXT,
  status TEXT NOT NULL,
  result_attachment_id TEXT REFERENCES attachments(id) ON DELETE SET NULL,
  error TEXT,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_image_generations_user ON image_generations(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS token_usage (
  id BIGSERIAL PRIMARY KEY,
  user_id TEXT NOT NULL,
  conversation_id TEXT NOT NULL,
  message_id TEXT NOT NULL,
  model TEXT,
  prompt_tokens INTEGER NOT NULL DEFAULT 0,
  completion_tokens INTEGER NOT NULL DEFAULT 0,
  total_tokens INTEGER NOT NULL DEFAULT 0,
  cache_measured_prompt_tokens INTEGER,
  cached_tokens INTEGER,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_token_usage_user_created ON token_usage(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_token_usage_message ON token_usage(message_id);

CREATE TABLE IF NOT EXISTS image_usage (
  id BIGSERIAL PRIMARY KEY,
  user_id TEXT NOT NULL,
  image_generation_id TEXT NOT NULL,
  model TEXT,
  cost_units DOUBLE PRECISION NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_image_usage_user_created ON image_usage(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_image_usage_generation ON image_usage(image_generation_id);

CREATE TABLE IF NOT EXISTS studio_images (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  prompt TEXT NOT NULL,
  aspect_ratio TEXT NOT NULL,
  quality TEXT NOT NULL,
  style TEXT NOT NULL DEFAULT 'vivid',
  width INTEGER,
  height INTEGER,
  status TEXT NOT NULL CHECK (status IN ('running', 'succeeded', 'failed')),
  error TEXT,
  duration_ms INTEGER,
  file_path TEXT,
  mime_type TEXT,
  file_size BIGINT,
  thumbnail_path TEXT,
  thumbnail_size BIGINT,
  pinned BOOLEAN NOT NULL DEFAULT FALSE,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_studio_images_user_created ON studio_images(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_studio_images_user_running ON studio_images(user_id) WHERE status = 'running';

CREATE TABLE IF NOT EXISTS studio_image_references (
  id TEXT PRIMARY KEY,
  studio_image_id TEXT NOT NULL REFERENCES studio_images(id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  file_path TEXT NOT NULL,
  mime_type TEXT NOT NULL,
  file_size BIGINT,
  thumbnail_path TEXT,
  thumbnail_size BIGINT,
  sort_order INTEGER NOT NULL
);
ALTER TABLE studio_images ADD COLUMN IF NOT EXISTS file_size BIGINT;
ALTER TABLE studio_images ADD COLUMN IF NOT EXISTS thumbnail_path TEXT;
ALTER TABLE studio_images ADD COLUMN IF NOT EXISTS thumbnail_size BIGINT;
ALTER TABLE studio_image_references ADD COLUMN IF NOT EXISTS file_size BIGINT;
ALTER TABLE studio_image_references ADD COLUMN IF NOT EXISTS thumbnail_path TEXT;
ALTER TABLE studio_image_references ADD COLUMN IF NOT EXISTS thumbnail_size BIGINT;
CREATE INDEX IF NOT EXISTS idx_studio_image_references_image ON studio_image_references(studio_image_id, sort_order);

CREATE TABLE IF NOT EXISTS rag_items (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  conversation_id TEXT NOT NULL,
  message_id TEXT NOT NULL,
  role TEXT NOT NULL,
  chunk_index INTEGER NOT NULL,
  chunk_text TEXT NOT NULL,
  parent_text TEXT,
  chunk_type TEXT NOT NULL DEFAULT 'text',
  importance DOUBLE PRECISION NOT NULL DEFAULT 0.5,
  created_at TEXT NOT NULL,
  embedded_at TEXT,
  embedding_dim INTEGER,
  hit_count INTEGER NOT NULL DEFAULT 0,
  last_hit_at TEXT,
  last_injected_at TEXT,
  content_hash TEXT,
  embedding vector(1024)
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_rag_items_conversation_content_hash
  ON rag_items(conversation_id, content_hash);
CREATE INDEX IF NOT EXISTS idx_rag_items_conversation ON rag_items(conversation_id);
CREATE INDEX IF NOT EXISTS idx_rag_items_chunk_trgm
  ON rag_items USING gin (chunk_text gin_trgm_ops);

-- 主题：全局只存一份定义，用户通过引用使用；支持发布到主题市场。
CREATE TABLE IF NOT EXISTS themes (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  scheme TEXT NOT NULL CHECK (scheme IN ('light','dark')),
  tokens JSONB NOT NULL DEFAULT '{}'::jsonb,
  source TEXT NOT NULL CHECK (source IN ('builtin','user')),
  owner_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
  author_name TEXT NOT NULL DEFAULT '',
  published BOOLEAN NOT NULL DEFAULT FALSE,
  published_at TEXT,
  market_visible BOOLEAN NOT NULL DEFAULT TRUE,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_themes_owner ON themes(owner_user_id);
CREATE INDEX IF NOT EXISTS idx_themes_market ON themes(source, published, market_visible, updated_at DESC);

CREATE TABLE IF NOT EXISTS user_themes (
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  theme_id TEXT NOT NULL REFERENCES themes(id) ON DELETE CASCADE,
  added_at TEXT NOT NULL,
  PRIMARY KEY (user_id, theme_id)
);
CREATE INDEX IF NOT EXISTS idx_user_themes_theme ON user_themes(theme_id);

CREATE TABLE IF NOT EXISTS user_theme_state (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  active_theme_id TEXT,
  updated_at TEXT NOT NULL
);

-- 主题版本快照：全量保存每个版本，发布相关版本带 published_at；草稿版本该字段为空。
ALTER TABLE themes ADD COLUMN IF NOT EXISTS current_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE user_themes ADD COLUMN IF NOT EXISTS version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE user_theme_state ADD COLUMN IF NOT EXISTS active_version INTEGER NOT NULL DEFAULT 1;
CREATE TABLE IF NOT EXISTS theme_versions (
  theme_id TEXT NOT NULL REFERENCES themes(id) ON DELETE CASCADE,
  version INTEGER NOT NULL CHECK (version > 0),
  name TEXT NOT NULL,
  scheme TEXT NOT NULL CHECK (scheme IN ('light', 'dark')),
  tokens JSONB NOT NULL DEFAULT '{}'::jsonb,
  published_at TEXT,
  created_at TEXT NOT NULL,
  PRIMARY KEY (theme_id, version)
);
INSERT INTO theme_versions (theme_id, version, name, scheme, tokens, published_at, created_at)
SELECT id, COALESCE(NULLIF(current_version, 0), 1), name, scheme, tokens,
       CASE WHEN source = 'user' AND published THEN published_at ELSE NULL END,
       created_at
FROM themes
ON CONFLICT (theme_id, version) DO NOTHING;

-- 分享快照：冻结分享时的消息与附件引用；原会话删除后通过 source_deleted_at 纳入回收。
CREATE TABLE IF NOT EXISTS conversation_shares (
  id TEXT PRIMARY KEY,
  token TEXT NOT NULL UNIQUE,
  conversation_id TEXT REFERENCES conversations(id) ON DELETE SET NULL,
  owner_user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  title TEXT NOT NULL DEFAULT '',
  snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
  shared_at TEXT NOT NULL,
  last_accessed_at TEXT,
  source_deleted_at TEXT,
  access_count BIGINT NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_conversation_shares_conversation
  ON conversation_shares(conversation_id) WHERE conversation_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_conversation_shares_source_deleted
  ON conversation_shares(source_deleted_at) WHERE source_deleted_at IS NOT NULL;
