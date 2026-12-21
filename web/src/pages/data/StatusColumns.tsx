import { useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { label, readableName } from '../../lib/words';
import { useSnackbar } from '../../ui/Snackbar';
import { Card, describeProblem, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useSetStatusColumns, useStatusColumns, type StatusColumns as Status } from './homeQueries';
import { NotReady } from './NotReady';

function StatusSwitch({ id, enabled }: { id: string; enabled: boolean }) {
  const save = useSetStatusColumns(id);
  const notify = useSnackbar();
  const flip = () => save.mutate(!enabled, { onSuccess: (s) => notify(s.enabled ? 'Status columns turned on' : 'Status columns turned off'), onError: (e) => notify(`Could not save: ${describeProblem(e)}`) });
  return (
    <button type="button" role="switch" aria-checked={enabled} className="switch" disabled={save.isPending} onClick={flip}>
      <span className="switch-track" aria-hidden="true"><span className="switch-thumb" /></span>
      <span>Rewrite them after each data change</span>
    </button>
  );
}

function Written({ data }: { data: Status }) {
  return (
    <>
      <Card title="Records per next action">
        <ul className="value-list">{data.counts.map((c) => <li key={c.nextAction}><span>{label(c.nextAction)}</span><span>{count(c.rows)}</span></li>)}</ul>
      </Card>
      <Sample data={data} />
    </>
  );
}

function Sample({ data }: { data: Status }) {
  const names = data.columns.map((c) => c.name);
  return (
    <Card title="Sample rows">
      <div className="table-wrap" tabIndex={0} role="region" aria-label="Sample rows table">
        <table className="data-table sample-table">
          <caption className="visually-hidden">Sample rows</caption>
          <thead><tr>{names.map((n) => <th key={n} scope="col">{readableName(n)}</th>)}</tr></thead>
          <tbody>{data.sample.slice(0, 20).map((row, i) => <tr key={i}>{names.map((n) => <td key={n} data-label={readableName(n)}>{row[n] ?? ''}</td>)}</tr>)}</tbody>
        </table>
      </div>
    </Card>
  );
}

export function describeWritten(data: Status): string {
  if (data.rows > 0 && data.lastWritten) return `On, last written ${dateTime(data.lastWritten)}. CEAP keeps them in a separate table next to your data.`;
  return 'Turn them on and CEAP writes one row per record next to your data.';
}

export function StatusColumns() {
  const { id = '' } = useParams();
  const status = useStatusColumns(id);
  if (status.isPending) return <Skeleton label="Loading status columns" />;
  if (status.isError) return <NotReady what="Status columns" error={status.error} onRetry={() => void status.refetch()} />;
  const data = status.data;
  const where = describeWritten(data);
  return (
    <div className="data-page">
      <PageHeader title="Columns CEAP adds" subtitle={where} actions={<StatusSwitch id={id} enabled={data.enabled} />} />
      <Card title={`One row per ${readableName(data.entity)}`}>
        <ul className="value-list column-list">{data.columns.map((c) => <li key={c.name}><span><strong>{readableName(c.name)}</strong> <code className="column-code">{c.name}</code></span><span className="muted">{c.description}</span></li>)}</ul>
        {data.table && <p className="muted">Table: <code className="column-code">{data.table}</code></p>}
      </Card>
      {data.rows > 0 && <Written data={data} />}
    </div>
  );
}
