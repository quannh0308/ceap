import type { components } from '../../api/schema';

type Unit = components['schemas']['Unit'];

export function UnitPick({ units, value, onChange, label = 'Unit' }: { units: Unit[]; value: string; onChange: (id: string) => void; label?: string }) {
  return (
    <label className="field">{label}
      <select value={value} onChange={(e) => onChange(e.target.value)}>
        {units.map((u) => <option key={u.id} value={u.id}>{`${'· '.repeat(u.depth - 1)}${u.name}`}</option>)}
      </select>
    </label>
  );
}

export function usd(v: number | undefined): string {
  return v === undefined ? 'no limit' : `${v.toFixed(2)} USD`;
}

export function day(iso: string): string {
  return iso.slice(0, 10);
}
