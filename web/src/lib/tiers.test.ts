import { describe, expect, it } from 'vitest';
import { pickTemplates } from './tiers';

const tiers = {
  amount: 'amount',
  customers: 100,
  tiers: [
    { tier: 'top' as const, label: 'Top', customers: 5, template: 'customer-value-reward', title: 'Reward top customers' },
    { tier: 'at_risk' as const, label: 'At risk', customers: 2, template: 'customer-value', title: 'Win back at-risk customers' },
    { tier: 'new' as const, label: 'New', customers: 9 },
  ],
};

describe('pickTemplates', () => {
  it('hides customer-value templates on data without tiers', () => {
    expect(pickTemplates(['catalog-fill', 'customer-value']).map((c) => c.name)).toEqual(['catalog-fill']);
  });
  it('puts the tier templates first with their counts', () => {
    const got = pickTemplates(['catalog-fill', 'customer-value', 'customer-value-reward', 'customer-value-dormant'], tiers);
    expect(got.map((c) => c.name)).toEqual(['customer-value', 'customer-value-reward', 'catalog-fill']);
    expect(got[0]).toEqual({ name: 'customer-value', title: 'Win back at-risk customers', note: '2 customers in this data. Hands the list to your campaign tool every week.' });
  });
});
