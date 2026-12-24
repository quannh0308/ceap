import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { buildDemoHandlers } from '../../demo/handlers';
import { buildDemoFlows, pickRecipeFlow } from '../../demo/flows';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { VIEW_KEY } from './Flows';
import { columnsOf, describeDiagram, stagesOf, touchedBy } from './flowDiagram';

useMockServer();

beforeEach(() => {
  localStorage.removeItem(VIEW_KEY);
  server.use(...buildDemoHandlers(API));
});

const FLOW = 'Slowest orders a day: pick targets';

test('the customer view draws the business stages with their outcomes and no AWS names, and a stage opens its card', async () => {
  const { container } = renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: FLOW });
  const stages = within(flow).getByRole('list', { name: `Stages of ${FLOW}` });
  const items = within(stages).getAllByRole('listitem');
  expect(items.map((li) => li.querySelector('.stage-title')?.textContent)).toEqual(['Score', 'Choose', 'Send and measure']);
  expect(items[0]).toHaveTextContent('17,472 scored');
  expect(items[1]).toHaveTextContent('140 picked');
  expect(items[2]).toHaveTextContent('280 on the list');
  expect(items[2]).toHaveTextContent('Practice: nothing sent');
  expect(items[2]).toHaveTextContent('Worse than baseline: 10.7%');
  expect(stages).not.toHaveTextContent(/Lambda|Glue|ceap-demo/);
  const link = within(items[1]).getByRole('link');
  const card = document.getElementById(link.getAttribute('href')!.slice(1));
  expect(card).not.toBeNull();
  expect(card).toHaveTextContent('Drop who may not be asked');
  await userEvent.click(link);
  expect(document.activeElement).toBe(card);
  await expectNoSeriousIssues(container);
});

test('the engineer view draws the recorded architecture: one function for several steps, its data stores and the state machine', async () => {
  localStorage.setItem(VIEW_KEY, 'engineer');
  const { container } = renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: FLOW });
  const arch = within(flow).getByRole('group', { name: /Architecture of/ });
  expect(arch).toHaveTextContent('AWS Step Functions ceap-demo-recipe-score');
  expect(within(arch).getAllByText('ceap-demo-blockrun')).toHaveLength(1);
  expect(arch).toHaveTextContent('ds_demo_scores');
  expect(arch).toHaveTextContent('Amazon DynamoDB');
  expect(within(flow).getByText('The diagram in words').closest('details')).toHaveTextContent(
    'AWS Lambda ceap-demo-blockrun runs 6 steps: Score each order, Store the scores, Drop who may not be asked, Pick the targets, Hold some back to measure, Send the list.');
  const step = within(arch).getByRole('link', { name: /Drop who may not be asked/ });
  await userEvent.click(step);
  expect(document.activeElement).toHaveTextContent('17,472 in, 15,190 out, 2,282 set aside');
  expect(within(flow).getByRole('table')).toBeInTheDocument();
  expect(within(flow).queryByRole('list', { name: /Stages of/ })).toBeNull();
  await expectNoSeriousIssues(container);
});

test('an engineer flow without a diagram falls back to the stage view and the table', async () => {
  const base = buildDemoFlows('olist_orders');
  server.use(http.get(`${API}/families/:id/flows`, () => HttpResponse.json({ ...base, flows: [{ ...pickRecipeFlow('olist_orders'), diagram: undefined }] })));
  localStorage.setItem(VIEW_KEY, 'engineer');
  renderApp('/data/olist_orders/pipeline');
  const flow = await screen.findByRole('region', { name: FLOW });
  expect(within(flow).queryByRole('group', { name: /Architecture of/ })).toBeNull();
  expect(within(flow).getByRole('list', { name: `Stages of ${FLOW}` })).toBeInTheDocument();
  expect(within(flow).getByRole('table')).toBeInTheDocument();
});

test('the columns read compute, steps in order and data, and a proposed node says so in words', () => {
  const d = pickRecipeFlow('x').diagram!;
  const cols = columnsOf({ ...d, nodes: [...d.nodes].reverse() });
  expect(cols.steps.map((n) => n.step)).toEqual([0, 1, 2, 3, 4, 5, 6]);
  expect(cols.compute.map((n) => n.name)).toEqual(['ceap-demo-blockrun', 'ceap-demo-recipe']);
  expect(cols.data.map((n) => n.name)).toEqual(['ceap-demo-artifacts', 'ds_demo_scores', 'ceap-demo']);
  const proposed = { ...d, machineState: 'proposed' as const, nodes: d.nodes.map((n) => (n.id === 'step:send' ? { ...n, state: 'proposed' as const } : n)) };
  const words = describeDiagram(proposed).join(' ');
  expect(words).toContain('state machine ceap-demo-recipe-score, proposed: it has not run.');
  expect(words).toContain('Send the list (proposed: no run record names what ran it).');
  expect(stagesOf(pickRecipeFlow('x'))[0].lines.map((l) => l.outcome)).toEqual(['17,472 scored']);
  const byId = (id: string) => d.nodes.find((n) => n.id === id)!;
  expect(touchedBy(d, byId('compute:lambda:ceap-demo-blockrun'))).toBe('runs steps 1, 2, 3, 4, 5, 6');
  expect(touchedBy(d, byId('data:s3:ceap-demo-artifacts'))).toBe('written by step 1');
  expect(touchedBy(d, byId('data:ddb:ceap-demo'))).toBe('read by step 3');
});
