import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { expectNoSeriousIssues } from '../test/a11y';
import { CARD_GAP, CARD_WIDTH, CardDiagram, DiagramLegend, LINE_WRAP, THREE_A_LINE, TITLE_WRAP, TWO_A_LINE, cardsPerLine } from './CardDiagram';

const root = join(__dirname, '../../..');

test('the layout constants match the W and SUB_WRAP lines of docs/figures/build.py', () => {
  const lines = readFileSync(join(root, 'docs/figures/build.py'), 'utf8').split('\n');
  const line = (start: string) => lines.find((l) => l.startsWith(start)) ?? '';
  const [names61, values61] = line('W, ').split('=').map((s) => s.split(',').map((x) => x.trim()));
  const [names62, values62] = line('SUB_WRAP, ').split('=').map((s) => s.split(',').map((x) => x.trim()));
  const read = (names: string[], values: string[], name: string) => Number(values[names.indexOf(name)]);
  expect(read(names61, values61, 'W')).toBe(CARD_WIDTH);
  expect(read(names61, values61, 'GAP')).toBe(CARD_GAP);
  expect(read(names62, values62, 'SUB_WRAP')).toBe(LINE_WRAP);
  expect(read(names62, values62, 'TITLE_WRAP')).toBe(TITLE_WRAP);
});

test('the stylesheet breaks lines at the widths the constants give', () => {
  const css = readFileSync(join(root, 'web/src/styles/app.css'), 'utf8');
  expect([THREE_A_LINE, TWO_A_LINE]).toEqual([790, 508]);
  expect(css).toContain(`@container (min-width: ${TWO_A_LINE}px)`);
  expect(css).toContain(`@container (min-width: ${THREE_A_LINE}px)`);
  expect(css).toContain(`grid-template-columns: repeat(3, ${CARD_WIDTH}px)`);
  expect(css).toContain(`column-gap: ${CARD_GAP}px`);
});

test.each([[1000, 3], [790, 3], [789, 2], [508, 2], [507, 1], [390, 1]])('a container %i px wide holds %i cards a line', (width, n) => {
  expect(cardsPerLine(width)).toBe(n);
});

const lanes = [
  { name: 'Your data', cards: [{ id: 'a', icon: 'document', title: 'Taxi rides 2011-2016', line: '962,681,221 rides', link: '/data/x/details/tables' }, { id: 'b', icon: 'chart', title: 'Zone and hour summary', line: 'Built from 962,681,221 rides' }] },
  { name: 'What CEAP proposes', cards: [{ id: 'c', icon: 'chat', title: '3 actions', line: 'In Actions', badge: 'PERSON' as const, dashed: true }] },
];

test('lanes are labelled ordered lists, icons are hidden from screen readers, and a card links', async () => {
  const { container } = render(<MemoryRouter><CardDiagram label="What CEAP understood" lanes={lanes} /><DiagramLegend /></MemoryRouter>);
  const data = screen.getByRole('region', { name: 'Your data' });
  expect(within(data).getByRole('list').tagName).toBe('OL');
  expect(within(data).getAllByRole('listitem')).toHaveLength(2);
  expect(within(data).getByRole('link', { name: /Taxi rides 2011-2016/ })).toHaveAttribute('href', '/data/x/details/tables');
  expect(container.querySelectorAll('.cd-icon[aria-hidden="true"]')).toHaveLength(3);
  expect(container.querySelector('.cd-dashed')).toHaveTextContent('3 actions');
  expect(screen.getByRole('list', { name: 'Legend' })).toHaveTextContent('PERSON');
  await expectNoSeriousIssues(container);
});

test('plain draws the same lists with no grid class', () => {
  const { container } = render(<MemoryRouter><CardDiagram label="x" lanes={lanes} plain /></MemoryRouter>);
  expect(container.querySelector('.card-diagram')).toHaveClass('cd-plain');
  expect(screen.getAllByRole('listitem')).toHaveLength(3);
});
