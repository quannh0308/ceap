import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import { useNavigate } from 'react-router-dom';
import { readableName } from '../../lib/words';
import { Icon } from '../../ui/Icon';
import { useSearch, type SearchHit } from './queries';

const KIND_WORDS: Record<string, string> = { dataset: 'Data', model: 'Model', program: 'Program', memo: 'Memo', report: 'Report' };

export function isGoToKey(e: { key: string; ctrlKey: boolean; metaKey: boolean; target: EventTarget | null }): boolean {
  const typing = e.target instanceof HTMLElement && (e.target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName));
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') return true;
  return e.key === '/' && !typing;
}

function Hits({ hits, active, onPick }: { hits: SearchHit[]; active: number; onPick: (h: SearchHit) => void }) {
  return (
    <ul className="goto-hits" role="listbox" id="goto-hits" aria-label="Places that match">
      {hits.map((h, i) => (
        <li key={`${h.kind}-${h.id}`} role="option" aria-selected={i === active} id={`goto-hit-${i}`}>
          <button type="button" className="goto-hit" onMouseDown={(e) => e.preventDefault()} onClick={() => onPick(h)}>
            <span className="goto-kind">{KIND_WORDS[h.kind]}</span>
            <span>{readableName(h.label)}</span>
            <span className="muted goto-id">{h.id}{h.note ? ` · ${h.note}` : ''}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

function useGoToKey(onOpen: () => void) {
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (!isGoToKey(e)) return;
      e.preventDefault();
      onOpen();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onOpen]);
}

export function moveActive(key: string, active: number, total: number): number {
  if (key === 'ArrowDown') return Math.min(active + 1, total - 1);
  if (key === 'ArrowUp') return Math.max(active - 1, 0);
  return active;
}

function GoToField({ q, open, hits, active, input, onType, onOpen, onKey }: {
  q: string; open: boolean; hits: SearchHit[]; active: number; input: RefObject<HTMLInputElement>;
  onType: (q: string) => void; onOpen: (o: boolean) => void; onKey: (e: KeyboardEvent<HTMLInputElement>) => void;
}) {
  return (
    <label className="goto-field">
      <Icon name="search" size={20} />
      <span className="visually-hidden">Go to a dataset, model or program</span>
      <input ref={input} type="search" value={q} placeholder="Go to a dataset, model or program" role="combobox" aria-expanded={open && hits.length > 0}
        aria-controls="goto-hits" aria-activedescendant={hits.length > 0 ? `goto-hit-${active}` : undefined}
        onChange={(e) => onType(e.target.value)} onFocus={() => onOpen(true)} onBlur={() => onOpen(false)} onKeyDown={onKey} />
      <kbd className="goto-key">/</kbd>
    </label>
  );
}

export function GoTo() {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const navigate = useNavigate();
  const hits = useSearch(q).data?.items ?? [];
  const show = useCallback(() => {
    setOpen(true);
    requestAnimationFrame(() => input.current?.focus());
  }, []);
  useGoToKey(show);
  const pick = (h: SearchHit) => {
    navigate(h.to);
    setQ('');
    setOpen(false);
  };
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    setActive((a) => moveActive(e.key, a, hits.length));
    if (e.key === 'Enter' && hits[active]) pick(hits[active]);
    if (e.key === 'Escape') setOpen(false);
  };
  const onType = (value: string) => {
    setQ(value);
    setActive(0);
    setOpen(true);
  };
  return (
    <div className={open ? 'goto goto-open' : 'goto'}>
      <button type="button" className="icon-btn goto-button" aria-label="Go to" title="Go to (/)" onClick={show}><Icon name="search" /></button>
      <div className="goto-box">
        <GoToField q={q} open={open} hits={hits} active={active} input={input} onType={onType} onOpen={setOpen} onKey={onKey} />
        {open && q.trim() !== '' && (hits.length > 0 ? <Hits hits={hits} active={active} onPick={pick} /> : <p className="goto-empty muted">Nothing by that name</p>)}
      </div>
    </div>
  );
}
