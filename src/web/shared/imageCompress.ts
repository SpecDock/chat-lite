// 上传前的图片压缩：手机原图常见 3–10 MiB，直接上传会拖慢上传、占用存储配额并放大聊天预览流量。
// 仅处理 JPEG/PNG/WebP；压缩失败、格式不支持或结果没有变小时一律保留原文件。
const COMPRESSIBLE_TYPES = new Set(['image/jpeg', 'image/png', 'image/webp']);
const DEFAULT_MAX_EDGE = 2048;
const DEFAULT_QUALITY = 0.85;
const SKIP_BYTES = 600 * 1024;

export type CompressImageOptions = {
  maxEdge?: number;
  quality?: number;
};

function extensionFor(type: string, fallbackName: string) {
  if (type === 'image/webp') return 'webp';
  if (type === 'image/png') return 'png';
  if (type === 'image/jpeg') return 'jpg';
  const dot = fallbackName.lastIndexOf('.');
  return dot > 0 ? fallbackName.slice(dot + 1).toLowerCase() : 'jpg';
}

export async function compressImageFile(file: File, options: CompressImageOptions = {}): Promise<File> {
  const type = (file.type || '').toLowerCase();
  if (!COMPRESSIBLE_TYPES.has(type)) return file;
  if (typeof document === 'undefined' || typeof createImageBitmap !== 'function') return file;

  const maxEdge = options.maxEdge ?? DEFAULT_MAX_EDGE;
  const quality = options.quality ?? DEFAULT_QUALITY;
  let bitmap: ImageBitmap | null = null;
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: 'from-image' });
    const width = bitmap.width;
    const height = bitmap.height;
    const longest = Math.max(width, height);
    if (!longest) return file;
    const scale = Math.min(1, maxEdge / longest);
    if (scale === 1 && file.size <= SKIP_BYTES) return file;

    const targetWidth = Math.max(1, Math.round(width * scale));
    const targetHeight = Math.max(1, Math.round(height * scale));
    const canvas = document.createElement('canvas');
    canvas.width = targetWidth;
    canvas.height = targetHeight;
    const context = canvas.getContext('2d');
    if (!context) return file;
    context.imageSmoothingEnabled = true;
    context.imageSmoothingQuality = 'high';
    context.drawImage(bitmap, 0, 0, targetWidth, targetHeight);

    const blob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/webp', quality));
    if (!blob || !blob.type.startsWith('image/') || blob.size >= file.size) return file;

    const baseName = file.name.replace(/\.[^.]+$/, '') || 'image';
    return new File([blob], `${baseName}.${extensionFor(blob.type, file.name)}`, {
      type: blob.type,
      lastModified: file.lastModified,
    });
  } catch {
    return file;
  } finally {
    bitmap?.close?.();
  }
}
