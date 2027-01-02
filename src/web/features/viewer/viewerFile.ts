import type { WorkspaceFileDTO } from '../../shared/types';

export type ViewerFileKind = 'markdown' | 'html' | 'text' | 'image' | 'pdf' | 'unsupported';
export type ViewerFileSource = 'workspace' | 'cloud' | 'attachment';

export interface ViewerFile {
  key: string;
  name: string;
  mimeType: string;
  size?: number;
  url: string;
  downloadUrl: string;
  source: ViewerFileSource;
  kind: ViewerFileKind;
  language: string;
}

export interface ViewerCloudFileInput {
  id: string;
  kind: string;
  name: string;
  mimeType: string;
  size: number;
  url: string;
  downloadUrl: string;
}

export interface ViewerAttachmentInput {
  name: string;
  src: string;
  mimeType?: string;
}

const IMAGE_EXTENSIONS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'svg', 'avif', 'ico']);
const HTML_EXTENSIONS = new Set(['html', 'htm', 'xhtml']);
const MARKDOWN_EXTENSIONS = new Set(['md', 'markdown', 'mdx']);
const PDF_EXTENSIONS = new Set(['pdf']);
const TEXT_EXTENSIONS = new Set([
  'txt', 'log', 'json', 'jsonc', 'yaml', 'yml', 'toml', 'ini', 'conf', 'cfg', 'env',
  'xml', 'csv', 'tsv', 'vue', 'svelte', 'py', 'go', 'java', 'kt', 'kts', 'c', 'h',
  'cc', 'cpp', 'cxx', 'hpp', 'cs', 'php', 'rb', 'rs', 'swift', 'sql', 'sh', 'bash',
  'zsh', 'ps1', 'bat', 'cmd', 'graphql', 'gql', 'proto', 'lua', 'r', 'dart', 'scala',
  'tex', 'diff', 'patch', 'srt', 'vtt', 'js', 'mjs', 'cjs', 'jsx', 'ts', 'mts', 'cts', 'tsx',
  'css', 'scss', 'sass', 'less',
]);

const TEXT_FILENAMES = new Set(['dockerfile', 'makefile', '.gitignore', '.env', '.editorconfig', '.dockerignore', '.npmrc']);

const LANGUAGE_BY_EXT: Record<string, string> = {
  js: 'javascript', mjs: 'javascript', cjs: 'javascript',
  ts: 'typescript', mts: 'typescript', cts: 'typescript',
  htm: 'html', xhtml: 'html',
  yml: 'yaml', py: 'python', rs: 'rust', rb: 'ruby', kt: 'kotlin', kts: 'kotlin',
  sh: 'bash', zsh: 'bash', bash: 'bash', ps1: 'powershell', bat: 'bat', cmd: 'bat',
  cc: 'cpp', cxx: 'cpp', hpp: 'cpp', h: 'c',
  scss: 'scss', sass: 'sass', less: 'less', cs: 'csharp', php: 'php',
  cpp: 'cpp', 'c++': 'cpp', graphql: 'graphql', gql: 'graphql', proto: 'protobuf',
  dockerfile: 'dockerfile', makefile: 'makefile', jsonc: 'json',
};

const PLAIN_LANGUAGES = new Set(['txt', 'log', 'csv', 'tsv', 'env', 'conf', 'cfg', 'ini', 'srt', 'vtt', 'patch', 'diff']);

export function viewerFileExtension(name: string) {
  const clean = name.split('?')[0].split('#')[0].split('/').pop() || '';
  const dot = clean.lastIndexOf('.');
  return dot >= 0 ? clean.slice(dot + 1).toLowerCase() : '';
}

