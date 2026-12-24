import { fireEvent, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { rankActions } from './Actions';
import { findFamily, groupFamilies } from './families';
import { labelCategory } from './categories';
import { countActions, countSteps, findMove } from './DataHomeLayout';
import { describeWritten } from './StatusColumns';
import { describeFix, lacksContact } from './homeWords';
import { describeState } from './NotReady';
import { pickCampaign, shortProduct } from './Products';
import { formatHeadline } from './Summary';
import { buildStartBody, describeSince } from './ActionStart';
import { listCustomerNumbers } from './Customers';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

function menu(): HTMLElement {
  return screen.getByRole('navigation', { name: 'Data sections' });
}

test('the summary answers what the data holds, how good it is and what to do', async () => {
  const { container } = renderApp('/data/olist_orders');
  expect(await screen.findByRole('heading', { level: 1, name: 'Olist store' })).toBeInTheDocument();
  expect(await screen.findByRole('region', { name: "CEAP's brief" })).toHaveTextContent('CEAP is still reading this data.');
  expect(screen.queryByRole('list', { name: 'Headline numbers' })).toBeNull();
  const understood = screen.getByRole('region', { name: 'What CEAP understood' });
  expect(await within(understood).findByRole('link', { name: /Orders 2016-2018/ })).toHaveAttribute('href', '/data/olist_orders/details/tables');
  expect(within(understood).getByRole('region', { name: 'What CEAP proposes' })).toHaveTextContent('3 actions');
  expect(within(understood).getByText(/Top category: bed, bath and table/)).toBeInTheDocument();
  expect(screen.queryByRole('region', { name: 'What it contains' })).toBeNull();
  const quality = screen.getByRole('region', { name: 'Data quality' });
  expect(quality).toHaveTextContent('4 issues');
  expect(quality).toHaveTextContent('The 2 largest of 4 issues:');
  expect(within(quality).getByText('No delivery date').closest('li')).toHaveTextContent('No delivery dateFix: Data owner2,965 orders');
  expect(quality).toHaveTextContent('Ask the data owner: Send missing delivery dates');
  expect(screen.queryByRole('region', { name: 'Suggested actions' })).toBeNull();
  await expectNoSeriousIssues(container);
});

test('starting an action shows it running and counts it in the menu', async () => {
  renderApp('/data/olist_orders/actions');
  const actions = await screen.findByRole('group', { name: 'Suggested actions' });
  expect(await within(menu()).findByRole('link', { name: 'Actions 7' })).toBeInTheDocument();
  await userEvent.click(within(actions).getAllByRole('button', { name: 'Start daily campaign' })[0]);
  expect(await screen.findByText('Review campaign for products with none: running')).toBeInTheDocument();
  expect(await within(menu()).findByRole('link', { name: 'Actions 1 running' })).toBeInTheDocument();
});

test('the menu gives each page its own address with counts, and a picker on small screens', async () => {
  renderApp('/data/olist_orders');
  const nav = await screen.findByRole('navigation', { name: 'Data sections' });
  expect(await within(nav).findByRole('link', { name: 'Products 32,951' })).toHaveAttribute('href', '/data/olist_orders/products');
  expect(await within(nav).findByRole('link', { name: 'Customers 96,096' })).toHaveAttribute('href', '/data/olist_orders/customers');
  expect(within(nav).getByRole('link', { name: 'Quality 4 data issues' })).toHaveAttribute('href', '/data/olist_orders/quality');
  expect(within(nav).getByRole('link', { name: 'Columns CEAP adds' })).toHaveAttribute('href', '/data/olist_orders/details/adds');
  expect(within(nav).getByText('Olist store (5 tables)')).toBeInTheDocument();
  expect(within(nav).getByText('Other data')).toBeInTheDocument();
  expect(within(nav).getByRole('link', { name: 'PaySim' })).toHaveAttribute('href', '/data/paysim');
  await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Section' }), 'Details: Tables and links');
  expect(await screen.findByRole('heading', { level: 1, name: 'Olist store' })).toBeInTheDocument();
});

test('old tab links open the matching page', async () => {
  renderApp('/data/online_retail?tab=checks');
  expect(await screen.findByRole('heading', { level: 1, name: 'Quality' })).toBeInTheDocument();
  renderApp('/data/online_retail?tab=overview');
  expect(await screen.findByRole('heading', { level: 1, name: 'Online retail' })).toBeInTheDocument();
  renderApp('/data/online_retail/elsewhere');
  expect(await screen.findAllByRole('heading', { level: 1, name: 'Online retail' })).not.toHaveLength(0);
});

test('products filter, search, sort and page, and the selection starts one campaign', async () => {
  const bodies: unknown[] = [];
  server.events.on('request:start', ({ request }) => {
    if (request.url.includes('/start')) void request.clone().json().then((b) => bodies.push(b));
  });
  const { container } = renderApp('/data/olist_orders/products');
  expect(await screen.findByText('32,951 products, one row each.')).toBeInTheDocument();
  expect(screen.getByText('1\u201325 of 32,951')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'No review (162)' }));
  expect(await screen.findByText('1\u201325 of 162')).toBeInTheDocument();
  const rows = within(screen.getByRole('table', { name: 'Products' })).getAllByRole('row').slice(1);
  expect(rows[0]).toHaveTextContent('No review');
  expect(rows[0]).toHaveTextContent(/Ask \d+ buyers/);
  await userEvent.click(screen.getByRole('button', { name: 'Next' }));
  expect(await screen.findByText('26\u201350 of 162')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Previous' }));
  await screen.findByText('1\u201325 of 162');
  const boxes = screen.getAllByRole('checkbox');
  await userEvent.click(boxes[0]);
  await userEvent.click(boxes[1]);
  expect(screen.getByText('2 selected')).toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Start campaign for selected' }));
  expect(await screen.findByText('Review campaign for products with none: running for 2 products')).toBeInTheDocument();
  expect(bodies).toEqual([{ cadence: 'daily', products: [expect.any(String), expect.any(String)] }]);
  await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Sort by' }), 'Revenue');
  await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'zzzz{Enter}');
  expect(await screen.findByText('No product matches.')).toBeInTheDocument();
  await expectNoSeriousIssues(container);
  server.events.removeAllListeners();
});

