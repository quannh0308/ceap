import { useEffect, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { OwnerLine } from '../../components/OwnerLine';
import { count } from '../../lib/format';
import { Button, IconButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { ErrorState, Skeleton } from '../../ui/Surfaces';
import { BandBars } from './MemoPage';
import { PinnedValue } from './SourcePanel';
import { MEMO_STATE_WORDS, useDeleteReport, useMemos, useReport, useSaveReport, type ReportBlock } from './docQueries';

export function moveBlock(blocks: ReportBlock[], i: number, by: number): ReportBlock[] {
  const j = i + by;
  if (j < 0 || j >= blocks.length) return blocks;
  const out = [...blocks];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}

const KIND_WORDS: Record<string, string> = { heading: 'Heading', text: 'Text', number: 'Number', chart: 'Chart', memo: 'Memo' };

function MemoBlock({ id }: { id: string }) {
  const memo = (useMemos().data?.items ?? []).find((m) => m.id === id);
  if (!memo) return <Link to={`/reports/memos/${id}`}>{id}</Link>;
  return <span><Link to={`/reports/memos/${id}`}>{memo.title}</Link> <Chip tone={memo.state === 'decided' ? 'success' : 'warning'}>{MEMO_STATE_WORDS[memo.state]}</Chip>{memo.line && <span className="muted"> {memo.line}</span>}</span>;
}

const BODIES: Record<string, (p: { b: ReportBlock; onText: (t: string) => void }) => ReactNode> = {
  heading: TextBody,
  text: TextBody,
  number: ({ b }) => <span><PinnedValue value={b.value ?? 0} unit={b.unit ?? 'count'} pin={b.pin} label={b.label ?? ''} /> {b.label}{b.note && <span className="block-note">{b.note}</span>}</span>,
  chart: ({ b }) => (b.chart ? <BandBars chart={b.chart} /> : null),
  memo: ({ b }) => <MemoBlock id={b.memo ?? ''} />,
};

function TextBody({ b, onText }: { b: ReportBlock; onText: (t: string) => void }) {
  return <input className="block-text" aria-label={`${KIND_WORDS[b.kind]} text`} value={b.text ?? ''} onChange={(e) => onText(e.target.value)} />;
}

function BlockBody({ b, onText }: { b: ReportBlock; onText: (t: string) => void }) {
  const Body = BODIES[b.kind];
  return Body ? <Body b={b} onText={onText} /> : null;
}

function BlockRow({ b, i, n, onChange }: { b: ReportBlock; i: number; n: number; onChange: (next: ReportBlock[] | ((all: ReportBlock[]) => ReportBlock[])) => void }) {
  return (
    <li className={`report-block report-${b.layout ?? 'full'}`}>
      <div className="block-head noprint">
        <strong>{KIND_WORDS[b.kind]}</strong>
        {b.typed && <Chip tone="warning">typed, not pinned</Chip>}
        <span className="block-tools">
          <IconButton icon="chevron" label={`Move block ${i + 1} up`} onClick={() => onChange((all) => moveBlock(all, i, -1))} />
          <IconButton icon="back" label={`Move block ${i + 1} down`} onClick={() => onChange((all) => moveBlock(all, i, 1))} />
          <IconButton icon="close" label={`Remove block ${i + 1}`} onClick={() => onChange((all) => all.filter((_, k) => k !== i))} />
        </span>
      </div>
      <BlockBody b={b} onText={(t) => onChange((all) => all.map((x, k) => (k === i ? { ...x, text: t } : x)))} />
      {b.footer && <p className="block-footer muted">{b.footer}</p>}
      {b.typed && <p className="block-footer typed-footer">Typed, not pinned: a person typed this number, and it has no source.</p>}
      {i < n - 1 && <hr className="print-break" />}
    </li>
  );
}

function AddBlocks({ onAdd }: { onAdd: (b: ReportBlock) => void }) {
  const [label, setLabel] = useState('');
  const [value, setValue] = useState('');
  return (
    <div className="add-blocks noprint">
      <Button variant="outlined" icon="add" onClick={() => onAdd({ kind: 'heading', text: 'New heading' })}>Add heading</Button>
      <Button variant="outlined" icon="add" onClick={() => onAdd({ kind: 'text', text: '' })}>Add text</Button>
      <label>Typed number <input aria-label="Typed number value" inputMode="decimal" value={value} onChange={(e) => setValue(e.target.value)} /></label>
      <input aria-label="Typed number label" placeholder="what it counts" value={label} onChange={(e) => setLabel(e.target.value)} />
      <Button variant="outlined" disabled={value === '' || Number.isNaN(Number(value))} onClick={() => { onAdd({ kind: 'number', value: Number(value), label, typed: true }); setValue(''); setLabel(''); }}>Add typed number</Button>
    </div>
  );
}

export function ReportPage() {
  const { id = '' } = useParams();
  const report = useReport(id);
  const save = useSaveReport(id);
  const del = useDeleteReport();
  const go = useNavigate();
  const [blocks, setBlocks] = useState<ReportBlock[]>([]);
  const [title, setTitle] = useState('');
  useEffect(() => {
    if (report.data) {
      setBlocks(report.data.blocks);
      setTitle(report.data.title);
    }
  }, [report.data]);
  if (report.isPending) return <Skeleton label="Reading the report" />;
  if (report.isError) return <ErrorState error={report.error} onRetry={() => void report.refetch()} />;
  const remove = () => {
    if (window.confirm(`Delete the report "${title}"? It goes off the list, and the audit trail keeps the delete.`)) del.mutate(id, { onSuccess: () => go('/reports') });
  };
  const store = (exportIt: boolean) => save.mutate({ title, blocks, export: exportIt }, { onSuccess: () => exportIt && window.print() });
  return (
    <div className="page report-page">
      <p className="crumbs noprint"><Link to="/reports">Reports</Link></p>
      <h1 className="visually-hidden">{title || 'Report'}</h1>
      <input className="report-title" aria-label="Report title" value={title} onChange={(e) => setTitle(e.target.value)} />
      <OwnerLine kind="report" id={id} />
      <div className="memo-actions noprint">
        <Button onClick={() => store(false)} disabled={save.isPending}>Save</Button>
        <Button variant="outlined" onClick={() => store(true)}>Export PDF</Button>
        <Button variant="outlined" icon="close" onClick={remove} disabled={del.isPending}>Delete</Button>
        <span className="muted">Version {report.data.version}, {count(blocks.length)} {blocks.length === 1 ? 'block' : 'blocks'}</span>
      </div>
      {save.isError && <ErrorState error={save.error} />}
      {del.isError && <ErrorState error={del.error} />}
      <p className="lead noprint">Pin any number or chart with Pin to report. Numbers you type are marked "typed, not pinned".</p>
      <ol className="report-blocks">{blocks.map((b, i) => <BlockRow key={`${b.id ?? i}-${i}`} b={b} i={i} n={blocks.length} onChange={(next) => setBlocks(typeof next === 'function' ? next : () => next)} />)}</ol>
      <AddBlocks onAdd={(b) => setBlocks((all) => [...all, b])} />
    </div>
  );
}
