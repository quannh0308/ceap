import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';

export function DatasetsPage() {
  const api = useApi();
  const list = useQuery({ queryKey: ['datasets'], queryFn: async () => readData(await api.GET('/datasets')) });
  return (
    <section>
      <h1>Stage 2: Connect data</h1>
      <div className="toolbar">
        <Link className="button" to="/datasets/new">Upload a file</Link>
      </div>
      {list.isError && <p role="alert">{list.error.message}</p>}
      {list.isPending && <p className="loading">Loading datasets…</p>}
      <ul className="row-list">
        {list.data?.items.map((d) => (
          <li key={d.id}>
            <Link to={`/datasets/${d.id}`}>{d.id}</Link> version {d.version}: {d.status}, {d.rowCount} rows
          </li>
        ))}
      </ul>
      {list.data?.items.length === 0 && <p className="empty">No datasets yet.</p>}
    </section>
  );
}
