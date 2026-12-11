import { useMutation, useQueries, useQuery } from '@tanstack/react-query';
import { parse } from 'yaml';
import { useApi } from '../api/context';
import { describeError, readData } from '../api/result';
import type { components } from '../api/schema';
import { formatPercent } from '../lib/format';
import { preferRealIds } from '../lib/testData';

type ModelVersion = components['schemas']['ModelVersion'];

export interface ModelRef {
  program: string;
  model: string;
}

export function readModelName(specYaml: string): string | null {
  const spec = parse(specYaml) as { rank?: { model?: unknown } } | null;
  return typeof spec?.rank?.model === 'string' ? spec.rank.model : null;
}

function useModelRefs(): { loading: boolean; refs: ModelRef[] } {
  const api = useApi();
  const list = useQuery({ queryKey: ['programs'], queryFn: async () => readData(await api.GET('/programs')) });
  const ids = preferRealIds((list.data?.items ?? []).map((p) => p.id));
  const programs = useQueries({
    queries: ids.map((id) => ({ queryKey: ['program', id], queryFn: async () => readData(await api.GET('/programs/{id}', { params: { path: { id } } })) })),
  });
  const refs = programs.flatMap((q) => {
    const model = q.data ? readModelName(q.data.specYaml) : null;
    return q.data && model ? [{ program: q.data.id, model }] : [];
  });
  return { loading: list.isPending || programs.some((q) => q.isPending), refs };
}

function describeVersion(v?: ModelVersion): string {
  if (!v) return 'none';
  return `version ${v.version} (${v.status}), lift ${formatPercent(v.metrics.lift)}, AUC ${v.metrics.auc.toFixed(2)}, trained ${v.trainedAt}`;
}

function ModelState({ name }: { name: string }) {
  const api = useApi();
  const model = useQuery({
    queryKey: ['model', name],
    queryFn: async () => {
      const result = await api.GET('/models/{name}', { params: { path: { name } } });
      if (result.response.status === 404) return null;
      return readData(result);
    },
  });
  if (model.isPending) return <p className="loading">Loading the model…</p>;
  if (model.isError) return <p role="alert">{model.error.message}</p>;
  if (!model.data) return <p>Not trained yet.</p>;
  return (
    <dl className="plain-list">
      <div><dt>Champion</dt><dd>{describeVersion(model.data.champion)}</dd></div>
      <div><dt>Latest</dt><dd>{describeVersion(model.data.versions[0])}</dd></div>
    </dl>
  );
}

function TrainButton({ name }: { name: string }) {
  const api = useApi();
  const train = useMutation({
    mutationFn: async () => {
      const result = await api.POST('/models/{name}/train', { params: { path: { name } } });
      if (result.data === undefined) throw new Error(describeError(result));
      return result.data;
    },
  });
  return (
    <>
      <button onClick={() => train.mutate()} disabled={train.isPending}>Train now</button>
      {train.isError && <p role="alert">{train.error.message}</p>}
      {train.data && <p role="status">Training started: {train.data.executionId}</p>}
    </>
  );
}

export function ModelsPage() {
  const { loading, refs } = useModelRefs();
  return (
    <section>
      <h1>Models</h1>
      <p className="help">
        A program with a rank section trains a model that orders its gaps, so the daily budget goes to the gaps most
        likely to pay off. Training runs on a schedule; a new version becomes the champion only when it beats the
        current one. Press Train now to start a run outside the schedule.
      </p>
      {loading && <p className="loading">Loading programs…</p>}
      {!loading && refs.length === 0 && <p className="empty">No program ranks its gaps with a model.</p>}
      {refs.map((r) => (
        <section key={r.model} aria-label={r.model} className="card">
          <h2>{r.model}</h2>
          <p className="muted">Used by {r.program}</p>
          <ModelState name={r.model} />
          <TrainButton name={r.model} />
        </section>
      ))}
    </section>
  );
}
