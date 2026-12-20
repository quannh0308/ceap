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

test('on the Summary picture every card says its last and next run; outside data links to its own page; sets draw no arrows', () => {
  const run = { auto: true, trigger: 'On each load', next: 'Your next load' };
  const lanes = [
    { name: 'Your data', cards: [{ id: 't:a', icon: 'document', title: 'A', line: 'l', dashed: false, run }, { id: 's:weather', icon: 'document', title: 'W', line: 'l', dashed: false, link: '#story' }, { id: 's:holidays', icon: 'document', title: 'H', line: 'l', dashed: false, link: '#story' }] },
    { name: 'What CEAP read', cards: [{ id: 'c:cube', icon: 'glue', title: 'C', line: 'l', dashed: false, link: '#story' }, { id: 'c:quality', icon: 'glue', title: 'Q', line: 'l', dashed: false, link: 'quality' }] },
    { name: 'What CEAP proposes', cards: [{ id: 'p:count', icon: 'glue', title: 'P', line: 'l', dashed: false }] },
  ];
  const drawn = toLanes('a', lanes, false, new Set(['weather']));
  const { container } = render(<MemoryRouter>{drawn[0].cards[0].extra}</MemoryRouter>);
  expect(container.querySelector('.cd-run')).not.toHaveClass('cd-run-hover');
  expect(container.querySelector('a')).toHaveAttribute('href', '/data/a/pipeline');
  expect(drawn[0].cards[1].link).toBe('/data/weather');
  expect(drawn[0].cards[2].link).toBe('/data/a/details/tables');
  expect(drawn.map((l) => l.unordered)).toEqual([false, true, false]);
});
