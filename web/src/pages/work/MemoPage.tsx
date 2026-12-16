import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { OwnerLine, UsesLine } from '../../components/OwnerLine';
import { useDatasets } from '../../api/queries';
import { dateTime, percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { ErrorState, Skeleton } from '../../ui/Surfaces';
import { PinToReport } from './PinToReport';
import { useOpenSource } from './SourcePanel';
import { MEMO_STATE_WORDS, splitPlaceholders, useMemo, useUpdateMemo, type Memo, type MemoChart, type MemoNumber } from './docQueries';

export function PinnedText({ text, numbers }: { text: string; numbers: MemoNumber[] }) {
  const open = useOpenSource();
  return (
    <>
      {splitPlaceholders(text, numbers).map((p, i) => (p.number?.otherUnit
        ? <span key={i}>{p.number.text} <span className="muted">(source in another unit)</span></span>
        : p.number
        ? <button key={i} type="button" className="pin-value" onClick={() => open(p.number!.pin)} aria-label={`${p.number.text} ${p.number.label}: show the source`}>{p.number.text}</button>
        : <span key={i}>{p.text}</span>))}
    </>
  );
}

export function BandBars({ chart }: { chart: MemoChart }) {
  const top = Math.max(...chart.bars.map((b) => b.value), 0.0001);
  return (
    <figure className="memo-chart">
      <figcaption className="memo-chart-title">{chart.title}</figcaption>
      <ul className="band-bars" aria-label={chart.title}>
        {chart.bars.map((b) => (
          <li key={b.label} className={b.highlight ? 'band-bar band-bar-on' : 'band-bar'}>
            <span className="band-label">{b.label}</span>
            <span className="band-track" aria-hidden="true"><span className="band-fill" style={{ width: `${(100 * b.value) / top}%` }} /></span>
            <span className="band-value">{percent(b.value)}</span>
          </li>
        ))}
      </ul>
      <p className="muted">{chart.note}</p>
      <div className="noprint"><PinToReport block={{ kind: 'chart', pin: chart.pin, chart, label: chart.title }} /></div>
    </figure>
  );
}

function PinOutcome({ pin }: { pin?: string }) {
  if (!pin) return null;
  return <div className="noprint"><PinToReport block={{ kind: 'number', pin, unit: 'count' }} /></div>;
}

function MemoParts({ memo }: { memo: Memo }) {
  return (
    <>
      {memo.parts.map((p) => (
        <section key={p.key} className="memo-part" aria-label={p.title}>
          <h2>{p.title}</h2>
          {p.text && <p><PinnedText text={p.text} numbers={memo.numbers} /></p>}
          {p.key === 'outcome' && <PinOutcome pin={memo.outcomePin} />}
          {p.charts?.map((c) => <BandBars key={c.pin} chart={c} />)}
          {(p.items?.length ?? 0) > 0 && <ul>{p.items?.map((it) => <li key={it}><PinnedText text={it} numbers={memo.numbers} /></li>)}</ul>}
        </section>
      ))}
    </>
  );
}

function Changed({ memo }: { memo: Memo }) {
  if (memo.changed.length === 0) return memo.version > 1 ? <p className="muted noprint">No number changed since version {memo.version - 1}.</p> : null;
  return (
    <div className="memo-changed noprint" role="status">
      <strong>Changed since version {memo.version - 1}:</strong>
      <ul>{memo.changed.map((c) => <li key={c.label}>{c.label}: {c.before} → {c.after}</li>)}</ul>
    </div>
  );
}

function StateChip({ memo }: { memo: Memo }) {
  const suffix = memo.decision && !memo.decided ? `: ${memo.decision}` : '';
  return <Chip tone={memo.state === 'decided' ? 'success' : 'warning'}>{MEMO_STATE_WORDS[memo.state]}{suffix}</Chip>;
}

function MemoActions({ memo }: { memo: Memo }) {
  const update = useUpdateMemo(memo.id);
  const exportPdf = () => update.mutate({ action: 'export' }, { onSettled: () => window.print() });
  const open = memo.state !== 'decided';
  return (
    <div className="memo-actions noprint">
      <StateChip memo={memo} />
      <Button variant="outlined" onClick={exportPdf}>Export PDF</Button>
      <Button variant="outlined" onClick={() => update.mutate({ action: 'refresh' })} disabled={update.isPending}>Refresh</Button>
      <Button variant="outlined" onClick={() => update.mutate({ action: 'share' })} disabled={update.isPending}>Share</Button>
      {open && <Button onClick={() => update.mutate({ action: 'decide', decision: 'approve' })}>Approve</Button>}
      {open && <Button variant="outlined" onClick={() => update.mutate({ action: 'decide', decision: 'reject' })}>Reject</Button>}
      {update.variables?.action === 'share' && update.isSuccess && <span role="status" className="muted">Shared: the audit trail has the entry.</span>}
      {update.isError && <ErrorState error={update.error} />}
    </div>
  );
}

export function describeDecided(memo: Memo): string | null {
  const d = memo.decided;
  if (!d) return null;
  const who = d.who ? ` by ${d.who}` : '';
  const on = d.version === memo.version ? `on this version (${d.version})` : `on version ${d.version}; this is version ${memo.version}`;
  return `Decided: ${d.text}, ${dateTime(d.at)}${who}, ${on}.`;
}

function DecidedLine({ memo }: { memo: Memo }) {
  const text = describeDecided(memo);
  if (!text) return null;
  return <p className="memo-decided" role="status">{text} <Link className="noprint" to={`/audit#${memo.decided!.entry}`}>Open the audit entry</Link></p>;
}

function Versions({ memo, onPick }: { memo: Memo; onPick: (v: number) => void }) {
  if (memo.versions < 2) return null;
  return (
    <label className="memo-versions noprint">Version{' '}
      <select value={memo.version} onChange={(e) => onPick(Number(e.target.value))}>
        {Array.from({ length: memo.versions }, (_, i) => memo.versions - i).map((v) => <option key={v} value={v}>{v}{v === memo.versions ? ' (newest)' : ''}</option>)}
      </select>
    </label>
  );
}

function MemoUses({ id, family }: { id: string; family: string }) {
  const tables = (useDatasets().data?.items ?? []).filter((d) => d.id === family || d.family?.id === family).map((d) => d.id);
  return <UsesLine kind="memo" id={id} tables={tables} />;
}

export function MemoPage() {
  const { id = '' } = useParams();
  const [version, setVersion] = useState<number | undefined>();
  const memo = useMemo(id, version);
  if (memo.isPending) return <Skeleton label="Reading the memo" />;
  if (memo.isError) return <ErrorState error={memo.error} onRetry={() => void memo.refetch()} />;
  const m = memo.data;
  return (
    <div className="page memo-page">
      <p className="crumbs noprint"><Link to="/reports">Reports</Link> / Memos</p>
      <div className="memo-head noprint"><h1>Decision memo</h1><MemoActions memo={m} /></div>
      <OwnerLine kind="memo" id={id} />
      <MemoUses id={id} family={m.source.family} />
      <Versions memo={m} onPick={(v) => setVersion(v === m.versions ? undefined : v)} />
      <Changed memo={m} />
      <article className="memo-sheet">
        <p className="muted">{m.source.kind === 'goal' ? 'Goal' : 'Model'} · {m.source.family} · version {m.version} · pins frozen {dateTime(m.frozenAt)}</p>
        <p className="memo-title">{m.title}</p>
        {m.period && <p className="memo-period">{m.period}</p>}
        <DecidedLine memo={m} />
        {m.summary && <p className="memo-summary"><PinnedText text={m.summary} numbers={m.numbers} /></p>}
        <MemoParts memo={m} />
        <p className="memo-foot muted">Every number is a pin: click it to see the SQL or job that made it. {m.words === 'model' ? 'The language model worded the problem and the summary; CEAP put in each number.' : 'CEAP wrote this text from its facts.'}</p>
      </article>
    </div>
  );
}
