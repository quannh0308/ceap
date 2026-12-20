import { useQueries } from '@tanstack/react-query';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import { readableName } from '../lib/words';
import { useObjectOwner, type ObjectOwner } from '../pages/org/orgQueries';

type Kind = 'dataset' | 'program' | 'model' | 'memo' | 'report';

export function describeSteward(kind: Kind, o: ObjectOwner): string {
  if (kind !== 'dataset') return '';
  return o.steward ? ` Steward: ${o.stewardEmail ?? o.steward}.` : ' No steward named yet.';
}

export function ownerPath(o: ObjectOwner): string {
  return (o.unitPath ?? [o.unitName]).join(' › ');
}

export function OwnerLine({ kind, id, label }: { kind: Kind; id: string; label?: string }) {
  const owner = useObjectOwner(kind, id);
  if (!owner.data) return null;
  const o = owner.data;
  if (o.found === false) return <p className="owner-line muted">{kind === 'dataset' ? 'No team owns this data in CEAP yet. The role you read as does not make you its owner.' : 'No team owns this in CEAP yet.'}</p>;
  return (
    <p className="owner-line muted">
      {label ? `${label} is owned by ` : 'Owned by '}<strong>{ownerPath(o)}</strong>.{describeSteward(kind, o)}
    </p>
  );
}

export function describeOwners(owners: { id: string; owner: ObjectOwner }[]): string | undefined {
  const byUnit = new Map<string, string[]>();
  for (const { id, owner } of owners) byUnit.set(owner.unitName, [...(byUnit.get(owner.unitName) ?? []), readableName(id)]);
  if (byUnit.size < 2) return undefined;
  const parts = [...byUnit].map(([unit, ids]) => `${unit} owns ${ids.join(', ')}`);
  return `The tables in this family have different owners: ${parts.join('; ')}.`;
}

function useOwners(tables: string[]): { id: string; owner: ObjectOwner }[] {
  const api = useApi();
  const owners = useQueries({
    queries: tables.map((id) => ({
      queryKey: ['owner', 'dataset', id],
      queryFn: async () => readData(await api.GET('/objects/{kind}/{id}/owner', { params: { path: { kind: 'dataset', id } } })),
      retry: false,
      staleTime: 60_000,
    })),
  });
  return tables.flatMap((id, i) => { const o = owners[i].data; return o ? [{ id, owner: o }] : []; });
}

export function FamilyOwners({ tables }: { tables: string[] }) {
  const text = describeOwners(useOwners(tables));
  return text ? <p className="owner-line muted">{text}</p> : null;
}

export function describeUses(own: ObjectOwner, owners: { id: string; owner: ObjectOwner }[]): string | undefined {
  const others = owners.filter((o) => o.owner.unit !== own.unit);
  if (others.length === 0) return undefined;
  const byUnit = new Map<string, string[]>();
  for (const { id, owner } of others) byUnit.set(owner.unitName, [...(byUnit.get(owner.unitName) ?? []), readableName(id)]);
  return `Uses data owned by ${[...byUnit].map(([unit, ids]) => `${unit} (${ids.join(', ')})`).join(' and ')}.`;
}

export function UsesLine({ kind, id, tables }: { kind: Kind; id: string; tables: string[] }) {
  const own = useObjectOwner(kind, id).data;
  const owners = useOwners(tables);
  const text = own ? describeUses(own, owners) : undefined;
  return text ? <p className="owner-line muted">{text}</p> : null;
}
