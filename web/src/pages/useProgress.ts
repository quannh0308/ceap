import { useQueries, useQuery } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { computeProgress, findNextStep, type NextStep, type StageProgress } from '../lib/progress';

export interface Progress {
  loading: boolean;
  stages: StageProgress[];
  next: NextStep | null;
}

export function useProgress(healthy: boolean): Progress {
  const api = useApi();
  const datasets = useQuery({ queryKey: ['datasets'], queryFn: async () => readData(await api.GET('/datasets')) });
  const programs = useQuery({ queryKey: ['programs'], queryFn: async () => readData(await api.GET('/programs')) });
  const datasetIds = (datasets.data?.items ?? []).map((d) => d.id);
  const programIds = (programs.data?.items ?? []).map((p) => p.id);
  const details = useQueries({
    queries: datasetIds.map((id) => ({ queryKey: ['dataset', id], queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })) })),
  });
  const runs = useQueries({
    queries: programIds.map((id) => ({ queryKey: ['program-runs', id], queryFn: async () => readData(await api.GET('/programs/{id}/runs', { params: { path: { id } } })) })),
  });
  const confirmedDatasetIds = details.flatMap((q) => (q.data?.schema?.status === 'CONFIRMED' ? [q.data.id] : []));
  const input = { healthy, datasetIds, confirmedDatasetIds, programIds, runs: runs.flatMap((q) => q.data?.items ?? []) };
  const stages = computeProgress(input);
  const loading = datasets.isPending || programs.isPending || [...details, ...runs].some((q) => q.isPending);
  const unconfirmed = datasetIds.filter((id) => !confirmedDatasetIds.includes(id));
  return { loading, stages, next: findNextStep(stages, unconfirmed.at(-1) ?? datasetIds.at(-1), programIds[0]) };
}
