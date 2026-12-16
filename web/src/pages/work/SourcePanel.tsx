import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { count, dateTime, money, percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { ErrorState, Skeleton } from '../../ui/Surfaces';
import type { components } from '../../api/schema';
import { PinToReport } from './PinToReport';
import { usePin, useRerun, type Pin } from './queries';

const SourceContext = createContext<(id: string) => void>(() => {});

export function formatPinned(value: number, unit: string): string {
  if (unit === 'share') return percent(value);
  if (unit === 'usd') return money(value);
  if (unit === 'score') return value.toFixed(3);
  if (Number.isInteger(value) || Math.abs(value) >= 10) return count(Math.round(value));
  return value.toLocaleString('en-US', { maximumFractionDigits: 1 });
}

export function SourceProvider({ children }: { children: ReactNode }) {
  const [stack, setStack] = useState<string[]>([]);
  const open = (id: string) => setStack((s) => [...s, id]);
  const current = stack.length > 0 ? stack[stack.length - 1] : null;
  return (
    <SourceContext.Provider value={open}>
      {children}
      {current && <SourcePanel id={current} canGoBack={stack.length > 1} onBack={() => setStack((s) => s.slice(0, -1))} onClose={() => setStack([])} />}
    </SourceContext.Provider>
  );
}

export function useOpenSource(): (id: string) => void {
  return useContext(SourceContext);
}

export function PinnedValue({ value, unit, pin, label }: { value: number; unit: string; pin?: string; label: string }) {
  const open = useOpenSource();
  const text = formatPinned(value, unit);
  if (!pin) return <span title="typed, not pinned">{text}</span>;
  return (
    <button type="button" className="pin-value" onClick={() => open(pin)} aria-label={`${text} ${label}: show the source`}>
      {text}
    </button>
  );
}

function describeVersions(params: Record<string, string>, tables: boolean): string {
  const ref = params.referenceDataVersion ? `, compared with the reference from data version ${params.referenceDataVersion}` : '';
  const replay = params.replay ? ` (${params.replay})` : '';
  const read = tables ? ' Each table below is read at its own table version and cut to that data version.' : '';
  return `Data version ${params.dataVersion}${replay}${ref}.${read}`;
}

function DataVersions({ pin }: { pin: Pin }) {
  if (!pin.params?.dataVersion) return null;
  return <p>{describeVersions(pin.params, Boolean(pin.reads?.length))}</p>;
}

function Reads({ pin }: { pin: Pin }) {
  if (!pin.reads?.length) return <DataVersions pin={pin} />;
  return (
    <div>
      <h3 className="source-heading">Data it read</h3>
      <DataVersions pin={pin} />
      <ul className="plain-list">
        {pin.reads.map((r) => <li key={`${r.dataset}@${r.version}`}><code>{r.dataset}</code> table version {r.version}</li>)}
      </ul>
      {pin.reads.some((r) => r.snapshot) && (
        <details className="source-details">
          <summary>Details: table snapshots</summary>
          <ul className="plain-list">{pin.reads.filter((r) => r.snapshot).map((r) => <li key={r.snapshot}><code>{r.dataset}</code>: <code>{r.snapshot}</code></li>)}</ul>
        </details>
      )}
    </div>
  );
}

function firstCell(rows?: string[][]): string {
  const v = rows?.[0]?.[0];
  if (v === undefined) return 'nothing';
  const n = Number(v);
  return Number.isFinite(n) && v !== '' ? count(n) : v;
}

function RerunResult({ result, pinned }: { result: components['schemas']['PinRerun']; pinned?: string[][] }) {
  const was = firstCell(result.pinned ?? pinned);
  return (
    <div role="status">
      <p><strong>Now {firstCell(result.result)}, pinned {was}: {result.same ? 'the same result.' : 'a different result: the data under this snapshot changed.'}</strong></p>
      <p className="muted">{result.queryId ? <>Athena query <code>{result.queryId}</code></> : null}{result.ranAt ? `, ${dateTime(result.ranAt)}` : ''}</p>
      {result.sql && <><h3 className="source-heading">SQL that Run again sent</h3><pre className="source-sql"><code>{result.sql}</code></pre></>}
    </div>
  );
}

function SqlSource({ pin }: { pin: Pin }) {
  const rerun = useRerun(pin.id);
  return (
    <>
      <h3 className="source-heading">SQL</h3>
      <pre className="source-sql"><code>{pin.sql}</code></pre>
      {pin.queryId && <p className="muted">Athena query <code>{pin.queryId}</code></p>}
      <Button variant="outlined" icon="play" onClick={() => rerun.mutate()} disabled={rerun.isPending}>Run again</Button>
      {rerun.isPending && <p className="muted" role="status">Running the same SQL on the same snapshots</p>}
      {rerun.data && <RerunResult result={rerun.data} pinned={pin.result} />}
      {rerun.isError && <ErrorState error={rerun.error} />}
    </>
  );
}

function describeRun(pin: Pin): string {
  const started = pin.params?.runStarted ? `, started ${dateTime(pin.params.runStarted)}` : '';
  const id = pin.runId ?? '';
  if (id.includes('@') && !started) return `one run per table version (${id.replace(/,/g, ', ')}); CEAP keeps no run id or start time for this job`;
  return `${id || 'not recorded'}${started}`;
}

function JobSql({ sql, evidence }: { sql?: string; evidence?: string }) {
  if (sql) return <><h3 className="source-heading">SQL the job ran</h3><pre className="source-sql"><code>{sql}</code></pre></>;
  if (evidence) return <><h3 className="source-heading">Query behind the suggestion</h3><pre className="source-sql"><code>{evidence}</code></pre><p className="muted">CEAP did not pin this number to the query: the query gives another number, or it reads a personal column. The number is the one the job wrote.</p></>;
  return <p className="muted">This number was made inside the job, and CEAP keeps no query that gives it again, so it has no Run again. It comes from the data versions below; open the run to see what it read.</p>;
}

function JobSource({ pin }: { pin: Pin }) {
  const runLink = pin.links?.[0];
  return (
    <>
      <dl className="facts">
        <div><dt>Job</dt><dd>{JOB_WORDS[pin.job ?? ''] ?? pin.job}</dd></div>
        <div><dt>Run</dt><dd>{describeRun(pin)}</dd></div>
        <div><dt>What it wrote</dt><dd>{pin.output}</dd></div>
      </dl>
      {runLink && <p><Link to={runLink.to}>Open the run: {runLink.label}</Link></p>}
      <JobSql sql={pin.params?.sql} evidence={pin.params?.evidence} />
    </>
  );
}

const JOB_WORDS: Record<string, string> = {
  ingest: 'Ingest (files to tables)', profile: 'Profile (first look at the data)', checks: 'Data health checks', rollup: 'Product rollup',
  mine: 'Fact mining', brain: 'Learn run (What CEAP learned)', home: 'Data home (suggested actions)', brief: 'Brief reader', readout: 'Readout', packs: 'Domain packs',
};

export function InputPin({ id }: { id: string }) {
  const open = useOpenSource();
  const input = usePin(id);
  const p = input.data;
  const text = p ? `${p.value !== undefined ? formatPinned(p.value, unitOf(p)) : ''} ${p.label ?? ''} (${KIND_SHORT[p.kind] ?? p.kind})` : `Pin ${id.slice(0, 12)}`;
  return <button type="button" className="text-link" onClick={() => open(id)} aria-label={`${text.trim()}: show its source`}>{text.trim()}</button>;
}

const KIND_SHORT: Record<string, string> = { sql: 'SQL', job: 'job', derived: 'worked out' };

function DerivedSource({ pin }: { pin: Pin }) {
  return (
    <>
      <h3 className="source-heading">Formula</h3>
      <p>{pin.formula}</p>
      {(pin.inputs?.length ?? 0) > 0 && (
        <>
          <h3 className="source-heading">Its inputs</h3>
          <ul className="plain-list">
            {pin.inputs?.map((id) => <li key={id}><InputPin id={id} /></li>)}
          </ul>
        </>
      )}
    </>
  );
}

const KIND_WORDS: Record<string, string> = { sql: 'Counted by SQL', job: 'Written by a CEAP job', derived: 'Worked out from other numbers' };

function isScore(pin: Pin): boolean {
  return pin.job === 'monitor' && /^PSI |AUC/.test(pin.label ?? '');
}

function namedUnit(pin: Pin): string | undefined {
  if (pin.params?.unit) return pin.params.unit;
  return /^spen[dt] this month/.test(pin.label ?? '') ? 'usd' : undefined;
}

export function unitOf(pin: Pin): string {
  const named = namedUnit(pin);
  if (named) return named;
  if (isScore(pin)) return 'score';
  const v = pin.value;
  return v !== undefined && !Number.isInteger(v) && v >= 0 && v <= 1 ? 'share' : 'count';
}

function describeKind(pin: Pin): string {
  const when = pin.ranAt ? `, pinned ${dateTime(pin.ranAt)}, the first time a page showed it` : '';
  return `${KIND_WORDS[pin.kind]}${when}. A pin never changes after CEAP stores it.`;
}

const SOURCES: Record<string, (p: { pin: Pin }) => ReactNode> = { sql: SqlSource, job: JobSource, derived: DerivedSource };

function PinBody({ pin }: { pin: Pin }) {
  const Source = SOURCES[pin.kind];
  return (
    <>
      <p className="source-value">{pin.value !== undefined && formatPinned(pin.value, unitOf(pin))} <span className="muted">{pin.label}</span></p>
      {pin.params?.note && <p className="source-note">{pin.params.note}</p>}
      <p className="muted">{describeKind(pin)}</p>
      {Source && <Source pin={pin} />}
      <Reads pin={pin} />
      {pin.kind !== 'job' && pin.links?.map((l) => <p key={l.to}><Link to={l.to}>{l.label}</Link></p>)}
      <PinToReport block={{ kind: 'number', pin: pin.id, label: pin.label, unit: unitOf(pin) }} />
    </>
  );
}

function SourcePanel({ id, canGoBack, onBack, onClose }: { id: string; canGoBack: boolean; onBack: () => void; onClose: () => void }) {
  const pin = usePin(id);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => box.current?.querySelector<HTMLElement>('button')?.focus(), [id]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [onClose]);
  return (
    <div className="scrim source-scrim" onClick={onClose}>
      <div ref={box} role="dialog" aria-modal="true" aria-labelledby="source-title" className="source-panel" onClick={(e) => e.stopPropagation()}>
        <div className="source-top">
          <h2 id="source-title" className="dialog-title">Source of this number</h2>
          <Button variant="text" icon="close" onClick={onClose}>Close</Button>
        </div>
        {canGoBack && <Button variant="text" icon="back" onClick={onBack}>Back</Button>}
        {pin.isPending && <Skeleton lines={3} label="Reading the pin" />}
        {pin.isError && <ErrorState error={pin.error} onRetry={() => void pin.refetch()} />}
        {pin.data && <PinBody pin={pin.data} />}
      </div>
    </div>
  );
}

export function SourceButton({ pin, label }: { pin?: string; label: string }) {
  const open = useOpenSource();
  if (!pin) return null;
  return <button type="button" className="text-link source-button" onClick={() => open(pin)}>{label}</button>;
}
