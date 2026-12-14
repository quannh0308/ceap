import { useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { label } from '../../lib/words';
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
      <span>Write status columns</span>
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
          <thead><tr>{names.map((n) => <th key={n} scope="col">{n}</th>)}</tr></thead>
          <tbody>{data.sample.slice(0, 20).map((row, i) => <tr key={i}>{names.map((n) => <td key={n} data-label={n}>{row[n] ?? ''}</td>)}</tr>)}</tbody>
        </table>
      </div>
    </Card>
  );
}

export function StatusColumns() {
  const { id = '' } = useParams();
  const status = useStatusColumns(id);
  if (status.isPending) return <Skeleton label="Loading status columns" />;
  if (status.isError) return <NotReady what="Status columns" />;
  const data = status.data;
  const where = data.table ? `CEAP writes them to ${data.table}${data.lastWritten ? `, last on ${dateTime(data.lastWritten)}` : ''}.` : 'Turn them on and CEAP writes one row per record next to your data.';
  return (
    <div className="data-page">
      <PageHeader title="Columns CEAP adds" subtitle={where} actions={<StatusSwitch id={id} enabled={data.enabled} />} />
      <Card title={`One row per ${data.entity}`}>
        <ul className="value-list column-list">{data.columns.map((c) => <li key={c.name}><code>{c.name}</code><span className="muted">{c.description}</span></li>)}</ul>
      </Card>
      {data.enabled && data.rows > 0 && <Written data={data} />}
    </div>
  );
}
