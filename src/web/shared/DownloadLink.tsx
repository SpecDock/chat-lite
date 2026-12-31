import type { AnchorHTMLAttributes, MouseEvent } from 'react';
import { startUrlDownload, useDownloadBusy } from './download';

type Props = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href' | 'download'> & {
  href: string;
  name?: string;
  size?: number;
  downloadKey?: string;
};

export default function DownloadLink({ href, name, size, downloadKey, onClick, children, ...rest }: Props) {
  const key = downloadKey || href;
  const busy = useDownloadBusy(key);

  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (event.defaultPrevented) return;
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    if (busy) return;
    startUrlDownload({ url: href, name, size, key });
  };

  return <a
    {...rest}
    href={href}
    aria-disabled={busy || undefined}
    aria-busy={busy || undefined}
    data-downloading={busy || undefined}
    onClick={handleClick}
  >{children}</a>;
}
