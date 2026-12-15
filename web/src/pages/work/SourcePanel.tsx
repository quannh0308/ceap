import { createContext, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { count, dateTime, percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { ErrorState, Skeleton } from '../../ui/Surfaces';
import { usePin, useRerun, type Pin } from './queries';

const SourceContext = createContext<(id: string) => void>(() => {});

export function formatPinned(value: number, unit: string): string {
  if (unit === 'share') return percent(value);
  return count(value);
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

function Reads({ pin }: { pin: Pin }) {
  if (!pin.reads?.length) return null;
  return (
    <div>
      <h3 className="source-heading">Data it read</h3>
      <ul className="plain-list">
        {pin.reads.map((r) => <li key={`${r.dataset}@${r.version}`}><code>{r.dataset}</code> version {r.version}{r.snapshot ? <>, snapshot <code>{r.snapshot}</code></> : null}</li>)}
      </ul>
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
      {rerun.data && <p role="status">{rerun.data.same ? 'Same result as when CEAP pinned it.' : 'A different result: the data under this snapshot changed.'}</p>}
      {rerun.isError && <ErrorState error={rerun.error} />}
    </>
  );
}

function JobSource({ pin }: { pin: Pin }) {
  return (
    <>
      <dl className="facts">
        <div><dt>Job</dt><dd>{pin.job}</dd></div>
        <div><dt>Run</dt><dd><code>{pin.runId || 'not recorded'}</code></dd></div>
        <div><dt>Output</dt><dd>{pin.output}</dd></div>
      </dl>
      {pin.params?.evidence && <><h3 className="source-heading">What it counts</h3><pre className="source-sql"><code>{pin.params.evidence}</code></pre></>}
    </>
  );
}

function DerivedSource({ pin }: { pin: Pin }) {
  const open = useOpenSource();
  return (
    <>
      <h3 className="source-heading">Formula</h3>
      <p>{pin.formula}</p>
      {(pin.inputs?.length ?? 0) > 0 && (
        <>
          <h3 className="source-heading">Its inputs</h3>
          <ul className="plain-list">
            {pin.inputs?.map((id) => <li key={id}><button type="button" className="text-link" onClick={() => open(id)}>Pin {id.slice(0, 12)}</button></li>)}
          </ul>
        </>
      )}
    </>
  );
}

const KIND_WORDS: Record<string, string> = { sql: 'Counted by SQL', job: 'Written by a CEAP job', derived: 'Worked out from other numbers' };

export function unitOf(pin: Pin): string {
  if (pin.params?.unit) return pin.params.unit;
  return pin.value !== undefined && !Number.isInteger(pin.value) ? 'share' : 'count';
}

function describeKind(pin: Pin): string {
  const when = pin.ranAt ? `, pinned ${dateTime(pin.ranAt)}` : '';
  return `${KIND_WORDS[pin.kind]}${when}. A pin never changes after CEAP stores it.`;
}

const SOURCES: Record<string, (p: { pin: Pin }) => ReactNode> = { sql: SqlSource, job: JobSource, derived: DerivedSource };

function PinBody({ pin }: { pin: Pin }) {
  const Source = SOURCES[pin.kind];
  return (
    <>
      <p className="source-value">{pin.value !== undefined && formatPinned(pin.value, unitOf(pin))} <span className="muted">{pin.label}</span></p>
      <p className="muted">{describeKind(pin)}</p>
      {Source && <Source pin={pin} />}
      <Reads pin={pin} />
      {pin.links?.map((l) => <p key={l.to}><Link to={l.to}>{l.label}</Link></p>)}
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
