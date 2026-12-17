import { render, screen } from '@testing-library/react';
import { SampleNote } from './DatasetColumns';
import type { ColumnProfile } from './schemaForm';

const base: ColumnProfile = { name: 'fare', type: 'double', rowCount: 99_435_446, nullCount: 0, nonNullCount: 99_435_446, distinctCount: 4_000, min: '0', max: '500', mean: 11.2, topValues: [], masked: false };

test('a big version says its top values and charts are estimates from the sample, once', () => {
  const note = 'Top values and charts are estimates from a 998,894 row sample; a share near 50% is within 0.05 points.';
  render(<SampleNote columns={[{ ...base, estimateNote: note }, { ...base, name: 'tip', estimateNote: note }]} />);
  expect(screen.getAllByText(note)).toHaveLength(1);
});

test('an exact profile shows no note', () => {
  const { container } = render(<SampleNote columns={[base]} />);
  expect(container).toBeEmptyDOMElement();
});
