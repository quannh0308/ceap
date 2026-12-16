import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';

export type ModelRow = components['schemas']['ModelRow'];
export type Memo = components['schemas']['Memo'];
export type MemoSummary = components['schemas']['MemoSummary'];
export type MemoSource = components['schemas']['MemoSource'];
export type MemoNumber = components['schemas']['MemoNumber'];
export type MemoChart = components['schemas']['MemoChart'];
export type Report = components['schemas']['Report'];
export type ReportBlock = components['schemas']['ReportBlock'];
export type AuditEntry = components['schemas']['AuditEntry'];

export function useModels() {
  const api = useApi();
  return useQuery({ queryKey: ['models'], queryFn: async () => readData(await api.GET('/models')), staleTime: 60_000 });
}

export function useMemos() {
  const api = useApi();
  return useQuery({ queryKey: ['memos'], queryFn: async () => readData(await api.GET('/memos')) });
}

export function useMemo(id: string, version?: number) {
  const api = useApi();
  return useQuery({
    queryKey: ['memo', id, version ?? 0],
    queryFn: async () => readData(await api.GET('/memos/{id}', { params: { path: { id }, query: version ? { version } : {} } })),
  });
}

export function useCreateMemo() {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (source: MemoSource) => readData(await api.POST('/memos', { body: { source } })),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['memos'] }),
  });
}

export function useUpdateMemo(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: components['schemas']['MemoUpdate']) => readData(await api.PUT('/memos/{id}', { params: { path: { id } }, body })),
    onSuccess: (m) => {
      client.setQueryData(['memo', id, 0], m);
      void client.invalidateQueries({ queryKey: ['memos'] });
      void client.invalidateQueries({ queryKey: ['audit'] });
    },
  });
}

export function useReports() {
  const api = useApi();
  return useQuery({ queryKey: ['reports'], queryFn: async () => readData(await api.GET('/reports')) });
}

export function useReport(id: string) {
  const api = useApi();
  return useQuery({ queryKey: ['report', id], queryFn: async () => readData(await api.GET('/reports/{id}', { params: { path: { id } } })) });
}

export type ReportInput = components['schemas']['ReportInput'];

export function useSaveReport(id?: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: ReportInput & { id?: string }) => {
      const target = body.id ?? id;
      const input = { title: body.title, blocks: body.blocks, export: body.export };
      return readData(target ? await api.PUT('/reports/{id}', { params: { path: { id: target } }, body: input }) : await api.POST('/reports', { body: input }));
    },
    onSuccess: (r) => {
      client.setQueryData(['report', r.id], r);
      void client.invalidateQueries({ queryKey: ['reports'] });
      void client.invalidateQueries({ queryKey: ['audit'] });
    },
  });
}

export function useDeleteReport() {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => {
      const { error, response } = await api.DELETE('/reports/{id}', { params: { path: { id } } });
      if (error || !response.ok) throw new Error(`Could not delete the report (${response.status})`);
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['reports'] });
      void client.invalidateQueries({ queryKey: ['audit'] });
    },
  });
}

export function useAudit() {
  const api = useApi();
  return useQuery({ queryKey: ['audit'], queryFn: async () => readData(await api.GET('/audit', { params: { query: { limit: 100 } } })) });
}

export const MEMO_STATE_WORDS: Record<string, string> = { draft: 'Draft', shared: 'Waiting for a decision', decided: 'Decided' };

export const HEALTH_WORDS: Record<string, string> = { healthy: 'Healthy', watch: 'Watch', attention: 'Attention', not_monitored: 'Not monitored yet' };

const TAG = /\{pin:([0-9a-f]{64})\}/g;

export interface TextPart {
  text?: string;
  number?: MemoNumber;
}

export function splitPlaceholders(text: string, numbers: MemoNumber[]): TextPart[] {
  const byPin = new Map(numbers.map((n) => [n.pin, n]));
  const out: TextPart[] = [];
  let last = 0;
  for (const m of text.matchAll(TAG)) {
    if (m.index > last) out.push({ text: text.slice(last, m.index) });
    const n = byPin.get(m[1]);
    out.push(n ? { number: n } : { text: '?' });
    last = m.index + m[0].length;
  }
  if (last < text.length) out.push({ text: text.slice(last) });
  return out;
}

export function fillPlaceholders(text: string, numbers: MemoNumber[]): string {
  return splitPlaceholders(text, numbers).map((p) => p.number?.text ?? p.text ?? '').join('');
}
