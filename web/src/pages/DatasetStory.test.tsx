import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { HttpResponse, http } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { buildDemoInsights, retailFullInsights } from '../demo/insights';
import { DRAFT_KEY } from '../lib/draft';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { buildHealthOption, nameFinding } from '../ui/chartOptions';
import { findGrowthItems } from './Attention';
import { describeTrend } from './DatasetStory';

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

test('the dataset overview opens with the story and the data health card', async () => {
  const { container } = renderApp('/data/online_retail_full/details/tables');
  const about = (await screen.findByRole('heading', { name: 'About this data' })).closest('section') as HTMLElement;
  expect(about).toHaveTextContent('1,067,371 lines from Dec 2009 to Dec 2011');
  const uses = within(within(about).getByRole('list', { name: 'Good for' })).getAllByRole('listitem');
  expect(uses.map((u) => u.textContent)).toEqual([
    'Fill the 4,382 missing descriptions from other rows with the same stock code (catalog-fill).',
    'Send the 5 rows with a negative price to the owner of the data to fix (data-fix).',
  ]);
  expect(about).not.toHaveTextContent('.;');
  expect(about).toHaveTextContent('4,382 product lines have no description.');
  expect(about).toHaveTextContent('(243,007) has no customer');
  const health = (await screen.findByRole('heading', { name: 'Data health' })).closest('section') as HTMLElement;
  const rows = within(within(health).getByRole('list', { name: 'Top issues' })).getAllByRole('listitem');
  expect(rows).toHaveLength(3);
  expect(health).toHaveTextContent('7 of 14 checks found rows to look at, most rows first. The 3 with the most rows; Quality lists all 7.');
  expect(rows[0]).toHaveTextContent('22.8% of all rows, found by a built-in check');
  expect(rows[2]).toHaveTextContent('2.2% of all rows');
  expect(within(health).queryByRole('button', { name: 'Fix it with a program' })).not.toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'every issue on Quality' })).toHaveAttribute('href', '/data/online_retail_full/quality');
  expect(screen.getByRole('link', { name: 'each column, its charts and sample values in Columns and checks' })).toHaveAttribute('href', '/data/online_retail_full/details/columns?table=online_retail_full');
  expect(await within(health).findByRole('table')).toHaveTextContent('Rows affected per finding');
  expect(screen.queryByRole('heading', { name: 'Sample values' })).not.toBeInTheDocument();
  expect(screen.queryByRole('table', { name: 'Filled and empty values per column' })).not.toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('quality offers fix it with a program once, for issues its list does not cover', async () => {
  renderApp('/data/online_retail_full/quality');
  const more = (await screen.findByRole('heading', { name: 'More fixes CEAP can run' })).closest('section') as HTMLElement;
  expect(more).toHaveTextContent('Auto-fill');
  expect(more).toHaveTextContent('CEAP can fill about 86% of these from other rows of the same stock code.');
  const buttons = within(more).getAllByRole('button', { name: 'Fix it with a program' });
  await userEvent.click(buttons[0]);
  expect(JSON.parse(localStorage.getItem(DRAFT_KEY) ?? '{}')).toEqual({ step: 1, datasetId: 'online_retail_full', template: 'catalog-fill' });
});

test('a dataset with no checks run shows no story', async () => {
  renderApp('/data/online_retail/details/tables');
  await screen.findByRole('heading', { name: 'What this data is' });
  expect(screen.queryByRole('heading', { name: 'About this data' })).not.toBeInTheDocument();
});

test('a version whose checks did not run says so and why', async () => {
  server.use(http.get(`${API}/datasets/:id/insights`, () => HttpResponse.json({ ...buildDemoInsights('online_retail', 1), checksSkipped: 'the checks did not run: Glue.ConcurrentRunsExceededException' })));
  renderApp('/data/online_retail/details/tables');
  const health = (await screen.findByRole('heading', { name: 'Data health' })).closest('section') as HTMLElement;
  expect(health).toHaveTextContent('The checks did not run: Glue.ConcurrentRunsExceededException.');
  expect(health).toHaveTextContent('Nothing here says this version is healthy.');
});

test('each step that did not run is listed with its reason, and checks are not called passed', async () => {
  const skipped = [{ step: 'checks', reason: 'the checks did not run: timed out after 30 minutes' }, { step: 'anomaly check', reason: 'the anomaly check did not run: timed out after 30 minutes' }];
  server.use(http.get(`${API}/datasets/:id/insights`, () => HttpResponse.json({ ...buildDemoInsights('online_retail', 1), checksSkipped: skipped[1].reason, skipped })));
  renderApp('/data/online_retail/details/tables');
  const health = (await screen.findByRole('heading', { name: 'Data health' })).closest('section') as HTMLElement;
  const list = within(health).getByRole('list', { name: 'Steps that did not run' });
  expect(within(list).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['The checks did not run: timed out after 30 minutes.', 'The anomaly check did not run: timed out after 30 minutes.']);
  expect(health).not.toHaveTextContent('checks pass');
});

test('describeTrend says which way the count moved', () => {
  const f = retailFullInsights.findings[0];
  expect(describeTrend({ ...f, previous: null })).toBe('');
  expect(describeTrend({ ...f, previous: 100 })).toBe('up from 100');
  expect(describeTrend({ ...f, previous: 300_000 })).toBe('down from 300,000');
  expect(describeTrend({ ...f, previous: f.failing })).toBe('same as before');
});

test('a finding that grew by more than half becomes an attention item', () => {
  const [a, b] = retailFullInsights.findings;
  const items = findGrowthItems([{ ...retailFullInsights, findings: [{ ...a, previous: 100_000 }, { ...b, previous: 40_000 }] }]);
  expect(items).toHaveLength(1);
  expect(items[0].text).toContain('up from 100,000');
  expect(items[0].to).toBe('/data/online_retail_full');
});

test('the health chart lists the findings by rows affected', () => {
  const option = buildHealthOption(retailFullInsights.findings, { accent: '#000', muted: '#111', track: '#222', text: '#333', strong: '#444', line: '#555', tooltip: '#666', onTooltip: '#777' });
  const series = (option.series as { data: number[] }[])[0];
  expect(series.data[series.data.length - 1]).toBe(243_007);
  expect(nameFinding(retailFullInsights.findings[0])).toBe('no customer');
  expect(nameFinding(retailFullInsights.findings[1])).toBe('unusual days');
  expect(nameFinding({ ...retailFullInsights.findings[1], kind: 'fresh' })).toBe('stale invoice date');
  expect(nameFinding({ ...retailFullInsights.findings[1], kind: 'other' as never })).toBe('other invoice date');
  const tooltip = option.tooltip as { valueFormatter: (v: unknown) => string };
  expect(tooltip.valueFormatter(1200)).toBe('1,200 rows');
});
