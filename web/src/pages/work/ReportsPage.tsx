import { Link, useNavigate } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { NEW_REPORT_TITLE } from './PinToReport';
import { MEMO_STATE_WORDS, useMemos, useReports, useSaveReport, type MemoSummary, type UnitGroup } from './docQueries';
import { useUnit, withUnit } from '../../lib/unit';
import { isTestWork } from '../../lib/testWork';

function MemoItem({ m }: { m: MemoSummary }) {
  return (
    <li>
      <Link to={`/reports/memos/${m.id}`} className="list-item">
        <span className="list-item-text"><strong>{m.title}</strong>{m.line && <span className="muted"> {m.line}</span>}</span>
        <Chip tone={m.state === 'decided' ? 'success' : 'warning'}>{MEMO_STATE_WORDS[m.state]}</Chip>
      </Link>
    </li>
  );
}

function MemoGroups({ items, groups }: { items: MemoSummary[]; groups: UnitGroup[] }) {
  const byId = new Map(items.map((m) => [m.id, m]));
  return (
    <>
      {groups.map((g) => (
        <section key={g.unit} className="memo-group" aria-label={g.unitPath.join(' › ')}>
          <h3>{g.unitPath.join(' › ')} <span className="muted">· {g.text}</span></h3>
          <ul className="list-items">{g.ids.flatMap((id) => { const m = byId.get(id); return m ? [<MemoItem key={id} m={m} />] : []; })}</ul>
        </section>
      ))}
    </>
  );
}

function Memos({ unit }: { unit?: string }) {
  const memos = useMemos(unit, true);
  if (memos.isPending) return <Skeleton label="Listing the memos" />;
  if (memos.isError) return <ErrorState error={memos.error} onRetry={() => void memos.refetch()} />;
  if (memos.data.items.length === 0) return <EmptyState title="No memo yet" text="Open a proposal or a model and press Make a memo. CEAP writes one page with every number pinned." />;
  if (memos.data.groups) return <MemoGroups items={memos.data.items} groups={memos.data.groups} />;
  return <ul className="list-items">{memos.data.items.filter((m) => !isTestWork(m.id, m.title)).map((m) => <MemoItem key={m.id} m={m} />)}</ul>;
}

function Reports({ unit }: { unit?: string }) {
  const reports = useReports(unit);
  const save = useSaveReport();
  const go = useNavigate();
  const create = () => save.mutate({ title: NEW_REPORT_TITLE, blocks: [] }, { onSuccess: (r) => go(`/reports/${r.id}`) });
  if (reports.isPending) return <Skeleton label="Listing the reports" />;
  if (reports.isError) return <ErrorState error={reports.error} onRetry={() => void reports.refetch()} />;
  return (
    <>
      {reports.data.items.length === 0 && <p className="muted">No report yet. Pin a number or a chart to a report, or start an empty one.</p>}
      <ul className="list-items">
        {reports.data.items.filter((r) => !isTestWork(r.id, r.title)).map((r) => (
          <li key={r.id}><Link to={`/reports/${r.id}`} className="list-item"><span className="list-item-text"><strong>{r.title}</strong> <span className="muted">{count(r.blocks)} {r.blocks === 1 ? 'block' : 'blocks'}, saved {dateTime(r.savedAt)}</span></span></Link></li>
        ))}
      </ul>
      <Button variant="outlined" icon="add" onClick={create} disabled={save.isPending}>New report</Button>
    </>
  );
}

export function ReportsPage() {
  const unit = useUnit();
  return (
    <div className="page">
      <PageHeader title="Reports" subtitle="Decision memos and reports built from pinned numbers, so every number keeps its source." />
      <Card title="Decision memos"><Memos unit={unit} /></Card>
      <Card title="Reports"><Reports unit={unit} /></Card>
      <p><Link to={withUnit('/audit', unit)}>Open the audit trail</Link>: who decided what, with the numbers shown at that time.</p>
    </div>
  );
}
