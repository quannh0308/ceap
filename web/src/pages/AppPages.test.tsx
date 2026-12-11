import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { createAppState } from '../demo/apps';
import { buildDemoHandlers, createDemoState } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('the App Store lists the catalog with how each app runs and its install state', async () => {
  renderApp('/apps');
  expect(await screen.findByRole('heading', { name: 'App Store' })).toBeInTheDocument();
  const table = await screen.findByRole('table', { name: 'Apps' });
  const catalog = within(table).getByRole('link', { name: 'catalog-fill' }).closest('tr') as HTMLElement;
  expect(catalog).toHaveTextContent('Installed');
  expect(catalog).toHaveTextContent('Program templates: catalog-fill');
  const slack = within(table).getByRole('link', { name: 'slack-ask' }).closest('tr') as HTMLElement;
  expect(slack).toHaveTextContent('Runs its own function in your account');
  expect(slack).toHaveTextContent('Not installed');
  expect(screen.getByRole('navigation', { name: 'Main' })).toHaveTextContent('App Store');
});

test('an empty catalog and a failed read both say so', async () => {
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ items: [] })));
  renderApp('/apps');
  expect(await screen.findByText('The catalog has no apps.')).toBeInTheDocument();
  server.use(http.get(`${API}/apps`, () => HttpResponse.json({ code: 'internal', message: 'catalog down', details: [] }, { status: 500 })));
  renderApp('/apps');
  expect(await screen.findByRole('alert')).toHaveTextContent('catalog down');
});

test('install shows the permissions and installs only after the confirm', async () => {
  renderApp('/apps/slack-ask');
  const panel = await screen.findByRole('region', { name: 'Install' });
  expect(screen.getByRole('list', { name: 'Permissions' })).toHaveTextContent('Calls these internet hosts: slack.com.');
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  expect(within(panel).getByText('Installing slack-ask gives it this access in this stage:')).toBeInTheDocument();
  expect(within(panel).getByRole('list', { name: 'Permissions' })).toHaveTextContent('Reads its own secrets, stored under ceap/test/app/slack-ask/.');
  await userEvent.click(within(panel).getByRole('button', { name: 'Cancel' }));
  expect(within(panel).queryByRole('button', { name: 'Confirm install' })).toBeNull();
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(panel).getByRole('button', { name: 'Confirm install' }));
  expect(await screen.findByText(/^Installed by demo@example.com/)).toBeInTheDocument();
});

test('secret settings are write-only: the value is sent and never shown', async () => {
  let sent: unknown;
  server.use(...buildDemoHandlers(API, { ...createDemoState(), apps: createAppState(['slack-ask']) }));
  server.use(http.put(`${API}/apps/:id/config`, async ({ request }) => {
    sent = await request.clone().json();
  }));
  renderApp('/apps/slack-ask');
  const secret = await screen.findByLabelText('bot_token (secret, write-only, not set)');
  expect(secret).toHaveAttribute('type', 'password');
  await userEvent.type(secret, 'xoxb-planted');
  await userEvent.type(screen.getByLabelText('channel'), '#ops');
  await userEvent.click(screen.getByRole('button', { name: 'Save settings' }));
  expect(await screen.findByLabelText('bot_token (secret, write-only, set)')).toHaveValue('');
  expect(sent).toEqual({ values: { channel: '#ops' }, secrets: { bot_token: 'xoxb-planted' } });
  expect(document.body.textContent).not.toContain('xoxb-planted');
  expect(screen.getByLabelText('channel')).toHaveValue('#ops');
});

test('a declarative app has no settings and an external app shows its signing key once', async () => {
  renderApp('/apps/catalog-fill');
  expect(await screen.findByText('This app has no settings.')).toBeInTheDocument();
  expect(screen.getByRole('list', { name: 'Permissions' })).toHaveTextContent('Needs no extra access');
  server.use(http.post(`${API}/apps/:id/install`, () => HttpResponse.json({ appId: 'fraud-check', version: '1', registryVersion: 1, installedBy: 'x', installedAt: 'now', signingKey: 'key-once' })));
  renderApp('/apps/fraud-check');
  const panels = await screen.findAllByRole('region', { name: 'Install' });
  await userEvent.click(within(panels[0]).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(panels[0]).getByRole('button', { name: 'Confirm install' }));
  expect(await screen.findByText('key-once')).toBeInTheDocument();
});

