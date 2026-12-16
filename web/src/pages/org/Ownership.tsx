import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { DataTable, type Column } from '../../ui/DataTable';
import { Card, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { useUnits } from './Tree';
import { UnitPick } from './UnitPick';

type Owned = components['schemas']['OwnedObject'];
type Unit = components['schemas']['Unit'];

export function useOwned(unit: string) {
  const api = useApi();
  return useQuery({ queryKey: ['org', 'objects', unit], queryFn: async () => readData(await api.GET('/org/units/{id}/objects', { params: { path: { id: unit } } })) });
}

function grantsText(o: Owned): string {
  if (o.grants.length === 0) return 'none';
  return o.grants.map((g) => `${g.unitName} (${g.level})`).join(', ');
}

const COLUMNS: Column<Owned>[] = [
  { key: 'id', header: 'Dataset', render: (o) => o.id },
  { key: 'unit', header: 'Owning unit', render: (o) => o.unitName },
  { key: 'steward', header: 'Steward', render: (o) => o.stewardEmail ?? o.steward ?? <span className="muted">none</span> },
  { key: 'grants', header: 'Grants', render: grantsText },
  { key: 'note', header: 'Data requests', render: (o) => (o.channelBeforeUnits ? <Chip>{o.channelBeforeUnits}, set before units</Chip> : 'Unit channel') },
];

function stewardOf(o: Owned): string {
  return o.stewardEmail ?? o.steward ?? 'none';
}

function ChangeOwner({ datasets, admin }: { datasets: Owned[]; admin: Unit[] }) {
  const api = useApi();
  const client = useQueryClient();
  const [id, setId] = useState(datasets[0].id);
  const current = datasets.find((d) => d.id === id) ?? datasets[0];
  const [unit, setUnit] = useState('');
  const [steward, setSteward] = useState('');
  const members = useQuery({ queryKey: ['org', 'members', current.unit], queryFn: async () => readData(await api.GET('/org/units/{id}/members', { params: { path: { id: current.unit } } })) });
  const save = useMutation({
    mutationFn: async () => readData(await api.PUT('/datasets/{id}/owner', { params: { path: { id: current.id } }, body: { ...(unit ? { unit } : {}), ...(steward ? { steward } : {}) } })),
    onSuccess: () => { setUnit(''); setSteward(''); void client.invalidateQueries({ queryKey: ['org'] }); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate(); };
  const people = (members.data?.items ?? []).map((m) => ({ sub: m.sub, label: m.email ?? m.sub }));
  return (
    <form onSubmit={submit} aria-label="Change the owner" className="org-form">
      <label className="field">Dataset<select value={current.id} onChange={(e) => setId(e.target.value)}>{datasets.map((d) => <option key={d.id} value={d.id}>{d.id}</option>)}</select></label>
      <label className="field">Move to
        <select value={unit} onChange={(e) => setUnit(e.target.value)}><option value="">keep {current.unitName}</option>{admin.map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}</select>
      </label>
      <label className="field">Steward
        <select value={steward} onChange={(e) => setSteward(e.target.value)}><option value="">keep {stewardOf(current)}</option>{people.map((p) => <option key={p.sub} value={p.sub}>{p.label}</option>)}</select>
      </label>
      <Button type="submit" disabled={(!unit && !steward) || save.isPending}>Save the owner</Button>
      {save.isError && <ErrorState error={save.error} />}
    </form>
  );
}

function OwnedTable({ unit, admin }: { unit: string; admin: Unit[] }) {
  const owned = useOwned(unit);
  if (owned.isPending) return <Skeleton lines={3} />;
  if (owned.isError) return <ErrorState error={owned.error} onRetry={() => void owned.refetch()} />;
  const datasets = owned.data.items.filter((o) => o.kind === 'dataset');
  return (
    <>
      <DataTable caption="Datasets owned here and below" columns={COLUMNS} rows={datasets} rowKey={(o) => o.id} empty="No dataset belongs to this unit or a unit below it." />
      {admin.length > 0 && datasets.length > 0 && <ChangeOwner key={unit} datasets={datasets} admin={admin} />}
    </>
  );
}

export function OwnershipTab() {
  const units = useUnits();
  const [picked, setPicked] = useState('');
  if (units.isPending) return <Skeleton lines={3} />;
  if (units.isError) return <EmptyState title="No organization yet" text="Run the move to a root unit on this stage first." />;
  const reach = units.data.items.filter((u) => u.inReach);
  const unit = reach.find((u) => u.id === picked) ?? reach[0];
  if (!unit) return <EmptyState title="No role yet" text="An admin of a unit can give you a role." />;
  return (
    <Card title="Ownership">
      <p className="muted">Each dataset has one owning unit and one steward, the person who answers for its meaning and quality. A move needs an admin of both units. Open data requests stay with the dataset.</p>
      <UnitPick units={reach} value={unit.id} onChange={setPicked} />
      <OwnedTable unit={unit.id} admin={reach.filter((u) => u.role === 'admin')} />
    </Card>
  );
}
