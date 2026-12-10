import { useMutation, useQuery } from '@tanstack/react-query';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';

type Readout = components['schemas']['Readout'];

const percent = (n: number) => `${(n * 100).toFixed(1)}%`;

function ModelSection({ model }: { model: NonNullable<Readout['model']> }) {
  return (
    <section aria-label="Model">
      <h2>Model</h2>
      <p>
        Champion version {model.championVersion}: offline lift {model.offlineLift.toFixed(2)} at top {model.k}; model value {model.modelValue} vs rule value {model.ruleValue}
      </p>
    </section>
  );
}

function HoldSection({ fraud }: { fraud: NonNullable<Readout['fraud']> }) {
  return (
    <section aria-label="Hold">
      <h2>Hold</h2>
      <p>
        Loss per 1000 payments: treated {fraud.treated.lossPer1000}, holdout {fraud.holdout.lossPer1000}. Released {fraud.released}, kept {fraud.kept}, timed out {fraud.timedOut}.
      </p>
    </section>
  );
}

function FixSection({ fix }: { fix: NonNullable<Readout['timeToFix']> }) {
  return (
    <section aria-label="Fix">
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
    <section aria-label="Readout">
      <h2>Readout {readout.window.from} to {readout.window.to}: {readout.status}</h2>
      <p>
        {readout.metric}: treated {percent(treated.rate)} of {treated.outcomes}, holdout {percent(holdout.rate)} of {holdout.outcomes}
      </p>
      {readout.lift && <p>Lift {percent(readout.lift.abs)} (95% CI {percent(readout.lift.ci95[0])} to {percent(readout.lift.ci95[1])})</p>}
      <ul aria-label="Kinds">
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
    <ul aria-label="Runs">
      {runs.data?.items.map((r) => (
        <li key={r.runId}>
          <Link to={`/runs/${r.runId}`}>{r.runId}</Link> {r.mode} {r.status} {r.startedAt}
        </li>
      ))}
    </ul>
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
      <button onClick={() => start.mutate()}>Start a live run</button>
      {start.isError && <p role="alert">{start.error.message}</p>}
      <RunList id={id} />
      {readout.isError && <p role="alert">{readout.error.message}</p>}
      {readout.data && <ReadoutView readout={readout.data} />}
    </section>
  );
}
