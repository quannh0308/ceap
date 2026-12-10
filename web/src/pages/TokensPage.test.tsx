import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../demo/handlers';
import { API, renderApp, server, useMockServer } from '../test/render';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API)));

test('creates a token, shows the secret once and lists it without the secret', async () => {
  renderApp('/tokens');
  await userEvent.type(screen.getByLabelText('Program'), 'review-request');
  await userEvent.click(screen.getByLabelText('start_run'));
  await userEvent.type(screen.getByLabelText('Label'), 'nightly');
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }));
  expect(await screen.findByRole('status')).toHaveTextContent('ceap_at_tk_demo1.demo-secret-shown-once');
  const list = await screen.findByRole('list', { name: 'Tokens' });
  expect(await screen.findByText(/nightly for review-request: approve_run, start_run, 1 uses left/)).toBeInTheDocument();
  expect(list.textContent).not.toContain('ceap_at_');
});

test('revokes a token', async () => {
  renderApp('/tokens');
  await userEvent.type(screen.getByLabelText('Program'), 'review-request');
  await userEvent.type(screen.getByLabelText('Label'), 'bot');
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }));
  await userEvent.click(await screen.findByRole('button', { name: 'Revoke bot' }));
  expect(await screen.findByText(/\(revoked\)/)).toBeInTheDocument();
});

test('a non-approver sees the 403 reason', async () => {
  server.use(http.post(`${API}/tokens`, () => HttpResponse.json({ code: 'not_an_approver', message: 'the program names approvers and the caller is not one of them', details: [] }, { status: 403 })));
  renderApp('/tokens');
  await userEvent.type(screen.getByLabelText('Program'), 'x');
  await userEvent.click(screen.getByLabelText('approve_run'));
  await userEvent.click(screen.getByRole('button', { name: 'Create token' }));
  expect(await screen.findByRole('alert')).toHaveTextContent('not one of them');
});
