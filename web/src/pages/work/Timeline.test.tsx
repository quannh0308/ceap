import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoTimeline } from '../../demo/timeline';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describeTook } from './Timeline';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API)));

test('the Pipeline tab says how long CEAP took on its own from the upload to understood, step by step', async () => {
  const { container } = renderApp('/data/olist_orders/pipeline');
  const card = await screen.findByRole('region', { name: 'From upload to understood' });
  expect(card).toHaveTextContent('From upload to understood: 39 min');
  await userEvent.click(within(card).getByText(/Each step of version/));
  const accept = within(card).getByRole('row', { name: /Accept the reading/ });
  expect(accept).toHaveTextContent('CEAP, on its own');
  expect(accept).toHaveTextContent('at once');
  expect(within(card).getByRole('row', { name: /Load the rows/ })).toHaveTextContent('3 min');
  await expectNoSeriousIssues(container);
});

test('a reading that waits for a person says so in plain words', async () => {
  const waiting = { ...buildDemoTimeline('olist_orders', 1), state: 'waiting' as const, words: 'Waiting for a person, 12 min after the upload: confirm the columns' };
  server.use(http.get(`${API}/datasets/:id/timeline`, () => HttpResponse.json(waiting)));
  renderApp('/data/olist_orders/pipeline');
  const card = await screen.findByRole('region', { name: 'From upload to understood' });
  expect(card).toHaveTextContent('Waiting for a person, 12 min after the upload');
  expect(within(card).getByText('Waits for a person')).toBeInTheDocument();
});

test('describeTook reads a running step as so far and a waiting one as no time', () => {
  const base = buildDemoTimeline('x', 1).steps[1];
  expect(describeTook({ ...base, state: 'running', seconds: 125 })).toBe('2 min so far');
  expect(describeTook({ ...base, state: 'waiting' })).toBe('');
});
