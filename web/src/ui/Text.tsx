import { useState } from 'react';
import { dateTime, relative, shortId } from '../lib/format';
import { Icon } from './Icon';

export function IdText({ id, what = 'id' }: { id: string; what?: string }) {
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    await navigator.clipboard?.writeText(id).catch(() => undefined);
    setCopied(true);
  };
  return (
    <span className="id-text">
      <code title={id}>{shortId(id)}</code>
      <button type="button" className="icon-btn icon-btn-small" aria-label={copied ? `Copied ${what}` : `Copy ${what} ${id}`} onClick={() => void copy()}>
        <Icon name={copied ? 'check' : 'copy'} size={16} />
      </button>
    </span>
  );
}

export function RelativeTime({ iso, now }: { iso: string; now?: number }) {
  const full = dateTime(iso);
  return (
    <time dateTime={iso} title={full} aria-label={`${relative(iso, now)}, ${full}`} tabIndex={0}>
      {relative(iso, now)}
    </time>
  );
}

export function ShowMore({ text, limit = 160 }: { text: string; limit?: number }) {
  const [open, setOpen] = useState(false);
  if (text.length <= limit) return <p>{text}</p>;
  const cut = text.slice(0, text.lastIndexOf(' ', limit) > 0 ? text.lastIndexOf(' ', limit) : limit);
  return (
    <p>
      {open ? text : `${cut}\u2026`}{' '}
      <button type="button" className="link-btn" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? 'Show less' : 'Show more'}
      </button>
    </p>
  );
}
