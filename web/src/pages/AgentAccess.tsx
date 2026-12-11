import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../api/context';
import { useProgramIds } from '../api/queries';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { count } from '../lib/format';
import { label, readableName } from '../lib/words';
import { Button } from '../ui/Button';
import { DataTable, type Column } from '../ui/DataTable';
import { Banner, Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { RelativeTime } from '../ui/Text';

type Token = components['schemas']['Token'];
type Tool = 'start_run' | 'approve_run';

const TOOLS: Tool[] = ['start_run', 'approve_run'];

function TokenTable() {
  const api = useApi();
  const client = useQueryClient();
  const list = useQuery({ queryKey: ['tokens'], queryFn: async () => readData(await api.GET('/tokens')) });
  const revoke = useMutation({
    mutationFn: async (id: string) => api.DELETE('/tokens/{id}', { params: { path: { id } } }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['tokens'] }),
  });
  if (list.isPending) return <Skeleton lines={2} />;
  if (list.isError) return <ErrorState error={list.error} onRetry={() => void list.refetch()} />;
  const columns: Column<Token>[] = [
    { key: 'label', header: 'Name', render: (t) => t.label || 'No name' },
    { key: 'program', header: 'Program', render: (t) => readableName(t.programId) },
    { key: 'tools', header: 'Allows', render: (t) => t.tools.map(label).join(', ') },
    { key: 'uses', header: 'Uses left', numeric: true, render: (t) => count(t.usesLeft) },
    { key: 'expires', header: 'Expires', render: (t) => (t.revoked ? 'Revoked' : <RelativeTime iso={t.expiresAt} />) },
    { key: 'revoke', header: 'Action', render: (t) => (t.revoked ? null : <Button variant="text" onClick={() => revoke.mutate(t.id)}>Revoke {t.label || 'token'}</Button>) },
  ];
  return <DataTable caption="Agent tokens" columns={columns} rows={list.data.items} rowKey={(t) => t.id} empty="No agent token yet." />;
}

function toggle(tools: Tool[], tool: Tool, on: boolean): Tool[] {
  return on ? [...tools.filter((t) => t !== tool), tool] : tools.filter((t) => t !== tool);
}

function TokenForm() {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  const { ids } = useProgramIds();
  const [programId, setProgramId] = useState('');
  const [tools, setTools] = useState<Tool[]>(['approve_run']);
  const [uses, setUses] = useState(1);
  const [hours, setHours] = useState(24);
  const [name, setName] = useState('');
  const issue = useMutation({
    mutationFn: async () => readData(await api.POST('/tokens', { body: { programId: programId || ids[0], tools, uses, expiresInHours: hours, label: name } })),
    onSuccess: () => { snack('Token created. Copy it now.'); void client.invalidateQueries({ queryKey: ['tokens'] }); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); issue.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Create an agent token">
      <label className="field">Program
        <select value={programId || ids[0] || ''} onChange={(e) => setProgramId(e.target.value)}>
          {ids.map((id) => <option key={id} value={id}>{readableName(id)}</option>)}
        </select>
      </label>
      <fieldset>
        <legend>The agent may</legend>
        {TOOLS.map((tool) => (
          <label key={tool} className="check-row"><input type="checkbox" checked={tools.includes(tool)} onChange={(e) => setTools(toggle(tools, tool, e.target.checked))} /> {label(tool)}</label>
        ))}
      </fieldset>
      <label className="field">How many times<input type="number" min={1} max={10} value={uses} onChange={(e) => setUses(Number(e.target.value))} /></label>
      <label className="field">Valid for hours<input type="number" min={1} max={72} value={hours} onChange={(e) => setHours(Number(e.target.value))} /></label>
      <label className="field">Name, so you recognise it later<input value={name} onChange={(e) => setName(e.target.value)} /></label>
      <Button type="submit" disabled={tools.length === 0 || ids.length === 0 || issue.isPending}>Create token</Button>
      {issue.isError && <ErrorState error={issue.error} />}
      {issue.data && <Banner tone="success" icon="check">Copy this token now; it is shown only once: <code>{issue.data.secret}</code></Banner>}
    </form>
  );
}

export function AgentAccess() {
  return (
    <>
      <Card title="What an agent token allows">
        <p>
          An AI agent can read your programs and results on its own. To start or approve a real run it needs a token from a
          person. Each token works for one program, a few times, for a few hours, and you can revoke it at any time.
        </p>
      </Card>
      <Card title="Your tokens"><TokenTable /></Card>
      <Card title="Create a token"><TokenForm /></Card>
    </>
  );
}
