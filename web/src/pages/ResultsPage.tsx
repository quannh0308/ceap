import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { StatusPill } from '../components/StatusPill';
import { StatTiles, type Stat } from '../components/StatTiles';
import { formatCount, formatPercent as percent } from '../lib/format';

type Readout = components['schemas']['Readout'];

export function buildReadoutStats(readout: Readout): Stat[] {
  const { treated, holdout } = readout.arms;
  const stats: Stat[] = [
    { label: 'Treated rate', value: percent(treated.rate), detail: `${formatCount(treated.outcomes)} outcomes` },
    { label: 'Holdout rate', value: percent(holdout.rate), detail: `${formatCount(holdout.outcomes)} outcomes` },
  ];
  if (readout.lift) {
    const [low, high] = readout.lift.ci95;
    stats.push({ label: 'Lift', value: percent(readout.lift.abs), detail: `95% interval ${percent(low)} to ${percent(high)}` });
  }
  return stats;
}

function ModelSection({ model }: { model: NonNullable<Readout['model']> }) {
  return (
    <section aria-label="Model" className="card">
      <h2>Model</h2>
      <p>
        Champion version {model.championVersion}: offline lift {model.offlineLift.toFixed(2)} at top {model.k}; model value {model.modelValue} vs rule value {model.ruleValue}
      </p>
    </section>
  );
}

function HoldSection({ fraud }: { fraud: NonNullable<Readout['fraud']> }) {
  return (
    <section aria-label="Hold" className="card">
      <h2>Hold</h2>
      <p>
        Loss per 1000 payments: treated {fraud.treated.lossPer1000}, holdout {fraud.holdout.lossPer1000}. Released {fraud.released}, kept {fraud.kept}, timed out {fraud.timedOut}.
      </p>
    </section>
  );
}

function FixSection({ fix }: { fix: NonNullable<Readout['timeToFix']> }) {
  return (
    <section aria-label="Fix" className="card">
      <h2>Fix</h2>
      <p>
        Median hours to fix: treated {fix.treated.medianHours ?? 'n/a'}, holdout {fix.holdout.medianHours ?? 'n/a'}. Closed by fix {fix.closedByFix}, by route {fix.closedByRoute}, by none {fix.closedByNone}; open {fix.open}.
      </p>
    </section>
  );
}

function ReadoutView({ readout }: { readout: Readout }) {
  const { treated, holdout } = readout.arms;
  return (
    <section aria-label="Readout" className="card">
      <h2>Readout {readout.window.from} to {readout.window.to}: {readout.status}</h2>
      <StatTiles label="Readout numbers" stats={buildReadoutStats(readout)} />
      <p className="muted">
        {readout.metric}: treated {percent(treated.rate)} of {treated.outcomes}, holdout {percent(holdout.rate)} of {holdout.outcomes}
      </p>
      {readout.lift && <p>Lift {percent(readout.lift.abs)} (95% CI {percent(readout.lift.ci95[0])} to {percent(readout.lift.ci95[1])})</p>}
      <ul aria-label="Kinds" className="plain-list">
        {readout.kinds.map((k) => <li key={k.kind}>{k.kind}: {k.executed} executed, {percent(k.successRate)} success</li>)}
      </ul>
      {readout.model && <ModelSection model={readout.model} />}
      {readout.fraud && <HoldSection fraud={readout.fraud} />}
      {readout.timeToFix && <FixSection fix={readout.timeToFix} />}
      {readout.warnings.map((w) => <p key={w} className="warning">{w}</p>)}
    </section>
  );
}

function RunList({ id }: { id: string }) {
  const api = useApi();
  const runs = useQuery({ queryKey: ['runs', id], queryFn: async () => readData(await api.GET('/programs/{id}/runs', { params: { path: { id }, query: { limit: 20 } } })) });
  return (
    <div className="table-scroll">
    <table>
      <caption>Runs</caption>
      <thead>
        <tr><th>Run</th><th>Mode</th><th>Status</th><th>Started</th></tr>
      </thead>
      <tbody>
        {runs.data?.items.map((r) => (
          <tr key={r.runId}>
            <th><Link to={`/runs/${r.runId}`}>{r.runId}</Link></th>
            <td>{r.mode}</td>
            <td><StatusPill status={r.status} /></td>
            <td>{r.startedAt}</td>
          </tr>
        ))}
        {runs.data?.items.length === 0 && <tr><td colSpan={4} className="empty">No runs yet.</td></tr>}
      </tbody>
    </table>
    </div>
  );
}

export function ResultsPage() {
  const { id = '' } = useParams();
  const api = useApi();
  const navigate = useNavigate();
  const readout = useQuery({ queryKey: ['readout', id], queryFn: async () => readData(await api.GET('/programs/{id}/readout', { params: { path: { id } } })) });
  const start = useMutation({
    mutationFn: async () => readData(await api.POST('/programs/{id}/runs', { params: { path: { id } }, body: {} })),
    onSuccess: (run) => navigate(`/runs/${run.runId}`),
  });
  return (
    <section>
      <h1>Stage 8: Results of {id}</h1>
      <div className="toolbar">
        <button onClick={() => start.mutate()}>Start a live run</button>
      </div>
      {start.isError && <p role="alert">{start.error.message}</p>}
      <RunList id={id} />
      {readout.isError && <p role="alert">{readout.error.message}</p>}
      {readout.isPending && <p className="loading">Loading the readout…</p>}
      {readout.data && <ReadoutView readout={readout.data} />}
    </section>
  );
}
