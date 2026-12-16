import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { DataTable, type Column } from '../../ui/DataTable';
import { Card, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { useOwned } from './Ownership';
import { useUnits } from './Tree';
import { day, UnitPick } from './UnitPick';

type Grant = components['schemas']['Grant'];
type Owned = components['schemas']['OwnedObject'];
type Unit = components['schemas']['Unit'];
type Level = NonNullable<components['schemas']['GrantInput']['level']>;

function expiry(g: Grant) {
  return g.expiresSoon ? <Chip tone="warning">{day(g.expires)}, within 7 days</Chip> : day(g.expires);
}

const RECEIVED: Column<Grant>[] = [
  { key: 'obj', header: 'Object', render: (g) => `${g.kind} ${g.id}` },
  { key: 'from', header: 'From', render: (g) => g.ownerUnitName ?? 'another unit' },
  { key: 'to', header: 'To', render: (g) => g.unitName },
  { key: 'level', header: 'Level', render: (g) => g.level },
  { key: 'exp', header: 'Expires', render: expiry },
];

function useRevoke() {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (g: Grant) => api.DELETE('/objects/{kind}/{id}/grants/{unit}', { params: { path: { kind: g.kind, id: g.id, unit: g.unit } } }),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['org'] }),
  });
}

function givenColumns(admin: boolean, revoke: ReturnType<typeof useRevoke>): Column<Grant>[] {
  return [
    { key: 'obj', header: 'Object', render: (g) => `${g.kind} ${g.id}` },
    { key: 'to', header: 'To', render: (g) => g.unitName },
    { key: 'level', header: 'Level', render: (g) => g.level },
    { key: 'exp', header: 'Expires', render: expiry },
    { key: 'act', header: 'Action', render: (g) => (admin ? <Button variant="text" onClick={() => revoke.mutate(g)}>Remove the grant of {g.unitName} on {g.id}</Button> : null) },
  ];
}

function GrantForm({ owned, units }: { owned: Owned[]; units: Unit[] }) {
  const api = useApi();
  const client = useQueryClient();
  const [obj, setObj] = useState(0);
  const [to, setTo] = useState(units[0]?.id ?? '');
  const [level, setLevel] = useState<Level>('read');
  const target = owned[obj] ?? owned[0];
  const give = useMutation({
    mutationFn: async () => readData(await api.PUT('/objects/{kind}/{id}/grants/{unit}', { params: { path: { kind: target.kind, id: target.id, unit: to } }, body: { level } })),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['org'] }),
  });
  const submit = (e: FormEvent) => { e.preventDefault(); give.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Give a grant" className="org-form">
      <label className="field">Object<select value={obj} onChange={(e) => setObj(Number(e.target.value))}>{owned.map((o, i) => <option key={`${o.kind}:${o.id}`} value={i}>{o.kind} {o.id}</option>)}</select></label>
      <UnitPick units={units} value={to} onChange={setTo} label="To unit" />
      <label className="field">Level
        <select value={level} onChange={(e) => setLevel(e.target.value as Level)}><option value="read">read: see it and its numbers</option><option value="use">use: also an input of their programs</option></select>
      </label>
      <Button type="submit" disabled={!to || give.isPending}>Give the grant for 90 days</Button>
      {give.isError && <ErrorState error={give.error} />}
    </form>
  );
}

function SharingCard({ unit, all, admin }: { unit: string; all: Unit[]; admin: boolean }) {
  const api = useApi();
  const owned = useOwned(unit);
  const received = useQuery({ queryKey: ['org', 'received', unit], queryFn: async () => readData(await api.GET('/org/units/{id}/received', { params: { path: { id: unit } } })) });
  const revoke = useRevoke();
  if (owned.isPending || received.isPending) return <Skeleton lines={3} />;
  if (owned.isError) return <ErrorState error={owned.error} />;
  if (received.isError) return <ErrorState error={received.error} />;
  const given = owned.data.items.flatMap((o) => o.grants);
  return (
    <>
      <DataTable caption="Grants given" columns={givenColumns(admin, revoke)} rows={given} rowKey={(g) => `${g.kind}:${g.id}:${g.unit}`} empty="This unit gave no grant." />
      <DataTable caption="Grants received" columns={RECEIVED} rows={received.data.items} rowKey={(g) => `${g.kind}:${g.id}:${g.unit}`} empty="This unit received no grant." />
      {admin && owned.data.items.length > 0 && <GrantForm owned={owned.data.items} units={all.filter((u) => u.id !== unit)} />}
      {revoke.isError && <ErrorState error={revoke.error} />}
    </>
  );
}

export function SharingTab() {
  const units = useUnits();
  const [picked, setPicked] = useState('');
  if (units.isPending) return <Skeleton lines={3} />;
  if (units.isError) return <EmptyState title="No organization yet" text="Run the move to a root unit on this stage first." />;
  const reach = units.data.items.filter((u) => u.inReach);
  const unit = reach.find((u) => u.id === picked) ?? reach[0];
  if (!unit) return <EmptyState title="No role yet" text="An admin of a unit can give you a role." />;
  return (
    <Card title="Sharing">
      <p className="muted">A grant lets another unit and its subtree read one object, or also use it as an input. It never gives build, approve or administer. It ends after 90 days unless an admin renews it, and the admins of both units hear 7 days before.</p>
      <UnitPick units={reach} value={unit.id} onChange={setPicked} />
      <SharingCard unit={unit.id} all={units.data.items.filter((u) => u.inReach)} admin={unit.role === 'admin'} />
    </Card>
  );
}
