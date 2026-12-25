import { FieldStarts } from './data/CleanRules';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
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
import { ColumnRows } from './ColumnRows';
import { useQuestions } from './DatasetQuestions';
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

type PersonalColumn = NonNullable<Dataset['schema']['personal']>[number];

const KIND_WORDS: Record<string, string> = { name: 'name', phone: 'phone number', email: 'email address', address: 'address', citizen_id: 'citizen id', birth_code: 'birth date code' };

export function describePersonal(f: PersonalColumn): string {
  return `Personal data, ${KIND_WORDS[f.kind] ?? f.kind.replace(/_/g, ' ')} (${f.reason}). CEAP keeps only a hash.`;
}

export function sourceName(column: string): string {
  return column.endsWith('__h') ? column.slice(0, -3) : column;
}

function ColumnName({ column, found }: { column: string; found?: PersonalColumn }) {
  const shown = sourceName(column);
  return (
    <>
      <span title={shown === column ? undefined : `Stored as ${column}`}>{shown}</span>
      {found && <small className="muted personal-kind">{describePersonal(found)}</small>}
    </>
  );
}

function usePacks(enabled: boolean) {
  const api = useApi();
  return useQuery({ queryKey: ['packs'], queryFn: async () => readData(await api.GET('/packs')), staleTime: Infinity, enabled });
}

export function usePackMeanings(dataset: Dataset): Map<string, string> {
  const confirmed = dataset.schema.status === 'CONFIRMED';
  const roles = useQuestions(dataset.id).data?.roles ?? [];
  const packs = usePacks(confirmed).data?.packs ?? [];
  const out = new Map<string, string>();
  for (const r of roles.filter((x) => x.dataset === dataset.id)) {
    const note = describePackRole(packs, r.pack, r.packRole);
    if (note) out.set(r.column, note);
  }
  return out;
}

type RolePack = { id: string; name: string; roles: { name: string; describe: string }[] };

function describePackRole(packs: RolePack[], packId?: string, roleName?: string): string | undefined {
  const pack = packs.find((p) => p.id === packId);
  const role = pack?.roles.find((x) => x.name === roleName);
  return pack && role ? `From the ${pack.name} pack: ${role.describe}` : undefined;
}

interface Notes {
  personal: PersonalColumn[];
  packMeanings: Map<string, string>;
}

