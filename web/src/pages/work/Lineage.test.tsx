import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { LineageStrip } from './Lineage';

test('a lineage with sources in another unit says how many it left out', () => {
  const lineage = { model: 'late@olist_orders', otherUnitSources: 2, nodes: [{ kind: 'model', id: 'late@1', label: 'late, version 1', link: '/data/olist_orders/brain' }] };
  render(<MemoryRouter><LineageStrip lineage={lineage} /></MemoryRouter>);
  expect(screen.getByText('2 sources in another unit.')).toBeInTheDocument();
});