test('uninstall asks first, then disables the app in every program', async () => {
  const state = createDemoState();
  state.apps.enables['catalog-fill'] = [{ appId: 'catalog-fill', enabledBy: 'demo@example.com', enabledAt: 'now' }];
  server.use(...buildDemoHandlers(API, state));
  renderApp('/apps/catalog-fill');
  const panel = await screen.findByRole('region', { name: 'Uninstall' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Uninstall' }));
  expect(within(panel).getByText(/disables catalog-fill in every program/)).toBeInTheDocument();
  await userEvent.click(within(panel).getByRole('button', { name: 'Confirm uninstall' }));
  expect(await screen.findByRole('region', { name: 'Install' })).toBeInTheDocument();
  expect(state.apps.enables['catalog-fill']).toEqual([]);
});

test('a refused write shows the reason', async () => {
  server.use(http.post(`${API}/apps/:id/install`, () => HttpResponse.json({ code: 'not_an_approver', message: 'only members of the approvers group may install apps', details: [] }, { status: 403 })));
  renderApp('/apps/data-fix');
  const panel = await screen.findByRole('region', { name: 'Install' });
  await userEvent.click(within(panel).getByRole('button', { name: 'Install' }));
  await userEvent.click(within(panel).getByRole('button', { name: 'Confirm install' }));
  expect(await within(panel).findByRole('alert')).toHaveTextContent('approvers group');
  server.use(http.delete(`${API}/apps/:id/install`, () => HttpResponse.json({ code: 'not_an_approver', message: 'not an approver', details: [] }, { status: 403 })));
  renderApp('/apps/catalog-fill');
  const uninstall = await screen.findByRole('region', { name: 'Uninstall' });
  await userEvent.click(within(uninstall).getByRole('button', { name: 'Uninstall' }));
  await userEvent.click(within(uninstall).getByRole('button', { name: 'Confirm uninstall' }));
  expect(await within(uninstall).findByRole('alert')).toHaveTextContent('not an approver');
});

test('an unknown app shows the error', async () => {
  renderApp('/apps/none');
  expect(await screen.findByRole('alert')).toHaveTextContent('app not found');
});

test('the program page enables and disables installed apps', async () => {
  renderApp('/programs/catalog-fill/actions');
  const card = await screen.findByRole('region', { name: 'Apps for this program' });
  expect(await within(card).findByText('No app is enabled for catalog-fill.')).toBeInTheDocument();
  const select = within(card).getByLabelText('Installed app');
  expect(within(select).queryByRole('option', { name: 'slack-ask' })).toBeNull();
  await userEvent.selectOptions(select, 'catalog-fill');
  await userEvent.click(within(card).getByRole('button', { name: 'Enable' }));
  expect(await within(card).findByRole('button', { name: 'Disable catalog-fill' })).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Disable catalog-fill' }));
  expect(await within(card).findByText('No app is enabled for catalog-fill.')).toBeInTheDocument();
});

test('an enable error shows and all-enabled points to the App Store', async () => {
  const state = createDemoState();
  state.apps = createAppState(['catalog-fill']);
  state.apps.enables['catalog-fill'] = [{ appId: 'catalog-fill', enabledBy: 'demo@example.com', enabledAt: 'now' }];
  server.use(...buildDemoHandlers(API, state));
  server.use(http.delete(`${API}/programs/:id/apps/:appId`, () => HttpResponse.json({ code: 'not_an_approver', message: 'not an approver', details: [] }, { status: 403 })));
  renderApp('/programs/catalog-fill/actions');
  const card = await screen.findByRole('region', { name: 'Apps for this program' });
  expect(await within(card).findByText(/Every installed app is enabled/)).toBeInTheDocument();
  await userEvent.click(within(card).getByRole('button', { name: 'Disable catalog-fill' }));
  expect(await within(card).findByRole('alert')).toHaveTextContent('not an approver');
});

test('the goal page offers only templates of installed apps', async () => {
  renderApp('/programs/new');
  const select = screen.getByLabelText('Template');
  expect(await within(select).findByRole('option', { name: 'catalog-fill' })).toBeInTheDocument();
  expect(within(select).getByRole('option', { name: 'review-request' })).toBeInTheDocument();
  expect(within(select).queryByRole('option', { name: 'fraud-check' })).toBeNull();
  expect(screen.getByText(/Templates come from installed apps/)).toBeInTheDocument();
});

test('with no app installed the goal page points to the App Store', async () => {
  server.use(...buildDemoHandlers(API, { ...createDemoState(), apps: createAppState([]) }));
  renderApp('/programs/new');
  expect(await screen.findByText(/No installed app offers a template yet/)).toBeInTheDocument();
});
