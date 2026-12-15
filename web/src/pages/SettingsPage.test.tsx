import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { seedDemoRuns } from '../demo/runs';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeModel } from './ModelCard';

useMockServer();

beforeEach(() => server.use(...buildDemoHandlers(API, seedDemoRuns(createDemoState()))));

test('one navigation with six places, More for the phone, and settings in the top bar', async () => {
  const { container } = renderApp('/settings');
  const nav = screen.getByRole('navigation', { name: 'Main' });
  expect(within(nav).getAllByRole('link').map((a) => a.getAttribute('href'))).toEqual(['/', '/data', '/models', '/programs', '/reports', '/apps']);
  expect(within(nav).getByRole('link', { name: 'Reports' }).className).toContain('nav-extra');
  await userEvent.click(within(nav).getByRole('button', { name: 'More' }));
  expect(within(screen.getByRole('menu', { name: 'More places' })).getAllByRole('menuitem').map((a) => a.textContent?.trim())).toEqual(['Reports', 'Apps', 'Settings']);
  expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings');
  expect(screen.queryByText(/Stage \d/)).not.toBeInTheDocument();
  expect(await screen.findByText(/An AI agent can read your programs/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('models explain themselves and offer Train now only with outcomes', async () => {
  renderApp('/models');
  const card = await screen.findByRole('region', { name: 'response-propensity' });
  expect(card).toHaveTextContent('Finds 12% more successes at the same budget than the model it replaced');
  const learned = within(card).getByRole('link', { name: 'What CEAP learned' });
  expect(learned.getAttribute('href')).toMatch(/^\/data\/[a-z_]+\/brain$/);
  expect(screen.getByRole('region', { name: 'Program models' })).toBeInTheDocument();
  await userEvent.click(await within(card).findByRole('button', { name: 'Train now' }));
  expect(await screen.findByText(/Training started/)).toBeInTheDocument();
  server.use(http.get(`${API}/programs/review-request/runs`, () => HttpResponse.json({ items: [] })));
  renderApp('/models');
  expect((await screen.findAllByText(/Train now appears once this program has outcomes/)).length).toBeGreaterThan(0);
  expect(describeModel(null, 'answered')[1]).toMatch(/not in use yet/);
  expect(describeModel({ name: 'm', program: 'p', versions: [], champion: { version: 1, status: 'champion', trainedAt: '', metrics: { k: 1, valueAtBudget: 1, championValue: 1, lift: -0.1, precisionAtK: 0, auc: 0 } } }, 'x')[1]).toMatch(/does not beat/);
});

test('agent access lists tokens and creates one with plain choices', async () => {
  renderApp('/tokens');
  expect(await screen.findByText(/An AI agent can read your programs/)).toBeInTheDocument();
  expect(await screen.findByText('No agent token yet.')).toBeInTheDocument();
  const form = screen.getByRole('form', { name: 'Create an agent token' });
  await within(form).findByRole('option', { name: 'Review request' });
  await userEvent.selectOptions(within(form).getByLabelText('Program'), 'review-request');
  await userEvent.click(within(form).getByLabelText('Start a real run'));
  await userEvent.type(within(form).getByLabelText(/Name, so you recognise it/), 'nightly');
  await userEvent.click(within(form).getByRole('button', { name: 'Create token' }));
  expect(await screen.findByText(/shown only once/)).toHaveTextContent('ceap_at_tk_demo1');
  const row = await screen.findByRole('rowheader', { name: 'nightly' });
  expect(row.closest('tr')).toHaveTextContent('Approve a run, Start a real run');
  await userEvent.click(screen.getByRole('button', { name: 'Revoke nightly' }));
  expect(await screen.findByText('Revoked')).toBeInTheDocument();
});

test('about shows the stage and version, and old paths redirect', async () => {
  renderApp('/settings/about');
  expect(await screen.findByText('Working')).toBeInTheDocument();
  expect(screen.getByText('demo', { selector: 'dd' })).toBeInTheDocument();
  expect(await screen.findByRole('row', { name: /Loop 2, 2 Shadow inference/ })).toHaveTextContent('Not built yet');
  renderApp('/settings/models');
  expect((await screen.findAllByRole('heading', { level: 1, name: 'Models' })).length).toBeGreaterThan(0);
});

test('signed out shows the welcome page with the promise, steps, proof, packs and both actions', async () => {
  renderApp('/', { token: null });
  expect(screen.getByRole('heading', { level: 1, name: /finds what is wrong or missing in your customer data/ })).toBeInTheDocument();
  expect(screen.getByText('In your own AWS account.')).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: '1. Understand your data' })).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: '3. Prove it worked' })).toBeInTheDocument();
  expect(screen.getByText(/1,016 of 1,036 product descriptions/)).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Know your best and most at-risk customers' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Sign in' })).toBeInTheDocument();
  expect(screen.getByRole('link', { name: 'Try the demo' })).toHaveAttribute('href', 'https://github.com/quannh0308/ceap#try-it');
  expect(screen.getAllByRole('link', { name: 'Source' })).toHaveLength(9);
});