export function viewerKindFor(name: string, mimeType = ''): ViewerFileKind {
  const ext = viewerFileExtension(name);
  const mime = mimeType.split(';')[0].trim().toLowerCase();
  if (HTML_EXTENSIONS.has(ext) || mime === 'text/html' || mime === 'application/xhtml+xml') return 'html';
  if (MARKDOWN_EXTENSIONS.has(ext) || mime === 'text/markdown' || mime === 'text/x-markdown') return 'markdown';
  if (PDF_EXTENSIONS.has(ext) || mime === 'application/pdf' || mime === 'application/x-pdf') return 'pdf';
  if (IMAGE_EXTENSIONS.has(ext) || mime.startsWith('image/')) return 'image';
  if (TEXT_EXTENSIONS.has(ext) || TEXT_FILENAMES.has(name.trim().toLowerCase()) || mime.startsWith('text/')) return 'text';
  if (mime === 'application/json' || mime === 'application/xml' || mime === 'application/javascript'
    || mime === 'application/x-javascript' || mime === 'application/yaml' || mime === 'application/x-yaml'
    || mime === 'application/sql' || mime === 'application/x-sh') return 'text';
  return 'unsupported';
}

export function viewerLanguageFor(name: string, kind: ViewerFileKind) {
  if (kind === 'html') return 'html';
  const lower = name.trim().toLowerCase();
  if (TEXT_FILENAMES.has(lower)) {
    if (lower === 'dockerfile') return 'dockerfile';
    if (lower === 'makefile') return 'makefile';
    return '';
  }
  const ext = viewerFileExtension(name);
  if (!ext || PLAIN_LANGUAGES.has(ext)) return '';
  return LANGUAGE_BY_EXT[ext] || ext;
}

export function viewerKindLabel(kind: ViewerFileKind) {
  switch (kind) {
    case 'markdown': return 'Markdown';
    case 'html': return 'HTML';
    case 'text': return '文本';
    case 'image': return '图片';
    case 'pdf': return 'PDF';
    default: return '文件';
  }
}

export function formatViewerSize(size: number) {
  if (!Number.isFinite(size) || size <= 0) return '';
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

export function viewerFileFromWorkspace(file: WorkspaceFileDTO): ViewerFile {
  const kind = viewerKindFor(file.name, file.mimeType);
  return {
    key: `workspace:${file.attachmentId || file.url}:${file.name}`,
    name: file.name,
    mimeType: file.mimeType,
    size: file.size,
    url: file.url,
    downloadUrl: file.downloadUrl,
    source: 'workspace',
    kind,
    language: viewerLanguageFor(file.name, kind),
  };
}

export function viewerFileFromCloud(file: ViewerCloudFileInput): ViewerFile {
  const kind = viewerKindFor(file.name, file.mimeType);
  return {
    key: `cloud:${file.kind}:${file.id}`,
    name: file.name,
    mimeType: file.mimeType,
    size: file.size,
    url: file.url,
    downloadUrl: file.downloadUrl,
    source: 'cloud',
    kind,
    language: viewerLanguageFor(file.name, kind),
  };
}

export function viewerFileFromAttachment(file: ViewerAttachmentInput): ViewerFile {
  const mimeType = file.mimeType || '';
  const kind = viewerKindFor(file.name, mimeType);
  return {
    key: `attachment:${file.src}`,
    name: file.name,
    mimeType,
    url: file.src,
    downloadUrl: `${file.src}${file.src.includes('?') ? '&' : '?'}download=1`,
    source: 'attachment',
    kind,
    language: viewerLanguageFor(file.name, kind),
  };
}

// 对话内联图片（Markdown 图片、上传预览等）可能没有文件名或扩展名，
// 统一按图片处理，直接进入右侧查看箱。
export function viewerFileFromImage(src: string, name?: string): ViewerFile {
  const label = (name || '').trim() || '图片';
  return {
    key: `image:${src}`,
    name: label,
    mimeType: 'image/*',
    url: src,
    downloadUrl: `${src}${src.includes('?') ? '&' : '?'}download=1`,
    source: 'attachment',
    kind: 'image',
    language: '',
  };
}

// Agent 生成的 HTML 可交互产物，打开后按 HTML 预览展示。
export function viewerFileFromArtifact(file: { name: string; url: string; downloadUrl: string; size?: number; mimeType?: string }): ViewerFile {
  const kind = viewerKindFor(file.name, file.mimeType || 'text/html');
  return {
    key: `artifact:${file.url}`,
    name: file.name,
    mimeType: file.mimeType || 'text/html',
    size: file.size,
    url: file.url,
    downloadUrl: file.downloadUrl,
    source: 'workspace',
    kind,
    language: viewerLanguageFor(file.name, kind),
  };
}
