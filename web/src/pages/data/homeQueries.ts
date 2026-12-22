import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData, withLists } from '../../api/result';
import type { components } from '../../api/schema';
import { isLearning } from './brainWords';

export type DataHome = components['schemas']['DataHome'];
export type SuggestedAction = components['schemas']['SuggestedAction'];
export type QualityIssue = components['schemas']['QualityIssue'];
export type DatasetProducts = components['schemas']['DatasetProducts'];
export type ProductRow = components['schemas']['ProductRow'];
export type DatasetCustomers = components['schemas']['DatasetCustomers'];
export type StatusColumns = components['schemas']['StatusColumns'];
export type StartAction = components['schemas']['StartAction'];
export type DataBrain = components['schemas']['DataBrain'];
export type LearnedModel = components['schemas']['LearnedModel'];
export type Driver = components['schemas']['Driver'];

export const BRAIN_POLL_MS = 1500;

export interface ProductQuery {
  sort: string;
  filter: string;
  q: string;
  offset: number;
  limit: number;
}

export const FIRST_PAGE: ProductQuery = { sort: 'units', filter: 'all', q: '', offset: 0, limit: 25 };

export function useDataHome(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['data-home', id], queryFn: async () => readData(await api.GET('/datasets/{id}/home', { params: { path: { id } } })) });
}

export function useProducts(id: string, query: ProductQuery = FIRST_PAGE, enabled = true) {
  const api = useApi();
  const params = { path: { id }, query: { ...query, q: query.q || undefined } };
  return useQuery({
    queryKey: ['data-products', id, query],
    enabled,
    queryFn: async () => readData(await api.GET('/datasets/{id}/products', { params })),
    placeholderData: (previous) => previous,
  });
}

export function useCustomers(id: string, enabled = true) {
  const api = useApi();
  return useQuery({ queryKey: ['data-customers', id], enabled, queryFn: async () => readData(await api.GET('/datasets/{id}/customers', { params: { path: { id } } })) });
}

export function useNav(id: string, enabled = true) {
  const api = useApi();
  return useQuery({ queryKey: ['data-nav', id], enabled, queryFn: async () => readData(await api.GET('/families/{id}/nav', { params: { path: { id } } })) });
}

export function useActions(id: string, enabled = true) {
  const api = useApi();
  return useQuery({ queryKey: ['data-actions', id], enabled, queryFn: async () => withLists(readData(await api.GET('/datasets/{id}/actions', { params: { path: { id } } })), ['actions']) });
}

export function useStatusColumns(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['data-status', id], queryFn: async () => readData(await api.GET('/datasets/{id}/status', { params: { path: { id } } })) });
}

export function useBrain(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ['data-brain', id],
    enabled,
    queryFn: async () => readData(await api.GET('/datasets/{id}/brain', { params: { path: { id } } })),
    refetchInterval: (query) => (isLearning(query.state.data) ? BRAIN_POLL_MS : false),
    retry: false,
  });
}

export function useLearnAgain(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async () => readData(await api.POST('/datasets/{id}/brain/learn', { params: { path: { id } } })),
    onSuccess: (brain) => client.setQueryData(['data-brain', id], brain),
  });
}

function useRefreshHome(id: string): () => Promise<void> {
  const client = useQueryClient();
  return async () => {
    await Promise.all(['data-home', 'data-actions', 'data-products', 'data-status'].map((key) => client.invalidateQueries({ queryKey: [key, id] })));
  };
}

export function useStartAction(id: string) {
  const api = useApi();
  const refresh = useRefreshHome(id);
  return useMutation({
    mutationFn: async ({ actionId, body }: { actionId: string; body: StartAction }) =>
      readData(await api.POST('/datasets/{id}/actions/{actionId}/start', { params: { path: { id, actionId } }, body })),
    onSuccess: refresh,
  });
}

export function useSetStatusColumns(id: string) {
  const api = useApi();
  const refresh = useRefreshHome(id);
  return useMutation({
    mutationFn: async (enabled: boolean) => readData(await api.PUT('/datasets/{id}/status', { params: { path: { id } }, body: { enabled } })),
    onSuccess: refresh,
  });
}

export type Understood = components['schemas']['Understood'];

export function useUnderstood(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['understood', id],
    queryFn: async () => readData(await api.GET('/families/{id}/understood', { params: { path: { id } } })),
    enabled: id !== '',
  });
}
