import { screen, within } from '@testing-library/react';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { nameKind } from './DatasetQuestions';

useMockServer();
beforeEach(() => {
  localStorage.clear();
  server.use(...buildDemoHandlers(API, createDemoState()));
});

test('the overview shows questions mined from the data, with the SQL behind them', async () => {
  const { container } = renderApp('/data/online_retail_full');
  const card = (await screen.findByRole('heading', { name: 'Questions CEAP asked about this data' })).closest('section') as HTMLElement;
  expect(await within(card).findByText(/United Kingdom/, { selector: 'h3' })).toBeInTheDocument();
  expect(within(card).getByText(/It read online_retail_full v\d+ and ran 1 queries/)).toBeInTheDocument();
  expect(within(card).getAllByText('SQL behind this answer').length).toBeGreaterThan(0);
  await expectNoSeriousIssues(container);
});

test('fact kinds have plain names', () => {
  expect(nameKind('skew')).toBe('Few hold most');
  expect(nameKind('new_kind')).toBe('new_kind');
});
