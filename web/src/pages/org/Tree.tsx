import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type CSSProperties, type FormEvent } from 'react';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Banner, Card, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { useOrgTree } from './orgQueries';
import { RollupValue } from './UnitRows';

type Unit = components['schemas']['Unit'];

export const KIND_SUGGESTIONS = ['business unit', 'team', 'region', 'branch'];

const MODE_TEXT: Record<string, string> = {
  off: 'Off. CEAP uses the checks it had before units: any signed-in person, and the approvers group for app and check changes.',
  log: 'Log. CEAP works out what each role allows and records what it would refuse, but refuses nothing yet.',
  on: 'On. CEAP refuses each request that the person\'s role does not allow.',
};

export function useUnits() {
  const api = useApi();
  return useQuery({ queryKey: ['org', 'units'], queryFn: async () => readData(await api.GET('/org/units')), retry: false });
}

function Rollup({ unit }: { unit: Unit }) {
  const r = unit.rollup;
  if (!r) return null;
  return (
    <span className="org-rollup">
      <RollupValue rollup={r} figure="datasets" of={unit.name} /> {r.datasets === 1 ? 'dataset' : 'datasets'},{' '}
      <RollupValue rollup={r} figure="rows" of={unit.name} /> rows,{' '}
      <RollupValue rollup={r} figure="models" of={unit.name} /> {r.models === 1 ? 'model' : 'models'},{' '}
      <RollupValue rollup={r} figure="spendUsd" of={unit.name} /> spent this month
    </span>
  );
}

function UnitRow({ unit }: { unit: Unit }) {
  return (
    <li className="org-unit" style={{ '--org-depth': unit.depth - 1 } as CSSProperties}>
      <span className="org-unit-name">{unit.name}</span> <Chip>{unit.kind}</Chip>
      {unit.inReach
        ? <span className="muted"> {count(unit.memberCount ?? 0)} {unit.memberCount === 1 ? 'member' : 'members'} here{unit.role ? `, you: ${unit.role}` : ''}</span>
        : <span className="muted"> Above your reach: name only</span>}
      <Rollup unit={unit} />
    </li>
  );
}

function AddUnitForm({ parents }: { parents: Unit[] }) {
  const api = useApi();
  const client = useQueryClient();
  const [parent, setParent] = useState('');
  const [name, setName] = useState('');
  const [kind, setKind] = useState('team');
  const add = useMutation({
    mutationFn: async () => readData(await api.POST('/org/units', { body: { parent: parent || parents[0].id, name, kind } })),
    onSuccess: () => { setName(''); void client.invalidateQueries({ queryKey: ['org'] }); },
  });
  const submit = (e: FormEvent) => { e.preventDefault(); add.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Add a unit" className="org-form">
      <label className="field">Below
        <select value={parent || parents[0].id} onChange={(e) => setParent(e.target.value)}>
          {parents.map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}
        </select>
      </label>
      <label className="field">Name<input value={name} maxLength={80} onChange={(e) => setName(e.target.value)} required /></label>
      <label className="field">Kind, any label<input value={kind} maxLength={40} list="unit-kinds" onChange={(e) => setKind(e.target.value)} required /></label>
      <datalist id="unit-kinds">{KIND_SUGGESTIONS.map((k) => <option key={k} value={k} />)}</datalist>
      <Button type="submit" disabled={!name.trim() || !kind.trim() || add.isPending}>Add the unit</Button>
      {add.isError && <ErrorState error={add.error} />}
    </form>
  );
}

function ModeNote() {
  const api = useApi();
  const mode = useQuery({ queryKey: ['org', 'enforce'], queryFn: async () => readData(await api.GET('/org/enforce')), retry: false });
  if (!mode.data) return null;
  return (
    <Banner tone="info" icon="info">
      Access checks: {MODE_TEXT[mode.data.mode]}
      {mode.data.refusals && <RefusalCount refusals={mode.data.refusals} on={mode.data.mode === 'on'} />}
    </Banner>
  );
}

function RefusalCount({ refusals, on }: { refusals: components['schemas']['ShadowRefusals']; on: boolean }) {
  const top = refusals.operations.slice(0, 3).map((o) => `${o.operation} (${count(o.count)})`).join(', ');
  const verb = on ? 'Before checks were on, they would have refused' : 'In the last ' + refusals.days + ' days they would have refused';
  return <span className="org-refusals"> {verb} {count(refusals.total)} {refusals.total === 1 ? 'call' : 'calls'}{top ? `, most often ${top}` : ''}.</span>;
}

export function TreeTab() {
  const units = useOrgTree();
  if (units.isPending) return <Skeleton lines={4} />;
  if (units.isError) return <EmptyState title="No organization yet" text="Run the move to a root unit on this stage first (make org-move). Until then CEAP works as before." />;
  const admin = units.data.items.filter((u) => u.inReach && u.role === 'admin');
  return (
    <>
      <Card title={units.data.org.name}>
        <p className="muted">One tree of units. A role on a unit holds on its whole subtree. The kind is a free label; CEAP decides nothing by it. Datasets, rows, models and spend add up the unit and every unit below it. Members count only the people with a role on that unit itself.</p>
        <ul className="org-tree" aria-label="Units">{units.data.items.map((u) => <UnitRow key={u.id} unit={u} />)}</ul>
        {units.data.items.some((u) => !u.inReach) && <p className="muted">Other units may exist that you cannot see. The tree shows the units in your reach and the names of the units above them.</p>}
      </Card>
      {admin.length > 0 && <Card title="Add a unit"><AddUnitForm parents={admin} /></Card>}
      <ModeNote />
    </>
  );
}
