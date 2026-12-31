import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, Download, Loader2, X } from 'lucide-react';
import { formatDownloadSize, subscribeDownloadNotices, TOAST_TTL_MS, type DownloadNotice } from './download';
import './download-toaster.css';

type ToastItem = DownloadNotice & { createdAt: number; handedOff: boolean };

export default function DownloadToaster() {
  const [items, setItems] = useState<ToastItem[]>([]);

  useEffect(() => {
    const remove = (id: number) => setItems(current => current.filter(item => item.id !== id));
    const unsubscribe = subscribeDownloadNotices(notice => {
      setItems(current => [...current.slice(-2), { ...notice, createdAt: Date.now(), handedOff: false }]);
      window.setTimeout(() => remove(notice.id), TOAST_TTL_MS);
      window.setTimeout(() => {
        setItems(current => current.map(item => item.id === notice.id ? { ...item, handedOff: true } : item));
      }, 1800);
    });
    return unsubscribe;
  }, []);

  if (!items.length) return null;

  return createPortal(
    <div className="download-toaster" role="status" aria-live="polite" aria-label="下载提示">
      {items.map(item => {
        const size = formatDownloadSize(item.size);
        return <div className="download-toast" key={item.id}>
          <span className={`download-toast__icon${item.handedOff ? ' is-done' : ''}`} aria-hidden="true">
            {item.handedOff ? <Check size={16} /> : <Loader2 size={16} className="download-toast__spin" />}
          </span>
          <div className="download-toast__body">
            <div className="download-toast__title">
              <span>{item.handedOff ? '已启动浏览器下载' : '正在交给浏览器下载'}</span>
              {size && <small>{size}</small>}
            </div>
            <div className="download-toast__name" title={item.name}>
              <Download size={12} aria-hidden="true" />
              <span>{item.name}</span>
            </div>
            <div className={`download-toast__bar${item.handedOff ? ' is-done' : ''}`} aria-hidden="true"><span /></div>
            <div className="download-toast__hint">{item.handedOff ? '在浏览器下载栏或保存窗口查看进度与保存位置' : '浏览器下载栏或保存窗口将显示进度，请稍候'}</div>
          </div>
          <button type="button" className="download-toast__close" onClick={() => setItems(current => current.filter(x => x.id !== item.id))} aria-label="关闭下载提示" title="关闭"><X size={14} /></button>
        </div>;
      })}
    </div>,
    document.body
  );
}
