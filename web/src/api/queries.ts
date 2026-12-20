import { useQueries, useQuery } from '@tanstack/react-query';
import { parse } from 'yaml';
import type { GoalSpec } from '../lib/goal';
import { preferRealIds } from '../lib/testData';
import { unitQuery } from '../lib/unit';
import { useSession } from '../auth/session';
import { useApi } from './context';
import { readData } from './result';
import type { components } from './schema';

export type Program = components['schemas']['ProgramVersion'];
export type Run = components['schemas']['Run'];
export type RunSummary = components['schemas']['RunSummary'];
export type Readout = components['schemas']['Readout'];
export type DatasetSummary = components['schemas']['DatasetSummary'];
export type ExecutorConfig = components['schemas']['ExecutorConfig'];

export interface ProgramSpec extends GoalSpec {
  program?: string;
  dataset?: string;
  eligibility?: { exclude?: string[]; cooldown_days?: number };
  rank?: { model?: string };
  receipts?: { window_days?: number };
}

export function readSpec(specYaml?: string): ProgramSpec {
  try {
    const spec = parse(specYaml ?? '') as ProgramSpec | null;
    return spec && typeof spec === 'object' ? spec : {};
  } catch {
    return {};
  }
}

export function useSignedIn(): boolean {
  return useSession().idToken !== null;
}

export function useDatasets(unit?: string) {
  const api = useApi();
  return useQuery({ queryKey: ['datasets', unit ?? ''], queryFn: async () => readData(await api.GET('/datasets', { params: { query: unitQuery(unit) } })), enabled: useSignedIn() });
}

export function useDataset(id: string, pollMs?: number) {
  const api = useApi();
  return useQuery({
    queryKey: ['dataset', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}', { params: { path: { id } } })),
    refetchInterval: (q) => (pollMs && !['READY', 'FAILED'].includes(q.state.data?.status ?? '') ? pollMs : false),
  });
}

export function useProgramList(unit?: string) {
  const api = useApi();
  return useQuery({ queryKey: ['programs', unit ?? ''], queryFn: async () => readData(await api.GET('/programs', { params: { query: unitQuery(unit) } })), enabled: useSignedIn() });
}

export function useProgramIds(unit?: string): { loading: boolean; ids: string[] } {
  const list = useProgramList(unit);
  return { loading: list.isPending, ids: preferRealIds((list.data?.items ?? []).map((p) => p.id)) };
}

export function programQuery(api: ReturnType<typeof useApi>, id: string) {
  return { queryKey: ['program', id], queryFn: async () => readData(await api.GET('/programs/{id}', { params: { path: { id } } })) };
}

export function useProgram(id: string) {
  return useQuery(programQuery(useApi(), id));
}

export function usePrograms(ids: string[]) {
  const api = useApi();
  return useQueries({ queries: ids.map((id) => programQuery(api, id)) });
}

export function runsQuery(api: ReturnType<typeof useApi>, id: string) {
  return {
    queryKey: ['program-runs', id],
    queryFn: async () => readData(await api.GET('/programs/{id}/runs', { params: { path: { id }, query: { limit: 20 } } })),
  };
}

export function useProgramRuns(id: string) {
  return useQuery(runsQuery(useApi(), id));
}

export function runQuery(api: ReturnType<typeof useApi>, id: string, pollMs?: number) {
  return {
    queryKey: ['run', id],
    queryFn: async () => readData(await api.GET('/runs/{id}', { params: { path: { id } } })),
    enabled: id !== '',
    refetchInterval: (q: { state: { data?: Run } }) => (pollMs && (!q.state.data || q.state.data.status === 'running') ? pollMs : false),
  };
}

export function useRun(id: string, pollMs?: number) {
  return useQuery(runQuery(useApi(), id, pollMs));
}

export function useRuns(ids: string[]) {
  const api = useApi();
  return useQueries({ queries: ids.map((id) => runQuery(api, id)) });
}

export function useProgramActions(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['program-actions', id],
    queryFn: async () => readData(await api.GET('/programs/{id}/actions', { params: { path: { id } } })),
    enabled: id !== '',
  });
}

export function useApps() {
  const api = useApi();
  return useQuery({ queryKey: ['apps'], queryFn: async () => readData(await api.GET('/apps')), enabled: useSignedIn() });
}

export function useAlarms() {
  const api = useApi();
  return useQuery({ queryKey: ['alarms'], queryFn: async () => readData(await api.GET('/alarms')), enabled: useSignedIn(), refetchInterval: 60_000 });
}

export function latestRealRun(runs: RunSummary[]): RunSummary | undefined {
  return [...runs].filter(ranForReal).sort((a, b) => b.startedAt.localeCompare(a.startedAt))[0];
}

export function realRunWindow(runs: RunSummary[], today: string): { from: string; to: string } | null {
  const days = runs.filter(ranForReal).map((r) => r.startedAt.slice(0, 10)).sort();
  if (days.length === 0) return null;
  return { from: days[0], to: days[days.length - 1] > today ? days[days.length - 1] : today };
}

export function readoutQuery(api: ReturnType<typeof useApi>, id: string, window: { from: string; to: string } | null) {
  return {
    queryKey: ['readout', id, window?.from, window?.to],
    queryFn: async () => readData(await api.GET('/programs/{id}/readout', { params: { path: { id }, query: window ?? {} } })),
    enabled: window !== null,
  };
}

export function useReadout(id: string, window: { from: string; to: string } | null) {
  return useQuery(readoutQuery(useApi(), id, window));
}

export function today(): string {
  return new Date().toISOString().slice(0, 10);
}

export function sortRuns(runs: RunSummary[]): RunSummary[] {
  return [...runs].sort((a, b) => b.startedAt.localeCompare(a.startedAt));
}

export function isReplay(run: { mode: string }): boolean {
  return run.mode === 'replay';
}

export function ranForReal(run: { mode: string }): boolean {
  return run.mode === 'live' || isReplay(run);
}

export function programStatus(runs: RunSummary[]): 'live' | 'replay' | 'practice' | 'new' {
  if (runs.some((r) => r.mode === 'live')) return 'live';
  if (runs.some((r) => isReplay(r))) return 'replay';
  return runs.length > 0 ? 'practice' : 'new';
}
