import { useQueries, useQuery } from '@tanstack/react-query';
import { parse } from 'yaml';
import { Link } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { StatusPill } from '../components/StatusPill';
import { describeGoal, type GoalSpec } from '../lib/goal';

function useGoals(ids: string[]): Record<string, string> {
  const api = useApi();
  const programs = useQueries({
    queries: ids.map((id) => ({ queryKey: ['program', id], queryFn: async () => readData(await api.GET('/programs/{id}', { params: { path: { id } } })) })),
  });
  return Object.fromEntries(programs.flatMap((q) => (q.data ? [[q.data.id, describeGoal(parse(q.data.specYaml) as GoalSpec)]] : [])));
}

type ProgramSummary = components['schemas']['ProgramSummary'];

function ProgramTable({ items }: { items: ProgramSummary[] }) {
  const goals = useGoals(items.map((p) => p.id));
  return (
    <div className="table-scroll">
      <table>
        <caption>Programs</caption>
        <thead>
          <tr><th>Program</th><th>Goal</th><th>Version</th><th>Dataset</th><th>Last run</th><th>Next</th></tr>
        </thead>
        <tbody>
          {items.map((p) => (
            <tr key={p.id}>
              <th>{p.id}</th>
              <td>{goals[p.id] ?? ''}</td>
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
  );
}

export function ProgramsPage() {
  const api = useApi();
  const list = useQuery({ queryKey: ['programs'], queryFn: async () => readData(await api.GET('/programs')) });
  return (
    <section>
      <h1>Stage 4: Set a goal</h1>
      <p className="help">
        A goal is a program: one YAML file that says which rows have a gap, which actions may close it, the daily
        budgets, the holdout share and how success is measured. The holdout is a share of gaps CEAP leaves alone on
        purpose, so the results can show what the actions changed.
      </p>
      <div className="toolbar">
        <Link className="button" to="/programs/new">Set a goal</Link>
      </div>
      {list.isError && <p role="alert">{list.error.message}</p>}
      {list.isPending && <p className="loading">Loading programs…</p>}
      {list.data && <ProgramTable items={list.data.items} />}
    </section>
  );
}
