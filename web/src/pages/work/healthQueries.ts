import { useQuery } from '@tanstack/react-query';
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
