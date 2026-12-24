import { render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import userEvent from '@testing-library/user-event';
import { buildDemoHandlers, createDemoState } from '../../demo/handlers';
import { expectNoSeriousIssues } from '../../test/a11y';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { AnswerCard, describeCost, describeData } from './AskBox';
import { buildDemoAnswer } from '../../demo/asks';

useMockServer();
beforeEach(() => server.use(...buildDemoHandlers(API, createDemoState())));

async function askIt(text: string) {
  const card = await screen.findByRole('region', { name: 'Ask CEAP' });
  await userEvent.type(within(card).getByLabelText('Ask CEAP in your own words'), `${text}{Enter}`);
  return card;
}

test('a free ask shows what CEAP read, the answer, its strength, data, cost, hidden groups and its SQL', async () => {
  const { container } = renderApp('/data/paysim');
  const card = await askIt('How many rows did 2016 lose?');
  const answer = await within(card).findByRole('region', { name: "CEAP's answer" });
  expect(answer).toHaveTextContent('CEAP read this as: the count of rows in paysim data');
  expect(answer).toHaveTextContent('4,120 fewer rows (-6.1%)');
  expect(answer).toHaveTextContent('Observed');
  expect(answer).toHaveTextContent('Data version 3, data to 2016-12-31. Cost under 0.01 USD.');
  expect(answer).toHaveTextContent('2 small groups hidden.');
  expect(within(answer).getByText('The SQL CEAP ran')).toBeInTheDocument();
  await userEvent.click(within(answer).getByRole('button', { name: 'Run again' }));
  expect(await within(card).findByText(/Asked before on 2026-12-17/)).toBeInTheDocument();
  await expectNoSeriousIssues(container);
});

test('an ambiguous ask offers readings, and a pick answers it', async () => {
  renderApp('/data/paysim');
  const card = await askIt('busiest hour');
  const pick = await within(card).findByRole('button', { name: 'CEAP read this as: the count of rows by day' });
  await userEvent.click(pick);
  expect(await within(card).findByText(/4,120 fewer rows/)).toBeInTheDocument();
});

test('a running ask polls until its answer is ready, and a refusal says why', async () => {
  renderApp('/data/paysim');
  const card = await askIt('a slow question');
  expect(await within(card).findByText(/4,120 fewer rows/, {}, { timeout: 4000 })).toBeInTheDocument();
  await userEvent.clear(within(card).getByLabelText('Ask CEAP in your own words'));
  await userEvent.type(within(card).getByLabelText('Ask CEAP in your own words'), 'rides of one rider{Enter}');
  expect(await within(card).findByText('No rider id: CEAP cannot follow a rider.')).toBeInTheDocument();
});

test('the words helpers', () => {
  expect(describeCost(0)).toBe('No new cost');
  expect(describeCost(0.004)).toBe('Cost under 0.01 USD');
  expect(describeCost(0.25)).toBe('Cost 0.25 USD');
  expect(describeData({ ...buildDemoAnswer('x', 'a'), dataDate: undefined })).toBe('Data version 3');
});

test('an answer without sources renders exactly as before sources existed', () => {
  const answer = { ...buildDemoAnswer('x', 'a'), limits: ['A limit.'] };
  const { container } = render(<AnswerCard answer={answer} onAgain={() => {}} onPick={() => {}} />);
  expect(container.innerHTML).toMatchInlineSnapshot(`"<section class="ask-answer" aria-label="CEAP's answer" aria-live="polite"><p class="ask-readas"><strong>CEAP read this as:</strong> the count of rows in x data, where year is 2015 or 2016, by year</p><p class="ask-text">The data had 4,120 fewer rows (-6.1%) in 2016 than in 2015.</p><p class="ask-meta"><span class="chip chip-primary">Observed</span><span class="muted"> Data version 3, data to 2016-12-31. Cost under 0.01 USD.</span></p><p class="muted">2 small groups hidden.</p><p class="muted">A limit.</p><details class="fold"><summary class="fold-summary">The SQL CEAP ran</summary><div class="fold-body"><pre class="ask-sql">SELECT substr(c.month, 1, 4) AS "year", sum(c."rows") AS "rows" FROM "ds_x__cube" c WHERE c._dataset_version = 3 AND c.grain = 'month' GROUP BY 1 HAVING sum(c."rows") &gt;= 20 ORDER BY 1 LIMIT 10</pre></div></details><button type="button" class="btn btn-outlined"><span>Run again</span></button></section>"`);
});

test('a descriptive answer shows its quote and a link to the CEAP page, and never a link outside CEAP', () => {
  const answer = {
    ...buildDemoAnswer('x', 'a'), sql: undefined, plan: undefined, strength: undefined, text: 'The data is from New York.',
    sources: [{ kind: 'brief' as const, quote: 'city taxi trips in New York', link: '/data/x/brief' }, { kind: 'knowledge' as const, quote: 'a line from elsewhere', link: 'https://example.com/x' }],
  };
  render(<MemoryRouter><AnswerCard answer={answer} onAgain={() => {}} onPick={() => {}} /></MemoryRouter>);
  const list = screen.getByRole('list', { name: 'What this answer quotes' });
  expect(within(list).getByText('city taxi trips in New York')).toBeInTheDocument();
  expect(within(list).getByRole('link', { name: "Open CEAP's brief" })).toHaveAttribute('href', '/data/x/brief');
  expect(within(list).getAllByRole('link')).toHaveLength(1);
});