function buildColumns(draft: SchemaDraft, profile: Map<string, ColumnProfile>, onChange?: (d: SchemaDraft) => void, notes: Notes = { personal: [], packMeanings: new Map() }): Column<string>[] {
  const { personal, packMeanings } = notes;
  const meaning = (c: string) => (onChange
    ? <input aria-label={`Meaning of ${c}`} value={draft.meanings[c] ?? ''} placeholder={packMeanings.get(c)} onChange={(e) => onChange({ ...draft, meanings: { ...draft.meanings, [c]: e.target.value } })} />
    : draft.meanings[c] || packMeanings.get(c) || 'No note');
  return [
    { key: 'column', header: 'Column', render: (c) => <ColumnName column={c} found={personal.find((f) => f.column === c)} /> },
    { key: 'meaning', header: 'Meaning', render: meaning },
    { key: 'role', header: 'Role', render: (c) => <RoleChips column={c} draft={draft} onChange={onChange} /> },
    { key: 'example', header: 'Example value', render: (c) => exampleValue(profile.get(c), draft.piiColumns.includes(c)) },
    ...kindColumn(profile),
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

/** READ_BY_CEAP is who confirmed a reading CEAP accepted on its own; a person's confirm replaces it. */
export const READ_BY_CEAP = 'ceap';

function ConfirmedBanner({ at, by, onEdit }: { at: string | null; by: string | null; onEdit: () => void }) {
  if (by === READ_BY_CEAP) {
    return (
      <Banner tone="info" icon="info">
        Read by CEAP, not yet confirmed. CEAP was sure of this reading, so it accepted it{at ? ` on ${day(at)}` : ''} and went on without waiting.
        Check it: a new key, time column or personal column builds the summary table again, and the models and the brief follow.{' '}
        <Button variant="text" onClick={onEdit}>Check and confirm</Button>
      </Banner>
    );
  }
  return (
    <p className="muted confirmed-line">
      Meanings confirmed{at ? ` on ${day(at)}` : ''}. Open a row for its chart and detail. <Button variant="text" onClick={onEdit}>Edit</Button>
    </p>
  );
}

function GrantNote({ hidden }: { hidden?: boolean }) {
  if (!hidden) return null;
  return <Banner tone="info" icon="info">Your unit reads this table through a grant, so which columns hold personal data is not shown.</Banner>;
}

function ColumnList({ edit, dataset, columns, names, draft, onChange, meanings }: { edit: boolean; dataset: Dataset; columns: ColumnProfile[]; names: string[]; draft: SchemaDraft; onChange: (d: SchemaDraft) => void; meanings: Map<string, string> }) {
  if (!edit) return <ColumnRows dataset={dataset} columns={columns} names={names} meanings={meanings} />;
  const profile = new Map(columns.map((c) => [c.name, c]));
  return <DataTable caption="Columns" columns={buildColumns(draft, profile, onChange, { personal: dataset.schema.personal ?? [], packMeanings: meanings })} rows={names} rowKey={(c) => c} />;
}

type InputKind = 'tabular' | 'text' | 'image' | 'video';
type KindedColumn = ColumnProfile & { inputKind?: InputKind; inputKindWhy?: string };

const INPUT_KIND_WORDS: Record<InputKind, string> = { text: 'Free text', image: 'Images', video: 'Video', tabular: 'Table values' };

export function inputKindWords(c?: ColumnProfile): string {
  const kind = (c as KindedColumn | undefined)?.inputKind;
  return kind ? INPUT_KIND_WORDS[kind] : 'Not read yet';
}

function kindColumn(profile: Map<string, ColumnProfile>): Column<string>[] {
  if (![...profile.values()].some((c) => (c as KindedColumn).inputKind)) return [];
  return [{ key: 'kind', header: 'Kind of input', render: (c) => inputKindWords(profile.get(c)) }];
}

function kindLine(all: number, media: number): string {
  if (media === 0) return `CEAP reads ${all === 1 ? 'the one column' : `all ${all} columns`} as table values; none holds free text, images or video.`;
  const found = media === 1 ? '1 column that holds' : `${media} columns that hold`;
  return `CEAP found ${found} more than table values, and reads the other ${all - media} as table values.`;
}

export const KINDS_NOT_RECORDED = 'Kind of input: not recorded. The profile of this version records no kind for any column, so CEAP cannot say yet which columns hold free text, images or video.';

/** InputKinds says which columns CEAP reads as text, images or video, as the profile found them from the data. */
export function InputKinds({ columns }: { columns: ColumnProfile[] }) {
  const kinded = (columns as KindedColumn[]).filter((c) => c.inputKind);
  if (columns.length === 0) return null;
  if (kinded.length === 0) return <p className="input-kinds muted">{KINDS_NOT_RECORDED}</p>;
  const media = kinded.filter((c) => c.inputKind !== 'tabular');
  return (
    <div className="input-kinds">
      <p>{kindLine(kinded.length, media.length)}</p>
      {media.length > 0 && <ul className="plain-list">{media.map((c) => <li key={c.name}><strong>{sourceName(c.name)}</strong>: {INPUT_KIND_WORDS[c.inputKind!]}{c.inputKindWhy ? `, ${c.inputKindWhy}` : ''}</li>)}</ul>}
    </div>
  );
}

export function SampleNote({ columns }: { columns: ColumnProfile[] }) {
  const note = columns.find((c) => c.estimateNote)?.estimateNote;
  return note ? <p className="muted">{note}</p> : null;
}

export function DatasetColumns({ dataset, columns }: { dataset: Dataset; columns: ColumnProfile[] }) {
  const confirmed = dataset.schema.status === 'CONFIRMED';
  const [editing, setEditing] = useState(!confirmed);
  const [draft, setDraft] = useState(() => draftFromSchema(dataset.schema));
  const confirm = useConfirm(dataset, () => setEditing(false));
  const names = listColumns(dataset, columns);
  const showEdit = editing || !confirmed;
  const packMeanings = usePackMeanings(dataset);
  return (
    <Card title={showEdit ? 'What each column means' : `Columns (${names.length})`}>
      {confirmed && !editing && <ConfirmedBanner at={dataset.schema.confirmedAt} by={dataset.schema.confirmedBy} onEdit={() => setEditing(true)} />}
      {showEdit && <Banner tone="warning" icon="info">{describeSource(dataset.schema.source)} Check the roles, fix anything wrong, then confirm.</Banner>}
      <GrantNote hidden={dataset.personalHidden} />
      <SampleNote columns={columns} />
      <InputKinds columns={columns} />
      <ColumnList edit={showEdit} dataset={dataset} columns={columns} names={names} draft={draft} onChange={setDraft} meanings={packMeanings} />
      {showEdit && <ConfirmBar busy={confirm.isPending} error={confirm.error} onConfirm={() => confirm.mutate(draft)} />}
      <FieldStarts id={dataset.id} dataset={dataset.id} />
    </Card>
  );
}
