import { fireEvent, screen, within } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { DEMO_MODEL_VIEW } from '../../demo/modelView';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { CHART_CARDS, CONFUSION_CARD, SALIENCY_CARD } from '../../components/charts/fixtures';
import type { ModelRow } from './docQueries';
import { modelLink, sortModels } from './ModelsPage';
import { CHART_NOT_RECORDED } from './ModelViewPage';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('a model page says what it predicts, its verdict against its baseline, the gains charts and every block in order', async () => {
  const { container } = renderApp('/models/review-writer@olist_orders');
  expect(await screen.findByRole('heading', { level: 1, name: 'Review writer' })).toBeInTheDocument();
  expect(screen.getByText(/The buyer writes a review with text · Predicts a yes or no · for each of the orders/)).toBeInTheDocument();
  expect(screen.getByText('Beats its baseline')).toBeInTheDocument();
  expect(screen.getByText(/It ranks 58 of 100 pairs the right way round; the simple rule/)).toBeInTheDocument();
  expect(screen.getByRole('figure', { name: /the model 58 of 100/ })).toBeInTheDocument();
  expect(await screen.findByText(/In the 10% of rows it ranks highest, the model finds/)).toBeInTheDocument();
  expect(screen.getByRole('table', { name: 'Gains, ROC and precision at each share of rows picked' })).toBeInTheDocument();
  const titles = [...container.querySelectorAll('.card h2, .card h3')].map((h) => h.textContent);
  expect(titles).toEqual(['How good it is', 'Where it is used', 'The chart for this kind of model', 'What drives it', 'Examples', 'Versions', 'Health', 'Where it came from']);
  expect(screen.getByText(/CEAP shows counts only, never who/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('the versions compare two versions side by side by their gate result', async () => {
  renderApp('/models/review-writer@olist_orders');
  await screen.findByRole('heading', { level: 1, name: 'Review writer' });
  const pickers = screen.getAllByRole('combobox');
  fireEvent.change(pickers[0], { target: { value: '2' } });
  fireEvent.change(pickers[1], { target: { value: '1' } });
  const table = screen.getByText('Result').closest('table')!;
  expect(within(table).getByText('Promoted')).toBeInTheDocument();
  expect(within(table).getByText('Refused')).toBeInTheDocument();
  expect(within(table).getByText('Refused: top-10% gain < 10%.')).toBeInTheDocument();
});

test('a page with no recorded chart or drivers draws none and names what is missing with why', async () => {
  server.use(http.get(`${API}/models/:name/view`, () => HttpResponse.json({ ref: 'x@f', title: 'X', kind: 'forecast', verdict: { state: 'loses', text: 'It does no better than the baseline.' },
    absent: [{ block: 'chart', reason: 'This run recorded no backtest path.' }, { block: 'drivers', reason: 'A forecast records no feature weights yet.' }] })));
  const { container } = renderApp('/models/x@f');
  expect(await screen.findByText('Loses to its baseline')).toBeInTheDocument();
  expect(container.querySelector('.chart')).toBeNull();
  expect(screen.getByText('This run recorded no backtest path.')).toBeInTheDocument();
  expect(screen.getByText('A forecast records no feature weights yet.')).toBeInTheDocument();
});

test('the list sorts by verdict with losses first and links each row to its page', () => {
  const row = (ref: string, verdictState?: ModelRow['verdictState']) => ({ ref, name: ref, path: 'learned', outcome: '', verdict: '', decider: 'model', atStake: { text: '', unit: '' },
    trust: { trusted: true, flags: [] }, health: { state: 'healthy', reason: '' }, link: '', verdictState }) as ModelRow;
  const sorted = sortModels([row('a', 'beats'), row('b', 'loses'), row('c'), row('d', 'even')], 'verdict');
  expect(sorted.map((r) => r.ref)).toEqual(['b', 'd', 'a', 'c']);
  expect(modelLink(row('recipe:x'))).toBe('/models/recipe%3Ax');
});

test('the Models page shows the verdict chip and folds test and hidden models away', async () => {
  server.use(http.get(`${API}/models`, () => HttpResponse.json({ items: [
    { ref: 'a@f', name: 'Alpha', path: 'learned', family: 'f', outcome: 'o', verdict: 'v', decider: 'model', atStake: { text: 's', unit: 'u' }, trust: { trusted: true, flags: [] },
      health: { state: 'healthy', reason: '' }, link: '/data/f/brain', verdictState: 'loses', kind: 'forecast', purpose: 'It forecasts rides, for each of the zone-hours', used: 0 },
    { ref: 'recipe:t', name: 'Trial', path: 'learned', family: 'f', outcome: 'o', verdict: 'v', decider: 'model', atStake: { text: 's', unit: 'u' }, trust: { trusted: true, flags: [] },
      health: { state: 'healthy', reason: '' }, link: '/data/f/recipes/t', folded: true, foldReason: 'its recipe is test work' },
  ] })));
  renderApp('/models');
  expect(await screen.findByRole('link', { name: 'Alpha' })).toHaveAttribute('href', '/models/a%40f');
  expect(screen.getAllByText('Loses to its baseline').length).toBeGreaterThan(0);
  expect(screen.getByText('It forecasts rides, for each of the zone-hours')).toBeInTheDocument();
  expect(screen.getByText('Test and hidden models (1)')).toBeInTheDocument();
  expect(screen.getByText('Trial: folded because its recipe is test work.')).toBeInTheDocument();
  expect(DEMO_MODEL_VIEW.checks).toEqual([]);
});

test.each(CHART_CARDS.map((c) => [c.chart.kind, c] as const))('a %s card draws its chart on the same model page', async (_kind, card) => {
  server.use(http.get(`${API}/models/:name/view`, () => HttpResponse.json(card)));
  const { container } = renderApp(`/models/${encodeURIComponent(card.ref)}`);
  expect(await screen.findByRole('heading', { level: 1, name: card.title })).toBeInTheDocument();
  const chart = screen.getByRole('heading', { name: 'The chart for this kind of model' }).closest('.card') as HTMLElement;
  expect(within(chart).getByText('Drawn from the judge step test rows.')).toBeInTheDocument();
  expect(chart.querySelector('.confusion, .saliency, .clips')).not.toBeNull();
  await expectNoSeriousIssues(container);
});

test('a second recorded chart draws under the first in the same card', async () => {
  server.use(http.get(`${API}/models/:name/view`, () => HttpResponse.json({ ...CONFUSION_CARD, charts: [SALIENCY_CARD.chart] })));
  const { container } = renderApp('/models/x%40f');
  expect(await screen.findByText(/The most common mistake reads beta as alpha/)).toBeInTheDocument();
  expect(container.querySelectorAll('.model-chart')).toHaveLength(2);
  expect(container.querySelector('.saliency')).not.toBeNull();
});

test.each(['confusion', 'saliency', 'clip_frames', 'segments'])('a %s chart with no recorded data says not recorded and names no source', async (kind) => {
  server.use(http.get(`${API}/models/:name/view`, () => HttpResponse.json({ ...CONFUSION_CARD, chart: { kind, source: 'the judge step test rows' } })));
  renderApp('/models/x%40f');
  expect(await screen.findByText(CHART_NOT_RECORDED)).toBeInTheDocument();
  expect(screen.queryByText('Drawn from the judge step test rows.')).not.toBeInTheDocument();
});
