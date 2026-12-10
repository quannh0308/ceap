import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../api/context';
import { readData } from '../api/result';

type Tool = 'start_run' | 'approve_run';

function TokenList() {
  const api = useApi();
  const client = useQueryClient();
  const list = useQuery({ queryKey: ['tokens'], queryFn: async () => readData(await api.GET('/tokens')) });
  const revoke = useMutation({
    mutationFn: async (id: string) => api.DELETE('/tokens/{id}', { params: { path: { id } } }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['tokens'] }),
  });
  return (
    <ul aria-label="Tokens">
      {list.data?.items.map((t) => (
        <li key={t.id}>
          {t.label || t.id} for {t.programId}: {t.tools.join(', ')}, {t.usesLeft} uses left, expires {t.expiresAt}
          {t.revoked ? ' (revoked)' : <button onClick={() => revoke.mutate(t.id)}>Revoke {t.label || t.id}</button>}
        </li>
      ))}
    </ul>
  );
}

export function TokensPage() {
  const api = useApi();
  const client = useQueryClient();
  const [programId, setProgramId] = useState('');
  const [tools, setTools] = useState<Tool[]>(['approve_run']);
  const [uses, setUses] = useState(1);
  const [hours, setHours] = useState(24);
  const [label, setLabel] = useState('');
  const issue = useMutation({
    mutationFn: async () => readData(await api.POST('/tokens', { body: { programId, tools, uses, expiresInHours: hours, label } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['tokens'] }),
  });
  const toggle = (tool: Tool, on: boolean) => setTools(on ? [...tools.filter((t) => t !== tool), tool] : tools.filter((t) => t !== tool));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    issue.mutate();
  };
  return (
    <section>
      <h1>Agent tokens</h1>
      <form onSubmit={submit}>
        <label>Program <input value={programId} onChange={(e) => setProgramId(e.target.value)} required /></label>
        {(['start_run', 'approve_run'] as Tool[]).map((tool) => (
          <label key={tool}><input type="checkbox" checked={tools.includes(tool)} onChange={(e) => toggle(tool, e.target.checked)} /> {tool}</label>
        ))}
        <label>Uses <input type="number" min={1} max={10} value={uses} onChange={(e) => setUses(Number(e.target.value))} /></label>
        <label>Expires in hours <input type="number" min={1} max={72} value={hours} onChange={(e) => setHours(Number(e.target.value))} /></label>
        <label>Label <input value={label} onChange={(e) => setLabel(e.target.value)} /></label>
        <button type="submit">Create token</button>
      </form>
      {issue.isError && <p role="alert">{issue.error.message}</p>}
      {issue.data && (
        <p role="status">
          Copy this secret now; it is shown only once: <code>{issue.data.secret}</code>
        </p>
      )}
      <TokenList />
    </section>
  );
}
