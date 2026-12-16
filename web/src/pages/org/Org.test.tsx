import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { createOrgState } from '../../demo/org';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

function useOrgAs(me: string) {
  const state = createDemoState();
  state.org = createOrgState(me);
  server.use(...buildDemoHandlers(API, state));
  return state;
}

test('Tree shows every unit with its kind and member count to an admin of the organization', async () => {
  useOrgAs('linh');
  const { container } = renderApp('/settings/organization');
  const tree = await screen.findByRole('list', { name: 'Units' });
  const rows = within(tree).getAllByRole('listitem');
  expect(rows.map((r) => r.querySelector('.org-unit-name')?.textContent)).toEqual(['Example Group', 'Retail', 'Orders and delivery', 'Customer care', 'Payments', 'Fraud']);
  expect(rows[3]).toHaveTextContent('team');
  expect(rows[3]).toHaveTextContent('2 members here, you: admin');
  expect(await screen.findByText(/Access checks: Log\./)).toBeInTheDocument();
  expect(screen.getByText(/would have refused 12 calls, most often GetDataBrain \(7\), ListDatasets \(5\)\./)).toBeInTheDocument();
  await userEvent.type(screen.getByLabelText('Name'), 'Returns');
  await userEvent.click(screen.getByRole('button', { name: 'Add the unit' }));
  expect(await within(tree).findByText('Returns')).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('Tree shows a team admin the units above as names only and no sibling team', async () => {
  useOrgAs('mai');
  renderApp('/settings/organization?tab=tree');
  const tree = await screen.findByRole('list', { name: 'Units' });
  const rows = within(tree).getAllByRole('listitem');
  expect(rows).toHaveLength(3);
  expect(rows[0]).toHaveTextContent('Example Group');
  expect(rows[0]).toHaveTextContent('Above your reach: name only');
  expect(rows[1]).toHaveTextContent('Above your reach: name only');
  expect(rows[2]).toHaveTextContent('Customer care');
  expect(screen.queryByText('Fraud')).not.toBeInTheDocument();
  expect(screen.queryByText('Orders and delivery')).not.toBeInTheDocument();
});

test('Members adds, changes and removes a role, and shows roles from above as from <unit>', async () => {
  const state = useOrgAs('mai');
  const { container } = renderApp('/settings/organization?tab=members');
  const table = await screen.findByRole('table');
  expect(within(table).getByText('from Example Group')).toBeInTheDocument();
  expect(within(table).getByText('from Retail')).toBeInTheDocument();
  await userEvent.selectOptions(within(table).getByLabelText('Role of tuan@example.com'), 'approver');
  await screen.findByRole('table');
  expect(state.org!.roles.find((r) => r.sub === 'tuan')?.role).toBe('approver');
  const form = screen.getByRole('form', { name: 'Add a member' });
  await userEvent.selectOptions(within(form).getByLabelText('Person'), 'an');
  await userEvent.selectOptions(within(form).getByLabelText('Role here'), 'analyst');
  await userEvent.click(within(form).getByRole('button', { name: 'Give the role' }));
  expect(await screen.findByLabelText('Role of an@example.com')).toHaveValue('analyst');
  await userEvent.click(screen.getByRole('button', { name: 'Remove an@example.com' }));
  await screen.findByRole('table');
  expect(state.org!.roles.some((r) => r.sub === 'an' && r.unit === 'u_care')).toBe(false);
  await expectNoSeriousIssues(container);
});

test('Members gives a viewer no change controls', async () => {
  useOrgAs('khoa');
  renderApp('/settings/organization?tab=members');
  const table = await screen.findByRole('table');
  expect(within(table).queryByRole('combobox')).not.toBeInTheDocument();
  expect(screen.queryByRole('form', { name: 'Add a member' })).not.toBeInTheDocument();
});

test('a stage with no organization says how to make one', async () => {
  useOrgAs('linh');
  const notSetUp = () => HttpResponse.json({ code: 'org_not_set_up', message: 'no org', details: [] }, { status: 409 });
  server.use(http.get(`${API}/org/units`, notSetUp), http.get(`${API}/org/tree`, notSetUp), http.get(`${API}/me/units`, notSetUp));
  renderApp('/settings/organization');
  expect(await screen.findByText('No organization yet')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('tab', { name: 'Members' }));
  expect(await screen.findByText('No organization yet')).toBeInTheDocument();
});
