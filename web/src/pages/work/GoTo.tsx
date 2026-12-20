import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type RefObject } from 'react';
import { useNavigate } from 'react-router-dom';
import { familyName, readableName } from '../../lib/words';
import { isTestCopy } from '../../lib/testData';
import { useUnit } from '../../lib/unit';
import { useModels, type ModelRow } from './docQueries';
import { Icon } from '../../ui/Icon';
import { useSearch, type SearchHit } from './queries';
import { useDatasets } from '../../api/queries';

const KIND_WORDS: Record<string, string> = { dataset: 'Data', model: 'Model', program: 'Program', memo: 'Memo', report: 'Report' };

export function isGoToKey(e: { key: string; ctrlKey: boolean; metaKey: boolean; target: EventTarget | null }): boolean {
  const typing = e.target instanceof HTMLElement && (e.target.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(e.target.tagName));
  if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') return true;
  return e.key === '/' && !typing;
}

/** matchModels finds the portfolio's models whose name, outcome, family or verdict holds every word of the query. */
function findModels(rows: ModelRow[], q: string): ModelRow[] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  return rows.filter((r) => {
    const text = `${r.name} ${r.outcome} ${r.family ? familyName(r.family) : ''} ${r.verdict}`.toLowerCase();
    return words.every((w) => text.includes(w));
  });
}

export function matchModels(rows: ModelRow[], q: string): SearchHit[] {
  return findModels(rows, q).map((r) => ({ kind: 'model', id: r.ref, label: r.name, note: r.family ? `on ${familyName(r.family)}` : undefined, to: r.link }));
}

/** addSameSource adds the datasets whose id starts with the same source word as a dataset hit, such as HDFS 1b for a
 * hit on HDFS logs, so a search by what the data holds finds every load of that source. */
export function addSameSource(hits: SearchHit[], ids: string[]): SearchHit[] {
  const seen = new Set(hits.filter((h) => h.kind === 'dataset').map((h) => h.id));
  const sources = new Set([...seen].map((id) => id.split('_')[0]));
  const more = ids.filter((id) => !seen.has(id) && id.includes('_') && sources.has(id.split('_')[0]));
  return [...hits, ...more.map((id) => ({ kind: 'dataset', id, label: id, to: `/data/${id}` }))];
}

export function addModelData(hits: SearchHit[], rows: ModelRow[], q: string, ids: string[]): SearchHit[] {
  const seen = new Set(hits.filter((h) => h.kind === 'dataset').map((h) => h.id));
  const families = [...new Set(findModels(rows, q).map((r) => r.family ?? ''))].filter((f) => f && !seen.has(f) && ids.includes(f));
  return [...hits, ...families.map((id) => ({ kind: 'dataset', id, label: id, to: `/data/${id}` }))];
}

/** mergeHits puts the server's hits and the portfolio's model hits together, each model once, test copies last. */
export function mergeHits(server: SearchHit[], models: SearchHit[]): SearchHit[] {
  const seen = new Set(server.map((h) => `${h.kind}:${h.id}`));
  const all = [...server, ...models.filter((h) => !seen.has(`${h.kind}:${h.id}`))];
  const test = (h: SearchHit) => h.kind === 'dataset' && isTestCopy(h.id);
  return [...all.filter((h) => !test(h)), ...all.filter(test)];
}

/** describeHit is the muted line under a hit: where it lives in words, never its raw id. */
export function describeHit(h: SearchHit): string {
  if (h.kind === 'dataset') return isTestCopy(h.id) ? 'Test data' : '';
  const note = h.note?.replace(/^on (\S+)$/, (_, id: string) => `on ${familyName(id)}`);
  return note ?? '';
}

function hitName(h: SearchHit): string {
  return h.kind === 'dataset' ? familyName(h.label) : readableName(h.label);
}

function Hits({ hits, active, onPick }: { hits: SearchHit[]; active: number; onPick: (h: SearchHit) => void }) {
  return (
    <ul className="goto-hits" role="listbox" id="goto-hits" aria-label="Places that match">
      {hits.map((h, i) => (
        <li key={`${h.kind}-${h.id}`} role="option" aria-selected={i === active} id={`goto-hit-${i}`}>
          <button type="button" className="goto-hit" onMouseDown={(e) => e.preventDefault()} onClick={() => onPick(h)}>
            <span className="goto-kind">{KIND_WORDS[h.kind]}</span>
            <span>{hitName(h)}</span>
            {describeHit(h) && <span className="muted goto-id">{describeHit(h)}</span>}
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

function useHits(q: string, open: boolean): SearchHit[] {
  const unit = useUnit();
  const models = useModels(unit, false, open).data?.items ?? [];
  const ids = (useDatasets(unit).data?.items ?? []).map((d) => d.id);
  return mergeHits(addSameSource(addModelData(useSearch(q).data?.items ?? [], models, q, ids), ids), matchModels(models, q));
}

export function GoTo() {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const navigate = useNavigate();
  const hits = useHits(q, open);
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
