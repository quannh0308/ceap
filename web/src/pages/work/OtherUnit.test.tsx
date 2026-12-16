import { render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { LineageStrip } from './Lineage';
import { PinnedText } from './MemoPage';

test('a lineage with sources in another unit says how many it left out', () => {
  const lineage = { model: 'late@olist_orders', otherUnitSources: 2, nodes: [{ kind: 'model', id: 'late@1', label: 'late, version 1', link: '/data/olist_orders/brain' }] };
  render(<MemoryRouter><LineageStrip lineage={lineage} /></MemoryRouter>);
  expect(screen.getByText('2 sources in another unit.')).toBeInTheDocument();
});

test('a memo number whose source is in another unit shows its value and no source button', () => {
  const numbers = [{ pin: 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', label: 'open orders', value: 52, unit: 'count', text: '52', otherUnit: true }, { pin: 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', label: 'late', value: 3, unit: 'count', text: '3' }];
  render(<MemoryRouter><PinnedText text={`{pin:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa} open, {pin:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb} late`} numbers={numbers} /></MemoryRouter>);
  expect(screen.getByText('(source in another unit)')).toBeInTheDocument();
  expect(screen.getAllByRole('button')).toHaveLength(1);
});
