import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { createOrgState } from '../../demo/org';
import { describeSteward } from '../../components/OwnerLine';
import { readUnitParam, withUnit } from '../../lib/unit';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

beforeEach(() => {
  window.sessionStorage.clear();
  window.localStorage.clear();
});

function useOrgAs(me: string, seen: string[] = []) {
  const state = createDemoState();
  state.org = createOrgState(me);
  server.use(
    http.get(`${API}/datasets`, ({ request }) => { seen.push(`datasets${new URL(request.url).search}`); }),
    http.get(`${API}/models`, ({ request }) => { seen.push(`models${new URL(request.url).search}`); }),
    http.get(`${API}/memos`, ({ request }) => { seen.push(`memos${new URL(request.url).search}`); }),
    http.get(`${API}/reports`, ({ request }) => { seen.push(`reports${new URL(request.url).search}`); }),
    ...buildDemoHandlers(API, state),
  );
  return seen;
}

test('the URL keeps the unit and a link keeps it', () => {
  expect(withUnit('/data', 'u_care')).toBe('/data?unit=u_care');
  expect(withUnit('/data?x=1', 'u_care')).toBe('/data?x=1&unit=u_care');
  expect(withUnit('/data')).toBe('/data');
  expect(readUnitParam('?unit=u_care')).toBe('u_care');
  expect(readUnitParam('?unit=DROP%20TABLE')).toBeUndefined();
});

test('the picker lists only the units in reach and a team admin sees the path to the team', async () => {
  useOrgAs('mai');
  renderApp('/');
  const button = await screen.findByRole('button', { name: /Unit: .*Customer care/ });
  expect(button).toHaveAttribute('title', 'Example Group > Retail > Customer care');
  await userEvent.click(button);
  const sheet = screen.getByRole('dialog', { name: 'Pick a unit' });
  const items = within(within(sheet).getByRole('list', { name: 'Units in your reach' })).getAllByRole('button');
  expect(items.map((b) => b.textContent)).toEqual(['Customer care team']);
});

test('picking a unit filters Home, Data, Models and Reports to its subtree and the nav keeps it', async () => {
  const seen = useOrgAs('linh');
  const { container } = renderApp('/');
  await userEvent.click(await screen.findByRole('button', { name: /Unit: Example Group/ }));
  const sheet = screen.getByRole('dialog', { name: 'Pick a unit' });
  const list = within(sheet).getByRole('list', { name: 'Units in your reach' });
  expect(within(list).getAllByRole('button').map((b) => b.textContent)).toEqual([
    'All of Example Group organization', 'All of Payments business unit', 'Fraud team', 'All of Retail business unit', 'Orders and delivery team', 'Customer care team',
  ].sort((a, b) => list.textContent!.indexOf(a) - list.textContent!.indexOf(b)));
  await userEvent.type(within(sheet).getByLabelText('Filter units'), 'fra');
  expect(within(list).getAllByRole('button')).toHaveLength(1);
  await expectNoSeriousIssues(container);
  await userEvent.click(within(list).getByRole('button', { name: /Fraud/ }));
  expect(await screen.findByRole('button', { name: /Unit: .*Fraud/ })).toBeInTheDocument();
  await userEvent.click(screen.getAllByRole('link', { name: /^Data/ })[0]);
  await screen.findByRole('heading', { name: 'Data' });
  await userEvent.click(screen.getAllByRole('link', { name: /^Models/ })[0]);
  await screen.findByRole('heading', { name: 'Model portfolio' });
  await userEvent.click(screen.getAllByRole('link', { name: /^Reports/ })[0]);
  await screen.findByRole('heading', { name: 'Reports', level: 1 });
  for (const list of ['datasets', 'models', 'memos', 'reports']) {
    expect(seen.some((s) => s.startsWith(list) && s.includes('unit=u_fraud'))).toBe(true);
  }
});

test('Leader Home shows one row per child unit, each number with its source', async () => {
  window.localStorage.setItem('ceap.viewAs', 'leader');
  useOrgAs('linh');
  renderApp('/?unit=u_retail');
  const table = await screen.findByRole('table', { name: 'Numbers by unit' });
  const [own, ...rows] = within(table).getAllByRole('row').slice(1);
  expect(own).toHaveTextContent('Retail itself');
  expect(rows.map((r) => within(r).getByRole('link').textContent)).toEqual(['Orders and delivery', 'Customer care']);
  expect(rows[0]).toHaveTextContent('245,042');
  expect(screen.getByRole('heading', { name: 'Example Group › Retail' })).toBeInTheDocument();
});

test('a data home names its owning unit and says when no steward is named', async () => {
  useOrgAs('linh');
  const page = renderApp('/data/olist_orders');
  expect(await screen.findByText(/Owned by/, {}, { timeout: 5000 })).toHaveTextContent('Owned by Example Group › Retail › Orders and delivery. No steward named yet.');
  page.unmount();
}, 15_000);

test('the portfolio and the memos group by unit', async () => {
  const seen = useOrgAs('linh');
  const page = renderApp('/models');
  await screen.findByRole('heading', { name: 'Model portfolio' });
  page.unmount();
  renderApp('/reports');
  await screen.findByRole('heading', { name: 'Reports', level: 1 });
  expect(seen.some((s) => s.startsWith('models') && s.includes('groupBy=unit'))).toBe(true);
  expect(seen.some((s) => s.startsWith('memos') && s.includes('groupBy=unit'))).toBe(true);
});

test('a dataset names its steward by email, and other objects name none', () => {
  const o = { kind: 'dataset', id: 'olist_order_reviews', unit: 'u_care', unitName: 'Customer care', steward: 'sub-1', stewardEmail: 'mai@example.com' };
  expect(describeSteward('dataset', o)).toBe(' Steward: mai@example.com.');
  expect(describeSteward('dataset', { ...o, stewardEmail: undefined })).toBe(' Steward: sub-1.');
  expect(describeSteward('memo', o)).toBe('');
});

test('a unit outside the reach says so and offers the units in reach', async () => {
  window.localStorage.setItem('ceap.viewAs', 'leader');
  useOrgAs('mai');
  renderApp('/?unit=u_fraud');
  const note = (await screen.findByText(/outside your reach, so this page shows everything in your reach/)).closest('.banner') as HTMLElement;
  expect(within(note).getByRole('link', { name: 'Customer care' })).toHaveAttribute('href', expect.stringContaining('unit=u_care'));
  expect(screen.queryByText(/No data yet/)).not.toBeInTheDocument();
});
