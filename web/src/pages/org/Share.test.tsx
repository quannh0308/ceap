import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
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

test('Limits shows each budget with spend, the amount held and the limit above, and the contact rules with their source', async () => {
  const state = useOrgAs('linh');
  const { container } = renderApp('/settings/organization?tab=limits');
  await userEvent.selectOptions(await screen.findByLabelText('Unit'), 'u_retail');
  const table = await screen.findByRole('table', { name: 'Budgets of Retail' });
  const glue = within(table).getByText('Data jobs (copies, model training, large queries)').closest('tr')!;
  expect(glue).toHaveTextContent('20.00 USD');
  expect(glue).toHaveTextContent('Set here');
  expect(glue).toHaveTextContent('4.10 USD');
  expect(glue).toHaveTextContent('0.44 USD');
  expect(glue).toHaveTextContent('40.00 USD');
  expect(within(table).getByText('AI budget (model calls)').closest('tr')).toHaveTextContent('From Example Group');
  expect(screen.getByText(/Most asks per person in 30 days: 4/)).toBeInTheDocument();
  expect(screen.getByText(/Quiet hours: 10 UTC hours/)).toBeInTheDocument();
  const glueField = screen.getByLabelText('Data jobs budget, USD per month');
  await userEvent.clear(glueField);
  await userEvent.type(glueField, '15');
  await userEvent.click(screen.getByRole('button', { name: 'Save the limits' }));
  expect(await within(table).findByText('15.00 USD')).toBeInTheDocument();
  expect(state.org!.share!.limits.u_retail.glueUsdMonth).toBe(15);
  await expectNoSeriousIssues(container);
});

test('Limits keeps the experiment caps at 2.00 USD and 8 trials until a unit sets its own', async () => {
  const state = useOrgAs('linh');
  renderApp('/settings/organization?tab=limits');
  await userEvent.selectOptions(await screen.findByLabelText('Unit'), 'u_retail');
  expect(await screen.findByText('One experiment spends at most 2.00 USD on at most 8 trials (the defaults).')).toBeInTheDocument();
  await userEvent.type(screen.getByLabelText(/Most one experiment spends, USD/), '0.5');
  await userEvent.type(screen.getByLabelText(/Most trials per experiment/), '4');
  await userEvent.click(screen.getByRole('button', { name: 'Save the limits' }));
  expect(await screen.findByText('One experiment spends at most 0.50 USD on at most 4 trials.')).toBeInTheDocument();
  expect(state.org!.share!.limits.u_retail).toMatchObject({ experimentUsd: 0.5, experimentTrials: 4 });
});

test('Ownership lists datasets with owning unit, steward, grants and the channel kept from before units, and an admin moves one', async () => {
  const state = useOrgAs('linh');
  const { container } = renderApp('/settings/organization?tab=ownership');
  const table = await screen.findByRole('table', { name: 'Datasets owned here and below' });
  const reviews = within(table).getByText('olist_order_reviews').closest('tr')!;
  expect(reviews).toHaveTextContent('Customer care');
  expect(reviews).toHaveTextContent('tuan');
  expect(within(table).getByText('olist_orders').closest('tr')).toHaveTextContent('Customer care (read)');
  expect(within(table).getByText('webhook, set before units')).toBeInTheDocument();
  const form = screen.getByRole('form', { name: 'Change the owner' });
  await userEvent.selectOptions(within(form).getByLabelText('Move to'), 'u_orders');
  await userEvent.click(within(form).getByRole('button', { name: 'Save the owner' }));
  expect(await within(table).findAllByText('Orders and delivery')).toHaveLength(2);
  expect(state.org!.share!.objects[0].unit).toBe('u_orders');
  await expectNoSeriousIssues(container);
});

test('Sharing lists grants given and received, marks one that expires within 7 days, and an admin gives and removes one', async () => {
  const state = useOrgAs('linh');
  const { container } = renderApp('/settings/organization?tab=sharing');
  const given = await screen.findByRole('table', { name: 'Grants given' });
  expect(within(given).getByText('2026-12-20, within 7 days')).toBeInTheDocument();
  const form = screen.getByRole('form', { name: 'Give a grant' });
  await userEvent.selectOptions(within(form).getByLabelText('Object'), 'dataset paysim');
  await userEvent.selectOptions(within(form).getByLabelText('To unit'), 'u_orders');
  await userEvent.selectOptions(within(form).getByLabelText('Level'), 'use');
  await userEvent.click(within(form).getByRole('button', { name: 'Give the grant for 90 days' }));
  expect(await within(given).findByText('2027-03-16')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Remove the grant of Orders and delivery on paysim' }));
  await screen.findByRole('table', { name: 'Grants given' });
  expect(state.org!.share!.grants.some((g) => g.id === 'paysim')).toBe(false);
  await expectNoSeriousIssues(container);
});

test('a team member who is no admin sees the tabs and no change controls', async () => {
  useOrgAs('tuan');
  renderApp('/settings/organization?tab=sharing');
  await screen.findByRole('table', { name: 'Grants received' });
  expect(screen.queryByRole('form', { name: 'Give a grant' })).not.toBeInTheDocument();
});

test('Programs > Requests lists open requests to an approver of the dataset unit and records the answer', async () => {
  const state = useOrgAs('mai');
  const { container } = renderApp('/programs/requests');
  const table = await screen.findByRole('table', { name: 'Open data requests' });
  expect(within(table).getByText('olist_order_reviews').closest('tr')).toHaveTextContent('Customer care');
  await userEvent.click(within(table).getByRole('button', { name: 'Accept customer email' }));
  expect(await within(table).findByText('No open request.')).toBeInTheDocument();
  expect(state.org!.share!.requests[0].status).toBe('accepted');
  await expectNoSeriousIssues(container);
});

test('Programs > Requests shows nothing to a person of another unit', async () => {
  useOrgAs('an');
  renderApp('/programs/requests');
  expect(await screen.findByText('No open request.')).toBeInTheDocument();
});