test('products and customers say why they are not there', async () => {
  renderApp('/data/paysim/products');
  expect(await screen.findByText('This data has no product column, so there is no product list.')).toBeInTheDocument();
  renderApp('/data/online_retail/products');
  expect(await screen.findByText('CEAP is building the product list. This takes a few minutes.')).toBeInTheDocument();
  renderApp('/data/paysim/customers');
  expect(await screen.findByText('This data has payments between accounts, not customers who buy.')).toBeInTheDocument();
});

test('customers show counts and segments with a start action', async () => {
  const { container } = renderApp('/data/olist_orders/customers');
  const numbers = await screen.findByRole('list', { name: 'Customer numbers' });
  expect(numbers).toHaveTextContent('96,096People');
  expect(numbers).toHaveTextContent('SP (42%)Top region');
  expect(numbers).toHaveTextContent('0Can be contacted');
  const champions = screen.getByText('Champions').closest('li') as HTMLElement;
  expect(champions).toHaveTextContent('2,997 people, 3.1%');
  expect(await within(champions).findByRole('button', { name: 'Start daily campaign' })).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('quality lists issues with who fixes each, then the checks', async () => {
  renderApp('/data/olist_orders/quality');
  const issues = await screen.findByRole('region', { name: 'Data issues (4)' });
  const email = within(issues).getByText('No customer email').closest('li') as HTMLElement;
  expect(email).toHaveTextContent('99,441 customers (100%)');
  expect(email).not.toHaveTextContent('olist_customers');
  expect(email).toHaveTextContent('Fix: Data owner');
  expect(await within(email).findByRole('button', { name: 'Send data request' })).toBeInTheDocument();
  expect(within(issues).getByText('Review before delivery').closest('li')).toHaveTextContent('Fix: CEAP');
  expect(await screen.findByRole('list', { name: 'Built-in checks' })).toBeInTheDocument();
});

test('actions are ranked, explain why and start with the chosen cadence', async () => {
  const bodies: unknown[] = [];
  server.events.on('request:start', ({ request }) => {
    if (request.url.includes('/start')) void request.clone().json().then((b) => bodies.push(b));
  });
  const { container } = renderApp('/data/olist_orders/actions');
  const cards = within(await screen.findByRole('group', { name: 'Suggested actions' })).getAllByRole('listitem');
  expect(cards).toHaveLength(6);
  expect(cards[0]).toHaveTextContent('1 of 6 \u00b7 Ask customers');
  expect(cards[0]).toHaveTextContent('Reaches 135 people.');
  await userEvent.click(within(cards[3]).getByRole('button', { name: 'Why' }));
  const why = screen.getByRole('region', { name: 'Why this action' });
  expect(why).toHaveTextContent('Why: Ask buyers for photos');
  expect(why).toHaveTextContent('Kept as the control group1,649');
  await userEvent.click(within(why).getByText('Evidence'));
  expect(within(why).getByText(/photos <= 1/)).toBeInTheDocument();
  await userEvent.click(within(why).getByRole('radio', { name: 'Daily' }));
  await userEvent.click(within(why).getByRole('button', { name: 'Start daily campaign' }));
  expect(await within(why).findByText('Running')).toBeInTheDocument();
  expect(bodies).toEqual([{ cadence: 'daily' }]);
  await expectNoSeriousIssues(container);
  server.events.removeAllListeners();
});

test('a blocked action says why and cannot start', async () => {
  renderApp('/data/online_retail/actions');
  const cards = within(await screen.findByRole('group', { name: 'Suggested actions' })).getAllByRole('listitem');
  const blocked = cards.find((c) => c.textContent?.includes('Review campaign for products with none')) as HTMLElement;
  expect(within(blocked).getByRole('button', { name: 'Start daily campaign' })).toBeDisabled();
  expect(blocked).toHaveTextContent("Can't start yet: no contact column");
});

test('status columns turn on and show counts and a sample', async () => {
  const { container } = renderApp('/data/olist_orders/details/adds');
  const toggle = await screen.findByRole('switch', { name: 'Rewrite them after each data change' });
  expect(toggle).toHaveAttribute('aria-checked', 'false');
  expect(screen.getByText('next_action').closest('li')).toHaveTextContent('What CEAP would do next for this order.');
  await userEvent.click(toggle);
  expect(await screen.findByText('Status columns turned on')).toBeInTheDocument();
  expect(await screen.findByText(/^On, last written/)).toBeInTheDocument();
  expect(screen.getByRole('region', { name: 'Records per next action' })).toHaveTextContent('Ask review141');
  expect(within(screen.getByRole('table', { name: 'Sample rows' })).getAllByRole('row')).toHaveLength(21);
  await expectNoSeriousIssues(container);
});

function confirmOlist() {
  const d = createDemoState().datasets.olist_orders;
  server.use(http.get(`${API}/datasets/olist_orders`, () => HttpResponse.json({ ...d, schema: { ...d.schema, status: 'CONFIRMED' } })));
}

test('pages say they could not load, with Try again, when the server fails, and not ready yet when nothing is built', async () => {
  confirmOlist();
  const fail = () => HttpResponse.json({ code: 'internal', message: 'boom', details: [] }, { status: 500 });
  server.use(http.get(`${API}/datasets/:id/home`, fail), http.get(`${API}/datasets/:id/products`, fail), http.get(`${API}/datasets/:id/actions`, fail), http.get(`${API}/datasets/:id/customers`, fail), http.get(`${API}/datasets/:id/status`, fail));
  renderApp('/data/olist_orders');
  expect(await screen.findByText('The summary could not load')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  expect(document.body.textContent).not.toContain('has not built');
  expect(within(menu()).queryByRole('link', { name: 'Products' })).not.toBeInTheDocument();
  for (const [path, text] of [['products', 'The product list'], ['customers', 'The customer view'], ['actions', 'The action list'], ['details/adds', 'Status columns']]) {
    renderApp(`/data/olist_orders/${path}`);
    expect((await screen.findAllByText(`${text} could not load`)).length).toBeGreaterThan(0);
  }
  renderApp('/data/olist_orders/quality');
  expect(await screen.findByText(/The issue list could not load just now/)).toBeInTheDocument();
  const missing = () => HttpResponse.json({ code: 'not_found', message: 'none', details: [] }, { status: 404 });
  server.use(http.get(`${API}/datasets/:id/products`, missing));
  renderApp('/data/olist_orders/products');
  expect((await screen.findAllByText('The product list is not ready yet')).length).toBeGreaterThan(0);
});

test('the data list groups datasets by family', async () => {
  renderApp('/data');
  expect(await screen.findByRole('heading', { name: 'Olist store (1 table)' })).toBeInTheDocument();
  const other = screen.getByRole('region', { name: 'Other data' });
  expect(within(other).getByRole('link', { name: 'Online retail full' })).toBeInTheDocument();
});

test('helpers group families, pick a campaign and format numbers', () => {
  const groups = groupFamilies([{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }], [{ dataset: 'a', joins: { x: 'b' } }, { dataset: 'b' }, { dataset: 'z' }]);
  expect(groups).toEqual([{ main: 'a', members: [{ id: 'a' }, { id: 'b' }] }, { main: null, members: [{ id: 'c' }, { id: 'd' }] }]);
  const placed = groupFamilies([{ id: 'o' }, { id: 'p', family: { id: 'o', name: 'Shop' } }, { id: 'o2', family: { id: 'o', name: 'Shop' } }, { id: 'q' }], [{ dataset: 'q', joins: { x: 'p' } }]);
  expect(placed[0]).toEqual({ main: 'o', name: 'Shop', members: [{ id: 'o' }, { id: 'p', family: { id: 'o', name: 'Shop' } }, { id: 'o2', family: { id: 'o', name: 'Shop' } }] });
  expect(findFamily(placed, 'o2')?.main).toBe('o');
  expect(labelCategory('moveis_decoracao')).toBe('Furniture and decor');
  expect(labelCategory('some_new_thing')).toBe('Some new thing');
  expect(labelCategory()).toBe('');
  const base = { id: 's', kind: 'status_columns', by: 'ceap', title: 't', why: 'w', count: 1, unit: 'u', rank: 1, state: 'running', since: '2026-12-14T23:11:04Z' };
  expect(describeSince(base)).toMatch(/^On, last written 1[45] Dec 2026, \d\d:\d\d UTC/);
  expect(describeSince({ ...base, kind: 'campaign' })).toMatch(/^Running since/);
  expect(describeSince({ ...base, since: undefined })).toBeUndefined();
  expect(describeSince({ ...base, kind: 'campaign', note: 'Running as a test: no one is contacted until a contact column exists' })).toBe('Running as a test: no one is contacted until a contact column exists');
  expect(describeFix('customers', true)).toBe('Customers, once a contact column exists');
  expect(describeFix('source', true)).toBe('Data owner');
  expect(findMove('olist_products', '', 'olist_orders')).toBe('/data/olist_orders/details/tables?table=olist_products');
  expect(findMove('olist_orders', '', 'olist_orders')).toBeUndefined();
  expect(findMove('olist_products', '', 'olist_orders', '/pipeline')).toBe('/data/olist_orders/pipeline');
  expect(findMove('olist_products', '', 'olist_orders', '/quality/')).toBe('/data/olist_orders/quality');
  expect(findMove('olist_products', '?x=1', 'olist_orders', '/models/forecast')).toBe('/data/olist_orders/models/forecast?x=1');
  expect(findMove('olist_products', '', 'olist_orders', '/details/columns')).toBe('/data/olist_orders/details/columns?table=olist_products');
  expect(findMove('x', '?tab=checks')).toBe('/data/x/quality');
  expect(describeWritten({ id: 'x', enabled: false, entity: 'e', columns: [], counts: [], sample: [], rows: 0 })).toMatch(/^Turn them on/);
  expect(lacksContact([{ ...base, id: 'request-contact', state: 'suggested' }])).toBe(true);
  expect(pickCampaign([{ next: { label: 'x', actionId: 'campaign-photos' } }, { next: { label: 'y', actionId: 'request-x' } }] as never)).toBe('campaign-photos');
  expect(pickCampaign([])).toBe('campaign-reviews');
  expect(shortProduct('abc')).toBe('abc');
  expect(shortProduct('0123456789abcdef')).toBe('\u2026abcdef');
  expect(formatHeadline({ label: 'x', value: 0.5, unit: 'share' })).toBe('50%');
  const a = { id: 'a', kind: 'check', by: 'ceap', title: 't', why: 'w', count: 1, unit: 'u', rank: 2, state: 'suggested' };
  expect(rankActions([a, { ...a, id: 'b', rank: 1 }, { ...a, id: 'c', count: 5 }]).map((x) => x.id)).toEqual(['b', 'c', 'a']);
  expect(buildStartBody(a)).toEqual({});
  expect(buildStartBody({ ...a, kind: 'campaign' }, { products: ['p'] })).toEqual({ products: ['p'], cadence: 'daily' });
  expect(describeState('building')).toMatch(/building/);
  expect(describeState('unavailable')).toMatch(/does not have/);
  expect(describeState('ready')).toBeUndefined();
  expect(listCustomerNumbers({ id: 'x', state: 'ready', people: 3, repeat: 1, segments: [] })).toEqual([{ label: 'People', value: '3' }, { label: 'Came back', value: '1' }]);
});

test('every page of data with unconfirmed columns says to confirm them first, under its own h1', async () => {
  const fail = () => HttpResponse.json({ code: 'not_found', message: 'dataset not found', details: [] }, { status: 404 });
  server.use(http.get(`${API}/datasets/:id/home`, fail), http.get(`${API}/datasets/:id/products`, fail), http.get(`${API}/datasets/:id/actions`, fail),
    http.get(`${API}/datasets/:id/customers`, fail), http.get(`${API}/datasets/:id/status`, fail), http.get(`${API}/datasets/:id/proposals`, fail), http.get(`${API}/datasets/:id/brain`, fail));
  for (const path of ['', 'products', 'customers', 'actions', 'details/adds', 'proposals', 'brain', 'pipeline', 'brief', 'quality']) {
    const { unmount } = renderApp(`/data/olist_orders${path ? `/${path}` : ''}`);
    expect(await screen.findByRole('link', { name: 'Confirm what each column means first' })).toHaveAttribute('href', '/data/olist_orders/details/columns');
    expect(screen.getAllByRole('heading', { level: 1 })).toHaveLength(1);
    unmount();
  }
});

test('the questions fold asks to confirm the columns first when the data is not confirmed', async () => {
  server.use(http.get(`${API}/datasets/:id/questions`, () => HttpResponse.json({ code: 'not_found', message: 'no version with a confirmed schema', details: [] }, { status: 404 })));
  renderApp('/data/online_retail/actions');
  fireEvent.click((await screen.findAllByText('Questions CEAP asked about this data'))[0]);
  const card = await screen.findByRole('region', { name: 'Questions CEAP asked about this data' });
  expect(await within(card).findByRole('link', { name: 'Confirm what each column means first' })).toHaveAttribute('href', '/data/online_retail/details/columns');
  expect(screen.queryByText(/no version with a confirmed schema/)).not.toBeInTheDocument();
});

test('the Pipeline badge names the steps that wait on a person', () => {
  const step = (name: string, state: string) => ({ loop: 1, number: 1, name, does: '', state, text: '', counts: [] });
  expect(countSteps(undefined)).toBeUndefined();
  expect(countSteps({ id: 'a', name: 'a', span: '', coldStart: [step('Ingest and parse', 'done')], production: [] })).toBeUndefined();
  expect(countSteps({ id: 'a', name: 'a', span: '', coldStart: [step('Confirm meaning', 'attention')], production: [] })).toBe('Needs you: Confirm meaning');
  const own = { ...step('Clean and resolve', 'attention'), runs: { starts: 'after_cube' as const, words: '' } };
  expect(countSteps({ id: 'a', name: 'a', span: '', coldStart: [own], production: [] })).toBeUndefined();
  const ran = { ...step('Clean and resolve', 'attention'), runs: { starts: 'after_cube' as const, words: '', last: '2026-12-20T23:22:12Z' } };
  expect(countSteps({ id: 'a', name: 'a', span: '', coldStart: [ran], production: [] })).toBeUndefined();
  const flow = (name: string, link: string) => ({ id: name, kind: 'campaign', state: 'live' as const, title: name, drift: false, running: false, slower: false, triggers: [],
    steps: [{ name, state: 'waiting_for_you' as const, link }] });
  const flows = { id: 'a', moreProposed: 0, engineer: false, flows: [flow('Approve the run', '/programs/p'), flow('Approve the run', '/programs/p'), flow('Run the automatic repairs', '/models/m/remedy')] };
  expect(countSteps({ id: 'a', name: 'a', span: '', coldStart: [step('Confirm meaning', 'attention')], production: [step('Score', 'failed')] }, flows)).toBe('3 need you: Approve the run, Run the automatic repairs, Confirm meaning');
});

test('the Actions badge counts the business actions with the data chores', () => {
  expect(countActions([], 3)).toBe('3');
  expect(countActions([{ state: 'suggested' } as never], 3)).toBe('4');
  expect(countActions([], 0)).toBeUndefined();
});
