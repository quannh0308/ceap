import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { day } from '../lib/format';
import { label } from '../lib/words';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { Banner, Card, ErrorState } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { draftFromSchema, toggleName, type ColumnProfile, type Dataset, type SchemaDraft } from './schemaForm';

const SOURCES: Record<string, string> = {
  llm: 'A language model suggested these meanings from a column summary and 20 masked sample rows.',
  rules: 'Simple rules suggested these meanings; the language model gave no answer.',
  previous: 'These meanings come from the last version you confirmed.',
};

export function describeSource(source: string | null): string {
  return SOURCES[source ?? 'rules'] ?? SOURCES.rules;
}

export const HIDDEN = 'Hidden, personal data';

function readSample(c: ColumnProfile): string {
  const top = c.topValues?.[0]?.value;
  return String(top ?? c.min ?? '');
}

export function exampleValue(c?: ColumnProfile, personal = false): string {
  if (!c) return '';
  return c.masked || personal ? HIDDEN : readSample(c);
}

function roles(draft: SchemaDraft, column: string): string[] {
  return [draft.entityKey.includes(column) && 'key', draft.timeColumn === column && 'time', draft.piiColumns.includes(column) && 'pii'].filter(Boolean) as string[];
}

function RoleChips({ column, draft, onChange }: { column: string; draft: SchemaDraft; onChange?: (d: SchemaDraft) => void }) {
  if (!onChange) return <>{roles(draft, column).map((r) => <Chip key={r} tone="primary">{label(r)}</Chip>)}</>;
  const has = roles(draft, column);
  return (
    <span className="chip-row" role="group" aria-label={`Roles of ${column}`}>
      <Chip selected={has.includes('key')} onClick={() => onChange({ ...draft, entityKey: toggleName(draft.entityKey, column, !has.includes('key')) })}>{label('key')}</Chip>
      <Chip selected={has.includes('time')} onClick={() => onChange({ ...draft, timeColumn: has.includes('time') ? '' : column })}>{label('time')}</Chip>
      <Chip selected={has.includes('pii')} onClick={() => onChange({ ...draft, piiColumns: toggleName(draft.piiColumns, column, !has.includes('pii')) })}>{label('pii')}</Chip>
    </span>
  );
}

function buildColumns(draft: SchemaDraft, profile: Map<string, ColumnProfile>, onChange?: (d: SchemaDraft) => void): Column<string>[] {
  const meaning = (c: string) => (onChange
    ? <input aria-label={`Meaning of ${c}`} value={draft.meanings[c] ?? ''} onChange={(e) => onChange({ ...draft, meanings: { ...draft.meanings, [c]: e.target.value } })} />
    : draft.meanings[c] || 'No note');
  return [
    { key: 'column', header: 'Column', render: (c) => c },
    { key: 'meaning', header: 'Meaning', render: meaning },
    { key: 'role', header: 'Role', render: (c) => <RoleChips column={c} draft={draft} onChange={onChange} /> },
    { key: 'example', header: 'Example value', render: (c) => exampleValue(profile.get(c), draft.piiColumns.includes(c)) },
  ];
}

function useConfirm(dataset: Dataset, onDone: () => void) {
  const api = useApi();
  const client = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async (draft: SchemaDraft) => readData(await api.PATCH('/datasets/{id}/schema', { params: { path: { id: dataset.id } }, body: { version: dataset.version, ...draft } })),
    onSuccess: () => { snack('Column meanings confirmed.'); void client.invalidateQueries({ queryKey: ['dataset', dataset.id] }); onDone(); },
  });
}

export function listColumns(dataset: Dataset, columns: ColumnProfile[]): string[] {
  return columns.length > 0 ? columns.map((c) => c.name) : Object.keys(dataset.schema.meanings);
}

function ConfirmBar({ busy, error, onConfirm }: { busy: boolean; error: Error | null; onConfirm: () => void }) {
  return (
    <>
      <div className="toolbar"><Button onClick={onConfirm} disabled={busy}>Confirm the meanings</Button></div>
      {error && <ErrorState error={error} />}
    </>
  );
}

function ConfirmedBanner({ at, onEdit }: { at: string | null; onEdit: () => void }) {
  return (
    <Banner tone="success" icon="check" action={<Button variant="text" onClick={onEdit}>Edit</Button>}>
      Confirmed{at ? ` on ${day(at)}` : ''}. CEAP uses these meanings.
    </Banner>
  );
}

export function DatasetColumns({ dataset, columns }: { dataset: Dataset; columns: ColumnProfile[] }) {
  const confirmed = dataset.schema.status === 'CONFIRMED';
  const [editing, setEditing] = useState(!confirmed);
  const [draft, setDraft] = useState(() => draftFromSchema(dataset.schema));
  const confirm = useConfirm(dataset, () => setEditing(false));
  const profile = new Map(columns.map((c) => [c.name, c]));
  const names = listColumns(dataset, columns);
  const showEdit = editing || !confirmed;
  return (
    <Card title="What each column means">
      {confirmed && !editing && <ConfirmedBanner at={dataset.schema.confirmedAt} onEdit={() => setEditing(true)} />}
      {showEdit && <Banner tone="warning" icon="info">{describeSource(dataset.schema.source)} Check the roles, fix anything wrong, then confirm.</Banner>}
      <DataTable caption="Columns" columns={buildColumns(draft, profile, showEdit ? setDraft : undefined)} rows={names} rowKey={(c) => c} />
      {showEdit && <ConfirmBar busy={confirm.isPending} error={confirm.error} onConfirm={() => confirm.mutate(draft)} />}
    </Card>
  );
}
