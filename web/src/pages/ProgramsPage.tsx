import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { StatusPill } from '../components/StatusPill';

export function ProgramsPage() {
  const api = useApi();
  const list = useQuery({ queryKey: ['programs'], queryFn: async () => readData(await api.GET('/programs')) });
  return (
    <section>
      <h1>Stage 4: Programs</h1>
      <div className="toolbar">
        <Link className="button" to="/programs/new">Set a goal</Link>
      </div>
      {list.isError && <p role="alert">{list.error.message}</p>}
      {list.isPending && <p className="loading">Loading programs…</p>}
      <div className="table-scroll">
      <table>
        <caption>Programs</caption>
        <thead>
          <tr><th>Program</th><th>Version</th><th>Dataset</th><th>Last run</th><th>Next</th></tr>
        </thead>
        <tbody>
          {list.data?.items.map((p) => (
            <tr key={p.id}>
              <th>{p.id}</th>
              <td className="num">{p.version}</td>
              <td>{p.dataset}</td>
              <td>{p.lastRunStatus ? <StatusPill status={p.lastRunStatus} /> : 'none'}</td>
              <td className="links">
                <Link to={`/programs/${p.id}/preview`}>Preview</Link> <Link to={`/programs/${p.id}/actions`}>Actions</Link>{' '}
                <Link to={`/programs/${p.id}/results`}>Results</Link>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      </div>
    </section>
  );
}
