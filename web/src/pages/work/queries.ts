import { useMutation, useQuery } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';

export type Pipeline = components['schemas']['Pipeline'];
export type StepCard = components['schemas']['StepCard'];
export type PinnedCount = components['schemas']['PinnedCount'];
export type Pin = components['schemas']['Pin'];
export type Lineage = components['schemas']['Lineage'];
export type SearchHit = components['schemas']['SearchHit'];
export type Capability = components['schemas']['Capability'];
export type Timeline = components['schemas']['DatasetTimeline'];

export function usePipeline(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ['pipeline', id],
    queryFn: async () => readData(await api.GET('/families/{id}/pipeline', { params: { path: { id } } })),
    enabled: enabled && id !== '',
  });
}

/** useTimeline reads the latest version's path from the upload to the brief, again every 30 s while CEAP works. */
export function useTimeline(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['timeline', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}/timeline', { params: { path: { id } } })),
    enabled: id !== '',
    refetchInterval: (q) => (q.state.data?.state === 'working' ? 30_000 : false),
  });
}

export function usePin(id: string | null) {
  const api = useApi();
  return useQuery({
    queryKey: ['pin', id],
    queryFn: async () => readData(await api.GET('/pins/{id}', { params: { path: { id: id ?? '' } } })),
    enabled: id !== null,
    staleTime: Infinity,
  });
}

export function useRerun(id: string) {
  const api = useApi();
  return useMutation({ mutationFn: async () => readData(await api.POST('/pins/{id}/rerun', { params: { path: { id } } })) });
}

export function useCapabilities() {
  const api = useApi();
  return useQuery({ queryKey: ['capabilities'], queryFn: async () => readData(await api.GET('/about/capabilities')), staleTime: Infinity });
}

export function useSearch(q: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['search', q],
    queryFn: async () => readData(await api.GET('/search', { params: { query: { q } } })),
    enabled: q.trim() !== '',
    placeholderData: (previous) => previous,
  });
}

export const STATE_WORDS: Record<string, string> = {
  done: 'Done',
  attention: 'Needs attention',
  not_run: 'Not run',
  failed: 'Failed',
  blocked: 'Blocked',
  routed: 'An app learns it',
};

export function needsPerson(card: StepCard): boolean {
  return card.state === 'attention' || card.state === 'failed' || card.state === 'blocked';
}

export type Flows = components['schemas']['Flows'];
export type Flow = components['schemas']['Flow'];
export type FlowStep = components['schemas']['FlowStep'];

export const FLOW_POLL_MS = 15_000;

export function useFlows(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ['flows', id],
    queryFn: async () => readData(await api.GET('/families/{id}/flows', { params: { path: { id } } })),
    enabled: enabled && id !== '',
    refetchInterval: (q) => (q.state.data?.flows.some((f) => f.running) ? FLOW_POLL_MS : false),
  });
}
