import type { AnchorHTMLAttributes, MouseEvent } from 'react';
import { markDownload, useDownloadLock } from './download';

type Props = Omit<AnchorHTMLAttributes<HTMLAnchorElement>, 'href' | 'download'> & {
  href: string;
  name?: string;
  size?: number;
  downloadKey?: string;
};

export default function DownloadLink({ href, name, size, downloadKey, onClick, children, ...rest }: Props) {
  const [locked, claim] = useDownloadLock(downloadKey || href);

  const handleClick = (event: MouseEvent<HTMLAnchorElement>) => {
    onClick?.(event);
    if (event.defaultPrevented) return;
    if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    if (locked || !claim()) {
      event.preventDefault();
      return;
    }
    // Native download: keep the default anchor navigation so the browser handles
    // Content-Disposition: attachment with its own download bar and progress.
    markDownload({ url: href, name, size, key: downloadKey || href, claimed: true });
  };

  return <a
    {...rest}
    href={href}
    aria-disabled={locked || undefined}
    aria-busy={locked || undefined}
    data-downloading={locked || undefined}
    onClick={handleClick}
  >{children}</a>;
}
