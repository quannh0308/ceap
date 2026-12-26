import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import { unitsOf, type BlockName } from './recipeWords';

const POLL_MS = 15_000;

export function useRecipes(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: ['recipes', id],
    enabled,
    queryFn: async () => readData(await api.GET('/families/{id}/recipes', { params: { path: { id } } })),
  });
}

/** useRecipeUnits is how a recipe's picks read, by the one noun the server gives them in the recipe list. */
export function useRecipeUnits(id: string, rid: string, kind?: string): string {
  const noun = useRecipes(id).data?.recipes.find((r) => r.recipeId === rid)?.unit;
  return unitsOf(kind, noun);
}

export function useRecipe(id: string, rid: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['recipe', id, rid],
    queryFn: async () => readData(await api.GET('/families/{id}/recipes/{rid}', { params: { path: { id, rid } } })),
    refetchInterval: POLL_MS,
  });
}

export function useRecipeLists(id: string, rid: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['recipe-lists', id, rid],
    queryFn: async () => readData(await api.GET('/families/{id}/recipes/{rid}/lists', { params: { path: { id, rid } } })),
  });
}

export function useRecipeList(id: string, rid: string, date: string, enabled: boolean) {
  const api = useApi();
  return useQuery({
    queryKey: ['recipe-list', id, rid, date],
    enabled,
    queryFn: async () => readData(await api.GET('/families/{id}/recipes/{rid}/lists/{date}', { params: { path: { id, rid, date } } })),
  });
}

export function useBlockOutput(id: string, rid: string, runId: string | undefined, block: BlockName, enabled: boolean) {
  const api = useApi();
  return useQuery({
    queryKey: ['recipe-block-output', id, rid, runId, block],
    queryFn: async () => readData(await api.GET('/families/{id}/recipes/{rid}/runs/{runId}/blocks/{block}', { params: { path: { id, rid, runId: runId ?? '', block } } })),
    enabled: enabled && !!runId,
    staleTime: Infinity,
  });
}

function useRefresh(id: string, rid: string) {
  const client = useQueryClient();
  return () => Promise.all([client.invalidateQueries({ queryKey: ['recipe', id, rid] }), client.invalidateQueries({ queryKey: ['recipes', id] }), client.invalidateQueries({ queryKey: ['flows', id] })]);
}

export interface PointerTo {
  recipeVersion?: number;
  modelVersion?: number;
}

export function useAccept(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async (body: { recipeVersion?: number; runId?: string }) => readData(await api.POST('/families/{id}/recipes/{rid}/accept', { params: { path: { id, rid } }, body })),
    onSuccess: refresh,
  });
}

export function useRollback(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async (body: PointerTo) => readData(await api.POST('/families/{id}/recipes/{rid}/rollback', { params: { path: { id, rid } }, body })),
    onSuccess: refresh,
  });
}

export function useApprove(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async (runId: string) => readData(await api.POST('/families/{id}/recipes/{rid}/runs/{runId}/approve', { params: { path: { id, rid, runId } } })),
    onSuccess: refresh,
  });
}

export interface RunRequest {
  flow: 'train' | 'score';
  mode?: 'run' | 'practice' | 'single';
  block?: string;
  recipeVersion?: number;
}

export function useStartRecipeRun(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async (body: RunRequest) => readData(await api.POST('/families/{id}/recipes/{rid}/runs', { params: { path: { id, rid } }, body })),
    onSuccess: refresh,
  });
}

export function useStartExperiment(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async (recipeVersion: number) => readData(await api.POST('/families/{id}/recipes/{rid}/experiments', { params: { path: { id, rid } }, body: { recipeVersion } })),
    onSuccess: refresh,
  });
}

export interface BlockChange {
  block: BlockName;
  source?: 'default' | 'prompt' | 'code';
  settings?: Record<string, unknown>;
  acceptAfter?: boolean;
}

/** useProposeBlock makes a new recipe version with one block changed; a roll back to an accepted block is accepted at once. */
export function useProposeBlock(id: string, rid: string) {
  const api = useApi();
  const refresh = useRefresh(id, rid);
  return useMutation({
    mutationFn: async ({ block, source, settings, acceptAfter }: BlockChange) => {
      const saved = readData(await api.POST('/families/{id}/recipes/{rid}/blocks/{block}', { params: { path: { id, rid, block } }, body: { source, settings } }));
      if (saved.saved && acceptAfter && saved.version) {
        readData(await api.POST('/families/{id}/recipes/{rid}/accept', { params: { path: { id, rid } }, body: { recipeVersion: saved.version } }));
      }
      return saved;
    },
    onSuccess: refresh,
  });
}

export function useCreateRecipe(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (prompt: string) => readData(await api.POST('/families/{id}/recipes', { params: { path: { id } }, body: { prompt } })),
    onSuccess: (saved) => { if (saved.saved) void client.invalidateQueries({ queryKey: ['recipes', id] }); },
  });
}

/** useHideRecipe hides a recipe from the list, or shows it again; nothing of the recipe is deleted. */
export function useHideRecipe(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ rid, hidden }: { rid: string; hidden: boolean }) =>
      readData(await api.POST('/families/{id}/recipes/{rid}/hide', { params: { path: { id, rid } }, body: { hidden } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['recipes', id] }),
  });
}

/** FIND_ONLY are the purposes whose recipe runs a finder on each new data version and trains nothing. */
export const FIND_ONLY = ['anomaly', 'changes'];

/** useApproveProposal approves a recipe CEAP proposed: it makes the proposed version live and starts its first train
 * run, except for a recipe that only finds, which runs on the next data version. */
export function useApproveProposal(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ rid, purpose }: { rid: string; purpose: string }) => {
      readData(await api.POST('/families/{id}/recipes/{rid}/accept', { params: { path: { id, rid } }, body: { recipeVersion: 1 } }));
      if (FIND_ONLY.includes(purpose)) return { trained: false };
      readData(await api.POST('/families/{id}/recipes/{rid}/runs', { params: { path: { id, rid } }, body: { flow: 'train' } }));
      return { trained: true };
    },
    onSuccess: () => client.invalidateQueries({ queryKey: ['recipes', id] }),
  });
}
