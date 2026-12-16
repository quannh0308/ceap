import { useObjectOwner, type ObjectOwner } from '../pages/org/orgQueries';

type Kind = 'dataset' | 'program' | 'model' | 'memo' | 'report';

export function describeSteward(kind: Kind, o: ObjectOwner): string {
  if (kind !== 'dataset') return '';
  return o.steward ? ` Steward: ${o.stewardEmail ?? o.steward}.` : ' No steward named yet.';
}

export function OwnerLine({ kind, id }: { kind: Kind; id: string }) {
  const owner = useObjectOwner(kind, id);
  if (!owner.data) return null;
  const o = owner.data;
  return (
    <p className="owner-line muted">
      Owned by <strong>{(o.unitPath ?? [o.unitName]).join(' › ')}</strong>.{describeSteward(kind, o)}
    </p>
  );
}
