import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { ValueTiersCard } from './ValueTiers';

describe('ValueTiersCard', () => {
  it('says who picks and who contacts, and lists the tier programs', async () => {
    render(<ValueTiersCard tiers={{ amount: 'amount', customers: 5000, tiers: [
      { tier: 'top', label: 'Top customers (top 5% by spend)', customers: 251, template: 'customer-value-reward', title: 'Reward top customers' },
      { tier: 'dormant', label: 'Dormant', customers: 0, template: 'customer-value-dormant', title: 'Wake up dormant customers' },
      { tier: 'new', label: 'New', customers: 30 },
    ] }} />);
    expect(screen.getByText(/5,000 customers, put in tiers by rules on amount/)).toBeTruthy();
    expect(screen.getByText('Reward top customers: 251 customers')).toBeTruthy();
    expect(screen.queryByText(/Wake up dormant/)).toBeNull();
    expect(await screen.findByRole('table', { name: 'Customers per value tier' }, { timeout: 5000 })).toBeTruthy();
  });
});
