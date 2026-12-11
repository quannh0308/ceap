import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { API, renderApp, server, useMockServer } from '../test/render';
import { fakePkceDeps } from '../auth/fakes';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('shows the stage from GET /health when signed in', async () => {
  server.use(http.get(`${API}/health`, () => HttpResponse.json({ status: 'ok', stage: 'dev', version: 'abc1234' })));
  renderApp('/');
  expect(await screen.findByText('dev')).toBeInTheDocument();
  expect(screen.getByText('abc1234')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Sign out' })).toBeInTheDocument();
});

test('shows the error when health fails', async () => {
  server.use(http.get(`${API}/health`, () => HttpResponse.json({ code: 'unauthorized', message: 'token expired' }, { status: 401 })));
  renderApp('/');
  expect(await screen.findByRole('alert')).toHaveTextContent('token expired');
});

test('signed-out users go to the hosted UI', async () => {
  const deps = fakePkceDeps();
  renderApp('/', { token: null, deps });
  await userEvent.click(screen.getByRole('button', { name: 'Sign in' }));
  await vi.waitFor(() => expect(deps.navigated[0]).toContain('https://auth.test/oauth2/authorize'));
});

test('sign out forgets the token', async () => {
  server.use(http.get(`${API}/health`, () => HttpResponse.json({ status: 'ok', stage: 'dev', version: 'v' })));
  renderApp('/');
  await userEvent.click(await screen.findByRole('button', { name: 'Sign out' }));
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
});

test('demo mode shows the banner and needs no sign-in', async () => {
  server.use(http.get(`${API}/health`, () => HttpResponse.json({ status: 'ok', stage: 'demo', version: 'v' })));
  renderApp('/', { token: null, config: { demo: true } });
  expect(screen.getByText('Demo data')).toBeInTheDocument();
  expect(await screen.findByText('demo')).toBeInTheDocument();
});

test('a fresh deployment has only stage 1 done and points at the upload', async () => {
  server.use(http.get(`${API}/datasets`, () => HttpResponse.json({ items: [] })), http.get(`${API}/programs`, () => HttpResponse.json({ items: [] })));
  renderApp('/');
  const next = await screen.findByRole('region', { name: 'Next step' });
  expect(next).toHaveTextContent('Next: connect your data');
  expect(screen.getByRole('link', { name: 'Upload a dataset' })).toHaveAttribute('href', '/datasets/new');
  expect(screen.getByRole('list', { name: 'Progress' })).toHaveTextContent('1. Deploy: done');
  expect(screen.getByRole('navigation', { name: 'Onboarding stages' }).querySelectorAll('a')).toHaveLength(8);
});

test('datasets with a proposed schema make stage 3 next', async () => {
  renderApp('/');
  const next = await screen.findByRole('region', { name: 'Next step' });
  expect(next).toHaveTextContent('Next: confirm what the columns mean');
  expect(screen.getByRole('link', { name: 'Confirm the columns' })).toHaveAttribute('href', '/datasets/olist_orders');
  expect(screen.getByRole('list', { name: 'Progress' })).toHaveTextContent('2. Connect data: done');
});

test('a seeded demo with a confirmed dataset shows every stage done', async () => {
  const state = seedDemoRuns(createDemoState());
  state.datasets.online_retail.schema.status = 'CONFIRMED';
  server.use(...buildDemoHandlers(API, state));
  renderApp('/');
  expect(await screen.findByText('All 8 stages are done')).toBeInTheDocument();
  expect(screen.getByRole('list', { name: 'Progress' })).not.toHaveTextContent('not done');
});
