import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';

export type DataBrief = components['schemas']['DataBrief'];
export type Claim = components['schemas']['Claim'];
export type DataProposals = components['schemas']['DataProposals'];
export type GoalProposal = components['schemas']['GoalProposal'];
export type GoalDecisionInput = components['schemas']['GoalDecisionInput'];

export const BRIEF_POLL_MS = 2000;
export const ASKING_POLL_MS = 5000;

function isReading(state?: string): boolean {
  return state === 'reading';
}

export function useBrief(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ['data-brief', id],
    enabled,
    queryFn: async () => readData(await api.GET('/datasets/{id}/brief', { params: { path: { id } } })),
    refetchInterval: (query) => (isReading(query.state.data?.state) ? BRIEF_POLL_MS : false),
  });
}

export function useSaveBrief(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (text: string) => readData(await api.PUT('/datasets/{id}/brief', { params: { path: { id } }, body: { text } })),
    onSuccess: (brief) => {
      client.setQueryData(['data-brief', id], brief);
      void client.invalidateQueries({ queryKey: ['data-proposals', id] });
    },
  });
}

export function useProposals(id: string, enabled = true) {
  const api = useApi();
  const brief = useBrief(id, enabled).data;
  return useQuery({
    queryKey: ['data-proposals', id, brief?.version ?? 0, brief?.state ?? 'none'],
    enabled,
    queryFn: async () => readData(await api.GET('/datasets/{id}/proposals', { params: { path: { id } } })),
    refetchInterval: (query) => (query.state.data?.businessAsking ? ASKING_POLL_MS : false),
  });
}

export function useDecide(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ goal, body }: { goal: string; body: GoalDecisionInput }) =>
      readData(await api.POST('/datasets/{id}/proposals/{goal}/decision', { params: { path: { id, goal } }, body })),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['data-proposals', id] });
      void client.invalidateQueries({ queryKey: ['data-actions', id] });
    },
  });
}
