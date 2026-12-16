import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { DataTable, type Column } from '../../ui/DataTable';
import { Card, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { useUnits } from './Tree';

type Member = components['schemas']['Member'];
type Role = components['schemas']['Role'];

export const ROLES: Role[] = ['viewer', 'analyst', 'scientist', 'approver', 'admin'];

function useMemberWrite(unit: string) {
  const api = useApi();
  const client = useQueryClient();
  const done = () => void client.invalidateQueries({ queryKey: ['org'] });
  const put = useMutation({
    mutationFn: async ({ sub, role }: { sub: string; role: Role }) => readData(await api.PUT('/org/units/{id}/members/{sub}', { params: { path: { id: unit, sub } }, body: { role } })),
    onSuccess: done,
  });
  const remove = useMutation({
    mutationFn: async (sub: string) => api.DELETE('/org/units/{id}/members/{sub}', { params: { path: { id: unit, sub } } }),
    onSuccess: done,
  });
  return { put, remove };
}

function RoleCell({ member, admin, unit }: { member: Member; admin: boolean; unit: string }) {
  const { put } = useMemberWrite(unit);
  const who = member.email ?? member.sub;
  if (!admin || member.inherited) return <Chip tone="primary">{member.role}</Chip>;
  return (
    <select aria-label={`Role of ${who}`} value={member.role} onChange={(e) => put.mutate({ sub: member.sub, role: e.target.value as Role })}>
      {ROLES.map((r) => <option key={r} value={r}>{r}</option>)}
    </select>
  );
}

function AddMember({ unit, people }: { unit: string; people: components['schemas']['Person'][] }) {
  const { put } = useMemberWrite(unit);
  const [sub, setSub] = useState('');
  const [role, setRole] = useState<Role>('viewer');
  const submit = (e: FormEvent) => { e.preventDefault(); put.mutate({ sub: sub || people[0].sub, role }); };
  if (people.length === 0) return null;
  return (
    <form onSubmit={submit} aria-label="Add a member" className="org-form">
      <label className="field">Person
        <select value={sub || people[0].sub} onChange={(e) => setSub(e.target.value)}>
          {people.map((p) => <option key={p.sub} value={p.sub}>{p.email ?? p.sub}</option>)}
        </select>
      </label>
      <label className="field">Role here
        <select value={role} onChange={(e) => setRole(e.target.value as Role)}>{ROLES.map((r) => <option key={r} value={r}>{r}</option>)}</select>
      </label>
      <Button type="submit" disabled={put.isPending}>Give the role</Button>
      {put.isError && <ErrorState error={put.error} />}
    </form>
  );
}

function MemberTable({ unit }: { unit: string }) {
  const api = useApi();
  const { remove } = useMemberWrite(unit);
  const list = useQuery({ queryKey: ['org', 'members', unit], queryFn: async () => readData(await api.GET('/org/units/{id}/members', { params: { path: { id: unit } } })) });
  if (list.isPending) return <Skeleton lines={3} />;
  if (list.isError) return <ErrorState error={list.error} onRetry={() => void list.refetch()} />;
  const admin = list.data.canAdminister;
  const columns: Column<Member>[] = [
    { key: 'who', header: 'Person', render: (m) => m.email ?? m.sub },
    { key: 'role', header: 'Role here', render: (m) => <RoleCell member={m} admin={admin} unit={unit} /> },
    { key: 'from', header: 'Comes from', render: (m) => (m.inherited ? <span className="muted">from {m.unitName}</span> : m.unitName) },
    { key: 'act', header: 'Action', render: (m) => (admin && !m.inherited ? <Button variant="text" onClick={() => remove.mutate(m.sub)}>Remove {m.email ?? m.sub}</Button> : null) },
  ];
  return (
    <>
      <DataTable caption={`Members of ${list.data.unit.name}`} columns={columns} rows={list.data.items} rowKey={(m) => `${m.unit}:${m.sub}`} empty="Nobody has a role here yet." />
      {admin && <AddMember unit={unit} people={list.data.people} />}
      {remove.isError && <ErrorState error={remove.error} />}
    </>
  );
}

const EVERYONE = 'everyone';

export interface PersonRoles {
  who: string;
  roles: string[];
}

export function listEveryone(lists: Member[][]): PersonRoles[] {
  const by = new Map<string, PersonRoles>();
  for (const m of lists.flat()) {
    if (m.inherited) continue;
    const who = m.email ?? m.sub;
    const row = by.get(who) ?? { who, roles: [] };
    const role = `${m.role} on ${m.unitName}`;
    if (!row.roles.includes(role)) row.roles.push(role);
    by.set(who, row);
  }
  return [...by.values()].sort((a, b) => a.who.localeCompare(b.who));
}

function EveryoneTable({ units }: { units: string[] }) {
  const api = useApi();
  const lists = useQueries({
    queries: units.map((id) => ({ queryKey: ['org', 'members', id], queryFn: async () => readData(await api.GET('/org/units/{id}/members', { params: { path: { id } } })) })),
  });
  if (lists.some((q) => q.isPending)) return <Skeleton lines={3} />;
  const failed = lists.find((q) => q.isError);
  if (failed) return <ErrorState error={failed.error} />;
  const rows = listEveryone(lists.map((q) => q.data?.items ?? []));
  const columns: Column<PersonRoles>[] = [
    { key: 'who', header: 'Person', render: (r) => r.who },
    { key: 'roles', header: 'Roles, and the unit each comes from', render: (r) => r.roles.join('; ') },
  ];
  return (
    <>
      <DataTable caption="Everyone in your reach" columns={columns} rows={rows} rowKey={(r) => r.who} empty="Nobody has a role here yet." />
      <p className="muted">A role on a unit also holds on every unit below it. Pick one unit to change a role.</p>
    </>
  );
}

export function MembersTab() {
  const units = useUnits();
  const [picked, setPicked] = useState('');
  if (units.isPending) return <Skeleton lines={3} />;
  if (units.isError) return <EmptyState title="No organization yet" text="Run the move to a root unit on this stage first." />;
  const reach = units.data.items.filter((u) => u.inReach);
  const unit = picked || reach[0]?.id;
  if (!unit) return <EmptyState title="No role yet" text="An admin of a unit can give you a role. Until then you see no unit." />;
  return (
    <Card title="Members">
      <p className="muted">Roles held above this unit show where they come from. A change holds on the person&apos;s next request, within 60 seconds. No sign-out is needed.</p>
      <label className="field">Unit
        <select value={unit} onChange={(e) => setPicked(e.target.value)}><option value={EVERYONE}>Everyone in your reach</option>{reach.map((u) => <option key={u.id} value={u.id}>{u.path.length > 1 ? `${'· '.repeat(u.depth - 1)}${u.name}` : u.name}</option>)}</select>
      </label>
      {unit === EVERYONE ? <EveryoneTable units={reach.map((u) => u.id)} /> : <MemberTable unit={unit} />}
    </Card>
  );
}
