import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { createAppState } from '../demo/apps';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { expectNoSeriousIssues } from '../test/a11y';
import { API, renderApp, server, useMockServer } from '../test/render';
import { describeInstall } from './AppsPage';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('the Apps page shows each app with an icon, category, install state and users', async () => {
  const { container } = renderApp('/apps?tab=all');
  expect(await screen.findByRole('heading', { name: 'Apps' })).toBeInTheDocument();
  const list = await screen.findByRole('list', { name: 'Apps' });
  const catalog = within(list).getByRole('listitem', { name: 'catalog-fill' });
  expect(catalog).toHaveTextContent('Templates');
  expect(catalog).toHaveTextContent('Installed. Used by Catalog fill.');
  const slack = within(list).getByRole('listitem', { name: 'slack-ask' });
  expect(slack).toHaveTextContent('Ask people');
  expect(slack).toHaveTextContent('Not installed');
  expect(catalog.querySelector('.avatar svg')).not.toBeNull();
  expect(within(list).getByRole('listitem', { name: 'anomaly-watch' })).toHaveTextContent('Cost per run: About $0.05 per run');
  await expectNoSeriousIssues(container);
});

test('the Apps page groups apps by the question they answer, with a coming-soon pack and no install there', async () => {
  const { container } = renderApp('/apps');
  const payments = await screen.findByRole('region', { name: 'Stop suspicious payments' });
  expect(payments).toHaveTextContent('Which payments should wait until the account holder confirms them?');
  expect(payments).toHaveTextContent('CEAP does not score credit');
  expect(within(payments).getByRole('listitem', { name: 'anomaly-watch' })).toBeInTheDocument();
  const soon = screen.getByRole('region', { name: 'Know your best and most at-risk customers' });
  expect(within(soon).getByRole('heading', { name: 'Know your best and most at-risk customers (coming soon)' })).toBeInTheDocument();
  expect(within(soon).queryByRole('listitem')).toBeNull();
  expect(within(soon).queryByRole('button')).toBeNull();
  await userEvent.click(screen.getByRole('tab', { name: 'All apps' }));
  expect(await screen.findByRole('list', { name: 'Apps' })).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('an empty catalog and a failed read both say so', async () => {
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ items: [] })));
  renderApp('/apps');
  expect(await screen.findByText('The catalog has no apps.')).toBeInTheDocument();
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ code: 'internal', message: 'catalog down', details: [] }, { status: 500 })));
  renderApp('/apps');
  expect(await screen.findByRole('alert')).toHaveTextContent('catalog down');
});

test('install asks in a dialog with the permissions, then installs', async () => {
  renderApp('/apps/slack-ask');
  const panel = await screen.findByRole('region', { name: 'Install' });
  expect(screen.getByRole('list', { name: 'Permissions' })).toHaveTextContent('Talks to these internet sites: slack.com.');
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  const dialog = screen.getByRole('dialog', { name: 'Install Slack ask?' });
  expect(within(dialog).getByRole('list', { name: 'Permissions' })).toHaveTextContent('ceap/test/app/slack-ask/');
  await userEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }));
  expect(screen.queryByRole('dialog')).toBeNull();
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
  expect(await screen.findByText(/^Installed by demo@example.com/)).toBeInTheDocument();
  expect(screen.getByText('App installed.')).toBeInTheDocument();
});

test('secret settings are write-only: the value is sent and never shown', async () => {
  let sent: unknown;
  server.use(...buildDemoHandlers(API, { ...createDemoState(), apps: createAppState(['slack-ask']) }));
  server.use(http.put(`${API}/apps/:id/config`, async ({ request }) => {
    sent = await request.clone().json();
  }));
  renderApp('/apps/slack-ask');
  const secret = await screen.findByLabelText('Bot token (secret, not set)');
  expect(secret).toHaveAttribute('type', 'password');
  await userEvent.type(secret, 'xoxb-planted');
  await userEvent.type(screen.getByLabelText('Channel'), '#ops');
  await userEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  expect(await screen.findByLabelText('Bot token (secret, set)')).toHaveValue('');
  expect(sent).toEqual({ values: { channel: '#ops' }, secrets: { bot_token: 'xoxb-planted' } });
  expect(document.body.textContent).not.toContain('xoxb-planted');
});

