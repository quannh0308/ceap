import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';

export type ModelHealth = components['schemas']['ModelHealth'];
export type HealthFeature = components['schemas']['HealthFeature'];
export type ShadowPoint = components['schemas']['ShadowPoint'];

export const PSI_WATCH = 0.1;
export const PSI_DRIFTED = 0.2;

export function useModelHealth(name: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['model-health', name],
    queryFn: async () => readData(await api.GET('/models/{name}/health', { params: { path: { name } } })),
    enabled: name !== '',
  });
}

export const DRIFT_WORDS: Record<string, string> = { stable: 'Stable', watch: 'Watch', drifted: 'Drifted' };

export function scaleOf(features: HealthFeature[]): number {
  const top = Math.max(PSI_DRIFTED * 1.5, ...features.map((f) => Math.max(f.psi, f.nullPsi)));
  return Math.ceil(Math.round(top * 1000) / 100) / 10;
}

export function share(v: number): string {
  return `${(100 * v).toFixed(1)}%`;
}

export type ModelGaps = components['schemas']['ModelGaps'];
export type ModelRemedy = components['schemas']['ModelRemedy'];
export type RemedyRung = components['schemas']['RemedyRung'];

export function useModelGaps(name: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['model-gaps', name],
    queryFn: async () => readData(await api.GET('/models/{name}/gaps', { params: { path: { name } } })),
    enabled: name !== '',
  });
}

export function useModelRemedy(name: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['model-remedy', name],
    queryFn: async () => readData(await api.GET('/models/{name}/remedy', { params: { path: { name } } })),
    enabled: name !== '',
  });
}

export function useRemedyActions(name: string) {
  const api = useApi();
  const client = useQueryClient();
  const done = (data: ModelRemedy) => {
    client.setQueryData(['model-remedy', name], data);
    void client.invalidateQueries({ queryKey: ['model-health', name] });
    void client.invalidateQueries({ queryKey: ['models'] });
  };
  const path = { name };
  return {
    mode: useMutation({ mutationFn: async (mode: string) => readData(await api.PUT('/models/{name}/remedy', { params: { path }, body: { mode } })), onSuccess: done }),
    run: useMutation({ mutationFn: async (rung: number) => readData(await api.POST('/models/{name}/remedy/{rung}/run', { params: { path: { name, rung } } })), onSuccess: done }),
    rollBack: useMutation({ mutationFn: async () => readData(await api.POST('/models/{name}/rollback', { params: { path } })), onSuccess: done }),
  };
}
