import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, Download, Loader2, X } from 'lucide-react';
import { cancelDownload, formatDownloadSize, subscribeDownloads, type DownloadTask } from './download';
import './download-toaster.css';

export default function DownloadToaster() {
  const [items, setItems] = useState<DownloadTask[]>([]);

  useEffect(() => subscribeDownloads(setItems), []);

  if (!items.length) return null;

  return createPortal(
    <div className="download-toaster" role="status" aria-live="polite" aria-label="下载提示">
      {items.map(item => {
        const percent = item.size > 0 ? Math.min(100, Math.round((item.loaded / item.size) * 100)) : 0;
        const size = formatDownloadSize(item.size);
        const loadedText = formatDownloadSize(item.loaded);
        const speedText = item.speed > 0 ? `${formatDownloadSize(item.speed)}/s` : '';
        const done = item.status === 'done';
        const failed = item.status === 'error';
        const external = item.status === 'external';
        const indeterminate = item.indeterminate && !done && !failed && !external;
        const barWidth = done || failed ? 100 : indeterminate ? 38 : Math.max(2, percent);
        const title = failed
          ? '下载失败'
          : done
            ? '下载完成，已交给浏览器保存'
            : external
              ? '已交给浏览器下载'
              : '正在下载';
        const hint = failed
          ? (item.error || '请稍后重试')
          : done
            ? '下载完成，保存窗口弹出后提示将自动收起'
            : external
              ? '文件较大，请在浏览器下载栏或保存窗口查看进度'
              : item.size > 0
                ? `${loadedText || '0 B'} / ${size}${speedText ? ` · ${speedText}` : ''}`
                : `${loadedText || '0 B'} 已接收${speedText ? ` · ${speedText}` : ''}`;
        const rightLabel = done ? size : failed || external ? '' : item.size > 0 ? `${percent}%` : '';
        return <div className={`download-toast${failed ? ' is-error' : ''}`} key={item.id}>
          <span className={`download-toast__icon${done ? ' is-done' : failed ? ' is-error' : ''}`} aria-hidden="true">
            {done ? <Check size={16} /> : failed ? <X size={16} /> : <Loader2 size={16} className="download-toast__spin" />}
          </span>
          <div className="download-toast__body">
            <div className="download-toast__title">
              <span>{title}</span>
              {rightLabel && <small>{rightLabel}</small>}
            </div>
            <div className="download-toast__name" title={item.name}>
              <Download size={12} aria-hidden="true" />
              <span>{item.name}</span>
            </div>
            <div
              className={`download-toast__bar${done ? ' is-done' : failed ? ' is-error' : indeterminate ? ' is-indeterminate' : ''}`}
              aria-hidden="true"
            >
              <span style={{ width: `${barWidth}%` }} />
            </div>
            <div className="download-toast__hint">{hint}</div>
          </div>
          <button type="button" className="download-toast__close" onClick={() => cancelDownload(item.id)} aria-label="关闭下载提示" title="关闭"><X size={14} /></button>
        </div>;
      })}
    </div>,
    document.body
  );
}
