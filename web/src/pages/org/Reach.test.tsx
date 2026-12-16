import { render, screen } from '@testing-library/react';
import { describeOwners, describeUses } from '../../components/OwnerLine';
import { ApiError } from '../../api/result';
import { pickLive, sharedWords, type Grant } from '../../lib/shared';
import { ErrorState } from '../../ui/Surfaces';
import { formatPinned } from '../work/SourcePanel';
import { listEveryone } from './Members';
import { ownPart } from './UnitRows';
import type { ObjectOwner } from './orgQueries';

const owner = (unit: string, unitName: string): ObjectOwner => ({ kind: 'dataset', id: 'x', unit, unitName });

test('a spend pin reads as money', () => {
  expect(formatPinned(0.13, 'usd')).toBe('$0.13');
});

test('a family page says when its tables have different owners', () => {
  const same = [{ id: 'a', owner: owner('u_root', 'Example Group') }, { id: 'b', owner: owner('u_root', 'Example Group') }];
  expect(describeOwners(same)).toBeUndefined();
  const mixed = [...same, { id: 'olist_order_reviews', owner: owner('u_care', 'Customer care') }];
  expect(describeOwners(mixed)).toBe('The tables in this family have different owners: Example Group owns A, B; Customer care owns Olist order reviews.');
  expect(describeUses(owner('u_root', 'Example Group'), mixed)).toBe('Uses data owned by Customer care (Olist order reviews).');
});

test('a missing object or one outside the reach says both, with no retry', () => {
  render(<ErrorState error={new ApiError('not found', 404, 'not_found')} onRetry={() => undefined} />);
  expect(screen.getByRole('alert')).toHaveTextContent('or it belongs to a unit outside your reach. If you expect to see it, ask an admin of that unit for a grant.');
  expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
});

test('a grant received reads as shared, and an ended grant does not count', () => {
  const g: Grant = { kind: 'dataset', id: 'paysim', unit: 'u_care', unitName: 'Customer care', ownerUnitName: 'Fraud', level: 'read', joinHashed: false, expires: '2026-12-19T06:40:55Z', expiresSoon: true };
  expect(sharedWords(g)).toBe('Shared by Fraud, read only, until 2026-12-19');
  const now = Date.parse('2026-12-16T10:00:00Z');
  const grants = [{ ...g, ownerUnit: 'u_fraud' }, { ...g, id: 'old', ownerUnit: 'u_fraud', expires: '2026-12-01T00:00:00Z' }];
  expect([...pickLive(grants, 'dataset', now, new Set(['u_care'])).keys()]).toEqual(['paysim']);
  expect(pickLive(grants, 'dataset', now, new Set(['u_care', 'u_fraud'])).size).toBe(0);
});

test('Everyone lists each person with each role and its unit', () => {
  const m = (sub: string, unitName: string, role: 'admin' | 'scientist', inherited = false) => ({ sub, email: `${sub}@example.com`, unit: unitName, unitName, role, inherited });
  const rows = listEveryone([[m('root', 'Example Group', 'admin')], [m('root', 'Example Group', 'admin', true), m('sci', 'Customer care', 'admin')], [m('sci', 'Orders and delivery', 'scientist')]]);
  expect(rows).toEqual([{ who: 'root@example.com', roles: ['admin on Example Group'] }, { who: 'sci@example.com', roles: ['admin on Customer care', 'scientist on Orders and delivery'] }]);
});

test('the own row of a unit is its total less its child units', () => {
  const r = (datasets: number, rows: number, spendUsd: number) => ({ members: 0, datasets, rows, models: 0, attention: 0, memosWaiting: 0, spendUsd, pins: {} as never });
  expect(ownPart(r(8, 453707, 0.13), [r(1, 5000, 0.01), r(1, 99224, 0)])).toMatchObject({ datasets: 6, rows: 349483, spendUsd: 0.12 });
});
