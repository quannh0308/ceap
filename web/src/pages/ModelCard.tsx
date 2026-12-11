import { useMutation, useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { realRunWindow, today, useProgramRuns, useReadout } from '../api/queries';
import { describeError, readData } from '../api/result';
import type { components } from '../api/schema';
import { percent } from '../lib/format';
import { readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { RelativeTime } from '../ui/Text';

type Model = components['schemas']['Model'];

const PURPOSE: Record<string, string> = {
  answered: 'Picks the records most likely to answer first, so the daily budget goes where it pays off.',
};

export function describeModel(model: Model | null, metric: string): string[] {
  const purpose = PURPOSE[metric] ?? 'Ranks the records so the daily budget goes to the ones most likely to pay off.';
  const lift = model?.champion?.metrics.lift;
  if (lift === undefined) return [purpose, 'It is not in use yet: the simple rule decides until a model beats it.'];
  const better = lift >= 0 ? `Finds ${percent(lift)} more successes than the simple rule at the same budget.` : 'It does not beat the simple rule yet.';
  return [purpose, better];
}

function useModel(name: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['model', name],
    queryFn: async () => {
      const result = await api.GET('/models/{name}', { params: { path: { name } } });
      return result.response.status === 404 ? null : readData(result);
    },
  });
}

function useHasOutcomes(programId: string): boolean | undefined {
  const runs = useProgramRuns(programId);
  const window = runs.data ? realRunWindow(runs.data.items, today()) : null;
  const readout = useReadout(programId, window);
  if (runs.data && window === null) return false;
  if (!readout.data) return undefined;
  return readout.data.arms.treated.outcomes + readout.data.arms.holdout.outcomes > 0;
}

function TrainAction({ name, programId }: { name: string; programId: string }) {
  const api = useApi();
  const snack = useSnackbar();
  const hasOutcomes = useHasOutcomes(programId);
  const train = useMutation({
    mutationFn: async () => {
      const result = await api.POST('/models/{name}/train', { params: { path: { name } } });
      if (result.data === undefined) throw new Error(describeError(result));
      return result.data;
    },
    onSuccess: () => snack('Training started. A new version is used only if it beats the current one.'),
  });
  if (hasOutcomes === undefined) return null;
  if (!hasOutcomes) return <p className="muted">Train now appears once this program has outcomes to learn from.</p>;
  return (
    <>
      <Button variant="tonal" onClick={() => train.mutate()} disabled={train.isPending}>Train now</Button>
      {train.isError && <ErrorState error={train.error} />}
    </>
  );
}

export function ModelCard({ name, programId, metric }: { name: string; programId: string; metric: string }) {
  const model = useModel(name);
  if (model.isPending) return <Card title={readableName(name)}><Skeleton lines={2} /></Card>;
  if (model.isError) return <Card title={readableName(name)}><ErrorState error={model.error} onRetry={() => void model.refetch()} /></Card>;
  const champion = model.data?.champion;
  return (
    <Card title={readableName(name)} label={name}>
      {describeModel(model.data, metric).map((line) => <p key={line}>{line}</p>)}
      <p className="muted">
        Used by {readableName(programId)}.{' '}
        {champion ? <>Version {champion.version} in use, trained <RelativeTime iso={champion.trainedAt} />.</> : 'Not trained yet.'}
      </p>
      <TrainAction name={name} programId={programId} />
    </Card>
  );
}

