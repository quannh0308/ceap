import { lazy, Suspense } from 'react';
import type { components } from '../api/schema';
import { count } from '../lib/format';
import { Card, Skeleton } from '../ui/Surfaces';

type Tiers = components['schemas']['ValueTiers'];

const TierChart = lazy(() => import('./TierChart'));

export function ValueTiersCard({ tiers }: { tiers: Tiers }) {
  const acted = tiers.tiers.filter((t) => t.title && t.customers > 0);
  return (
    <Card title="Customers by value">
      <p className="muted">{`${count(tiers.customers)} customers, put in tiers by rules on ${tiers.amount.replace(/_/g, ' ')} and time. CEAP picks the customers; your campaign tool contacts them.`}</p>
      <Suspense fallback={<Skeleton label="Loading chart" />}><TierChart tiers={tiers.tiers} /></Suspense>
      {acted.length > 0 && (
        <ul className="plain-list" aria-label="Ready-made programs for tiers">
          {acted.map((t) => <li key={t.tier}>{`${t.title}: ${count(t.customers)} customers`}</li>)}
        </ul>
      )}
    </Card>
  );
}
