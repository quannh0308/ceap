import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { FindingsCard, type ModelFindings } from './FindingsCard';
import { toLanes } from './Understood';

const item = (n: number) => ({ finder: 'segments' as const, text: `Finding ${n}.`, chip: 'Groups, stable 0.9', link: 'models/segments' });

test('the card shows at most four findings, each with its chip and a link to its evidence', () => {
  const findings: ModelFindings = { id: 'nyc_yellow', items: [1, 2, 3, 4, 5].map(item), skipped: [] };
  render(<MemoryRouter><FindingsCard id="nyc_yellow" findings={findings} /></MemoryRouter>);
  const card = screen.getByRole('region', { name: 'What the models found' });
  const rows = within(card).getAllByRole('listitem');
  expect(rows).toHaveLength(4);
  expect(rows[0]).toHaveTextContent('Finding 1.Groups, stable 0.9Evidence');
  expect(within(rows[0]).getByRole('link', { name: 'Evidence' })).toHaveAttribute('href', '/data/nyc_yellow/models/segments');
});

test('a finder the brief already shows leaves the card through hide', () => {
  const findings: ModelFindings = { id: 'x', items: [item(1), { ...item(2), finder: 'forecast' as const }], skipped: [] };
  render(<MemoryRouter><FindingsCard id="x" findings={findings} hide={['segments']} /></MemoryRouter>);
  const rows = within(screen.getByRole('region', { name: 'What the models found' })).getAllByRole('listitem');
  expect(rows).toHaveLength(1);
  expect(rows[0]).toHaveTextContent('Finding 2.');
});

test('no findings draws no card', () => {
  const { container } = render(<MemoryRouter><FindingsCard id="x" findings={{ id: 'x', items: [], skipped: [] }} /></MemoryRouter>);
  expect(container).toBeEmptyDOMElement();
});

test('on the Summary picture a run line shows on hover or focus; the engineer view shows it always', () => {
  const lanes = [{ name: 'Your data', cards: [{ id: 't:a', icon: 'document', title: 'A', line: 'l', dashed: false, run: { auto: true, trigger: 'On each load', next: 'Your next load' } }] }];
  const customer = toLanes('a', lanes, false)[0].cards[0].extra;
  const engineer = toLanes('a', lanes, true)[0].cards[0].extra;
  const { container: c1 } = render(<MemoryRouter>{customer}</MemoryRouter>);
  const { container: c2 } = render(<MemoryRouter>{engineer}</MemoryRouter>);
  expect(c1.querySelector('.cd-run')).toHaveClass('cd-run-hover');
  expect(c2.querySelector('.cd-run')).not.toHaveClass('cd-run-hover');
  expect(c1.querySelector('a')).toHaveAttribute('href', '/data/a/pipeline');
});
