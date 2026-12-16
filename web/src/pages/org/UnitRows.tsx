import { Link } from 'react-router-dom';
import { count, money } from '../../lib/format';
import { withUnit } from '../../lib/unit';
import { Card } from '../../ui/Surfaces';
import { useOpenSource } from '../work/SourcePanel';
import { namesOf, topInReach, useOrgTree, type Unit, type UnitRollup } from './orgQueries';

type Figure = Exclude<keyof UnitRollup, 'pins'>;

const COLUMNS: { key: Figure; label: string }[] = [
  { key: 'datasets', label: 'Datasets' },
  { key: 'rows', label: 'Rows' },
  { key: 'attention', label: 'Models in attention' },
  { key: 'memosWaiting', label: 'Memos waiting' },
  { key: 'spendUsd', label: 'Spend this month' },
];

export function formatFigure(key: Figure, value: number): string {
  return key === 'spendUsd' ? money(value) : count(value);
}

export function RollupValue({ rollup, figure, of }: { rollup: UnitRollup; figure: Figure; of: string }) {
  const open = useOpenSource();
  const text = formatFigure(figure, rollup[figure]);
  const pin = rollup.pins[figure];
  if (!pin) return <span>{text}</span>;
  return <button type="button" className="pin-value" onClick={() => open(pin)} aria-label={`${text} ${figure === 'spendUsd' ? 'spent this month by' : `${figure} of`} ${of}: show the source`}>{text}</button>;
}

export function pickRows(units: Unit[], picked: Unit): Unit[] {
  const children = units.filter((u) => u.parent === picked.id && u.inReach && u.rollup);
  return children.length > 0 ? children : [picked];
}

const SINGULAR: Partial<Record<Figure, string>> = { datasets: 'dataset', rows: 'row', memosWaiting: 'memo waiting' };

export function figureWord(key: Figure, label: string, value: number): string {
  return value === 1 && SINGULAR[key] ? SINGULAR[key] : label.toLowerCase();
}

export function ownPart(picked: UnitRollup, children: UnitRollup[]): Record<Figure, number> {
  const out = {} as Record<Figure, number>;
  for (const c of COLUMNS) out[c.key] = picked[c.key] - children.reduce((n, r) => n + r[c.key], 0);
  out.spendUsd = Math.max(0, Math.round(out.spendUsd * 100) / 100);
  return out;
}

function OwnRow({ unit, rollup, children }: { unit: Unit; rollup: UnitRollup; children: UnitRollup[] }) {
  const own = ownPart(rollup, children);
  return (
    <tr>
      <td data-l="Unit">{unit.name} itself <span className="muted">not in a unit below</span></td>
      {COLUMNS.map((c) => <td key={c.key} data-l={c.label} className="num">{formatFigure(c.key, own[c.key])}</td>)}
    </tr>
  );
}

export function UnitRows({ unit }: { unit?: string }) {
  const tree = useOrgTree();
  const units = tree.data?.items ?? [];
  const picked = units.find((u) => u.id === unit && u.inReach) ?? topInReach(units)[0];
  if (!picked?.rollup) return null;
  const rows = pickRows(units, picked);
  return (
    <Card title={namesOf(units, picked).join(' › ')} variant="elevated">
      <ul className="leader-numbers">
        {COLUMNS.slice(0, 4).map((c) => (
          <li key={c.key}><span className="leader-number"><RollupValue rollup={picked.rollup!} figure={c.key} of={picked.name} /></span><span className="muted">{figureWord(c.key, c.label, picked.rollup![c.key])}</span></li>
        ))}
      </ul>
      <table className="stack">
        <caption className="visually-hidden">Numbers by unit</caption>
        <thead><tr><th>Unit</th>{COLUMNS.map((c) => <th key={c.key} className="num">{c.label}</th>)}</tr></thead>
        <tbody>
          {rows[0] !== picked && <OwnRow unit={picked} rollup={picked.rollup} children={rows.map((u) => u.rollup!)} />}
          {rows.map((u) => (
            <tr key={u.id}>
              <td data-l="Unit"><Link to={withUnit('/', u.id)}>{u.name}</Link> <span className="muted">{u.kind}</span></td>
              {COLUMNS.map((c) => <td key={c.key} data-l={c.label} className="num"><RollupValue rollup={u.rollup!} figure={c.key} of={u.name} /></td>)}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="muted">Each number adds up the unit and every unit below it. The first row is the part the unit owns itself. Click a number to see how CEAP added it up.</p>
    </Card>
  );
}
