import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { useSetUnit, useUnit } from '../lib/unit';
import { hasChildren, namesOf, topInReach, useMyUnits, type Unit } from '../pages/org/orgQueries';
import { Button } from '../ui/Button';
import { Icon } from '../ui/Icon';

function closeOnEscape(e: KeyboardEvent<HTMLDivElement>, onClose: () => void) {
  if (e.key === 'Escape') onClose();
}

function PickList({ units, current, onPick }: { units: Unit[]; current: string; onPick: (u: Unit) => void }) {
  const [filter, setFilter] = useState('');
  const box = useRef<HTMLInputElement>(null);
  useEffect(() => box.current?.focus(), []);
  const words = filter.trim().toLowerCase();
  const shown = units.filter((u) => u.inReach && (!words || u.name.toLowerCase().includes(words)));
  return (
    <>
      <label className="field">Filter units<input ref={box} value={filter} onChange={(e) => setFilter(e.target.value)} placeholder="Type a unit name" /></label>
      <ul className="unit-pick-list" aria-label="Units in your reach">
        {shown.map((u) => (
          <li key={u.id} style={{ paddingLeft: `${(u.depth - 1) * 16}px` }}>
            <button type="button" className="unit-pick-item" aria-current={u.id === current ? 'true' : undefined} onClick={() => onPick(u)}>
              {hasChildren(units, u.id) ? `All of ${u.name}` : u.name}
              <span className="muted"> {u.kind}</span>
            </button>
          </li>
        ))}
        {shown.length === 0 && <li className="muted">No unit in your reach has that name.</li>}
      </ul>
      <p className="muted">Only units in your reach show here. The pick filters Home, Data, Models and Reports to that unit and every unit below it. The link keeps the pick.</p>
    </>
  );
}

export function UnitPicker() {
  const me = useMyUnits();
  const unit = useUnit();
  const setUnit = useSetUnit();
  const [open, setOpen] = useState(false);
  const units = me.data?.units ?? [];
  const tops = topInReach(units);
  if (tops.length === 0) return null;
  const current = units.find((u) => u.id === unit && u.inReach) ?? tops[0];
  const path = namesOf(units, current);
  const pick = (u: Unit) => {
    setUnit(tops.length === 1 && u.id === tops[0].id ? undefined : u.id);
    setOpen(false);
  };
  return (
    <>
      <button type="button" className="unit-picker" aria-haspopup="dialog" aria-expanded={open} onClick={() => setOpen(true)} title={path.join(' > ')}
        aria-label={`Unit: ${path.join(' > ')}. Pick another unit`}>
        <Icon name="apps" size={18} />
        <span className="unit-picker-path">{path.join(' › ')}</span>
        <span className="unit-picker-last">{current.name}</span>
      </button>
      {open && createPortal(
        <div className="scrim unit-scrim" onClick={() => setOpen(false)}>
          <div role="dialog" aria-modal="true" aria-labelledby="unit-pick-title" className="unit-sheet" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => closeOnEscape(e, () => setOpen(false))}>
            <div className="unit-sheet-head">
              <h2 id="unit-pick-title">Pick a unit</h2>
              <Button variant="text" onClick={() => setOpen(false)}>Close</Button>
            </div>
            <PickList units={units} current={current.id} onPick={pick} />
          </div>
        </div>,
        document.body,
      )}
    </>
  );
}
