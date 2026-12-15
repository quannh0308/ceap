import { Link, useNavigate } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Card, EmptyState, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { NEW_REPORT_TITLE } from './PinToReport';
import { MEMO_STATE_WORDS, useMemos, useReports, useSaveReport } from './docQueries';

function Memos() {
  const memos = useMemos();
  if (memos.isPending) return <Skeleton label="Listing the memos" />;
  if (memos.isError) return <ErrorState error={memos.error} onRetry={() => void memos.refetch()} />;
  if (memos.data.items.length === 0) return <EmptyState title="No memo yet" text="Open a proposal or a model and press Make a memo. CEAP writes one page with every number pinned." />;
  return (
    <ul className="list-items">
      {memos.data.items.map((m) => (
        <li key={m.id}>
          <Link to={`/reports/memos/${m.id}`} className="list-item">
            <span className="list-item-text"><strong>{m.title}</strong>{m.line && <span className="muted"> {m.line}</span>}</span>
            <Chip tone={m.state === 'decided' ? 'success' : 'warning'}>{MEMO_STATE_WORDS[m.state]}</Chip>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function Reports() {
  const reports = useReports();
  const save = useSaveReport();
  const go = useNavigate();
  const create = () => save.mutate({ title: NEW_REPORT_TITLE, blocks: [] }, { onSuccess: (r) => go(`/reports/${r.id}`) });
  if (reports.isPending) return <Skeleton label="Listing the reports" />;
  if (reports.isError) return <ErrorState error={reports.error} onRetry={() => void reports.refetch()} />;
  return (
    <>
      {reports.data.items.length === 0 && <p className="muted">No report yet. Pin a number or a chart to a report, or start an empty one.</p>}
      <ul className="list-items">
        {reports.data.items.map((r) => (
          <li key={r.id}><Link to={`/reports/${r.id}`} className="list-item"><span className="list-item-text"><strong>{r.title}</strong> <span className="muted">{count(r.blocks)} {r.blocks === 1 ? 'block' : 'blocks'}, saved {dateTime(r.savedAt)}</span></span></Link></li>
        ))}
      </ul>
      <Button variant="outlined" icon="add" onClick={create} disabled={save.isPending}>New report</Button>
    </>
  );
}

export function ReportsPage() {
  return (
    <div className="page">
      <PageHeader title="Reports" subtitle="Decision memos and reports built from pinned numbers, so every number keeps its source." />
      <Card title="Decision memos"><Memos /></Card>
      <Card title="Reports"><Reports /></Card>
      <p><Link to="/audit">Open the audit trail</Link>: who decided what, with the numbers shown at that time.</p>
    </div>
  );
}
