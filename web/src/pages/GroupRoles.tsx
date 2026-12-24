import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { Card, ErrorState } from '../ui/Surfaces';
import { useQuestions } from './DatasetQuestions';

type ColumnRole = components['schemas']['ColumnRole'];
type GroupLink = components['schemas']['GroupLink'];

const SOURCE_NAMES: Record<string, string> = { rules: 'Rules', embedding: 'Similar columns', llm: 'Language model' };
const LINK_NAMES: Record<string, string> = { program: 'Joined by a program', confirmed: 'Confirmed by a person', found: 'Found by CEAP', join: 'Joined by the story' };

/** describeJoins says the columns a story joins two tables on, this table's column first, or nothing when it is no join. */
export function describeJoins(l: GroupLink): string | undefined {
  const joins = l.joins ?? [];
  if (joins.length === 0) return undefined;
  return joins.map((j) => `${j.column} = ${j.other}`).join(', ');
}

export function percentOf(x: number): string {
  return `${Math.round(x * 100)}%`;
}

const roleColumns: Column<ColumnRole>[] = [
  { key: 'column', header: 'Column', render: (r) => r.column },
  { key: 'role', header: 'Role', render: (r) => <Chip tone="primary">{r.role}</Chip> },
  { key: 'confidence', header: 'Confidence', render: (r) => percentOf(r.confidence) },
  { key: 'source', header: 'Tagged by', render: (r) => SOURCE_NAMES[r.source] ?? r.source },
];

export function TaggedRoles({ id }: { id: string }) {
  const q = useQuestions(id);
  const roles = (q.data?.roles ?? []).filter((r) => r.dataset === id);
  if (roles.length === 0) return null;
  return (
    <Card title="Roles CEAP tagged">
      <p className="muted">
        Rules read each column's name, type and values. When the rules are unsure, CEAP compares the column with
        columns it already knows; the language model tags only what is still unclear. Fix a wrong role with the
        meanings above.
      </p>
      <DataTable caption="Tagged roles" columns={roleColumns} rows={roles} rowKey={(r) => r.column} />
    </Card>
  );
}

function useConfirmLink(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (dataset: string) => readData(await api.POST('/datasets/{id}/links', { params: { path: { id } }, body: { dataset } })),
    onSuccess: (data) => client.setQueryData(['questions', id], data),
  });
}

function linkColumns(onUse: (d: string) => void, busy: boolean): Column<GroupLink>[] {
  return [
    { key: 'dataset', header: 'Table', render: (l) => l.dataset },
    { key: 'column', header: 'Joined on', render: (l) => describeJoins(l) ?? (l.column || 'none') },
    { key: 'overlap', header: 'Values that match', render: (l) => (l.source === 'found' ? percentOf(l.overlap) : 'not measured') },
    { key: 'name', header: 'Name match', render: (l) => (l.source === 'join' ? 'not measured' : percentOf(l.nameMatch)) },
    { key: 'source', header: 'Status', render: (l) => (l.source === 'found'
      ? <Button variant="text" disabled={busy} onClick={() => onUse(l.dataset)}>Use this link</Button>
      : LINK_NAMES[l.source]) },
  ];
}

export function GroupLinks({ id }: { id: string }) {
  const q = useQuestions(id);
  const confirm = useConfirmLink(id);
  const links = q.data?.links ?? [];
  if (links.length === 0) return null;
  return (
    <Card title="Tables linked to this data">
      <p className="muted">
        CEAP lists every table a story, action or model joins, with the columns it joins on, and links a table when at least
        half of its key values match a column here. Use a found link to join that table for good: questions and new
        programs then read it.
      </p>
      <DataTable caption="Linked tables" columns={linkColumns((d) => confirm.mutate(d), confirm.isPending)} rows={links} rowKey={(l) => l.dataset} />
      {confirm.error && <ErrorState error={confirm.error} />}
    </Card>
  );
}