test('a declarative app has no settings and an external app shows its signing key once', async () => {
  renderApp('/apps/catalog-fill');
  expect(await screen.findByText('This app has no settings.')).toBeInTheDocument();
  expect(screen.getAllByRole('list', { name: 'Permissions' })[0]).toHaveTextContent('Needs no extra access');
  server.use(http.post(`${API}/apps/:id/install`, () => HttpResponse.json({ appId: 'fraud-check', version: '1', registryVersion: 1, installedBy: 'x', installedAt: 'now', signingKey: 'key-once' })));
  renderApp('/apps/fraud-check');
  const panel = await screen.findByRole('region', { name: 'Install' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
  expect(await screen.findByText('key-once')).toBeInTheDocument();
});

test('uninstall asks first, then turns the app off in every program', async () => {
  const state = createDemoState();
  state.apps.enables['catalog-fill'] = [{ appId: 'catalog-fill', enabledBy: 'demo@example.com', enabledAt: 'now' }];
  server.use(...buildDemoHandlers(API, state));
  renderApp('/apps/catalog-fill');
  const panel = await screen.findByRole('region', { name: 'Uninstall' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Uninstall' }));
  const dialog = screen.getByRole('dialog', { name: 'Uninstall Catalog fill?' });
  expect(dialog).toHaveTextContent(/turned off in every program/);
  await userEvent.click(within(dialog).getByRole('button', { name: 'Uninstall' }));
  expect(await screen.findByRole('region', { name: 'Install' })).toBeInTheDocument();
  expect(state.apps.enables['catalog-fill']).toEqual([]);
});

test('a refused write shows the plain reason', async () => {
  server.use(http.post(`${API}/apps/:id/install`, () => HttpResponse.json({ code: 'not_an_approver', message: 'only members of the approvers group may install apps', details: [] }, { status: 403 })));
  renderApp('/apps/data-fix');
  const panel = await screen.findByRole('region', { name: 'Install' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Install' }));
  expect(await within(panel).findByRole('alert')).toHaveTextContent('Only approvers can do this. Ask an approver.');
});

test('an unknown app shows the error, and install text', async () => {
  renderApp('/apps/none');
  expect(await screen.findByRole('alert')).toHaveTextContent('app not found');
  const app = { id: 'a', version: '1', publisher: 'p', summary: 's', runtime: 'declarative' as const, provides: { templates: [], channels: [], methods: [], connectors: [], models: [], panels: [] } };
  expect(describeInstall(app, ['catalog-fill-full'])).toBe('Not installed. Catalog fill full came from it earlier and still works.');
  expect(describeInstall(app, [])).toBe('Not installed.');
});

test('a default app says it was installed by default', async () => {
  renderApp('/apps?tab=all');
  const card = (await screen.findByRole('link', { name: /Data insights/ })).closest('li, article, div') as HTMLElement;
  expect(card).toHaveTextContent('Installed by default');
  renderApp('/apps/data-insights');
  expect((await screen.findAllByText('Installed by default')).length).toBeGreaterThan(0);
});

test('a Lambda app install shows installing, polls, then shows it installed', async () => {
  let reads = 0;
  const base = { id: 'slack-ask', version: '1.0.0', publisher: 'ceap', summary: 'Ask in Slack.', contract: 1, runtime: 'lambda', provides: { templates: [], channels: [], methods: [], connectors: [], models: [], panels: [] }, permissions: [], config: [], manifestYaml: '' };
  server.use(http.get(`${API}/apps/slack-ask`, () => {
    reads++;
    const status = reads < 2 ? 'installing' : 'installed';
    return HttpResponse.json({ ...base, installed: { appId: 'slack-ask', version: '1.0.0', registryVersion: 1, installedBy: 'ann', installedAt: '2026-12-13T10:00:00Z', status } });
  }));
  renderApp('/apps/slack-ask', { config: { pollMs: 20 } });
  expect(await screen.findByText(/^Installing\./)).toBeInTheDocument();
  expect(await screen.findByText(/^Installed by ann/)).toBeInTheDocument();
});

test('a failed install says which step failed and offers to try again', async () => {
  const base = { id: 'slack-ask', version: '1.0.0', publisher: 'ceap', summary: 'Ask in Slack.', contract: 1, runtime: 'lambda', provides: { templates: [], channels: [], methods: [], connectors: [], models: [], panels: [] }, permissions: [], config: [], manifestYaml: '' };
  server.use(http.get(`${API}/apps/slack-ask`, () => HttpResponse.json({ ...base, installed: { appId: 'slack-ask', version: '1.0.0', registryVersion: 0, installedBy: '', installedAt: '2026-12-13T10:00:00Z', status: 'failed', failedStep: 'createStack', reason: 'no role' } })));
  renderApp('/apps/slack-ask');
  expect(await screen.findByText(/Install failed at step createStack: no role\. Everything it created was removed/)).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Install' })).toBeInTheDocument();
});
