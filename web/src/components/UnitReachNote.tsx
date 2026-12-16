import { Link, useLocation } from 'react-router-dom';
import { inReach, useAskedUnit, withUnit } from '../lib/unit';
import { hasChildren, useMyUnits } from '../pages/org/orgQueries';
import { Banner } from '../ui/Surfaces';

export function UnitReachNote() {
  const asked = useAskedUnit();
  const units = useMyUnits().data?.units;
  const { pathname } = useLocation();
  if (!units || inReach(units, asked)) return null;
  const mine = units.filter((u) => u.inReach);
  return (
    <Banner tone="warning" icon="info">
      The unit you picked or linked is outside your reach, so this page shows everything in your reach instead.
      {mine.length > 0 && <> Units in your reach:{' '}
        {mine.map((u, i) => <span key={u.id}>{i > 0 && ', '}<Link to={withUnit(pathname, u.id)}>{hasChildren(units, u.id) ? `All of ${u.name}` : u.name}</Link></span>)}.</>}
    </Banner>
  );
}
