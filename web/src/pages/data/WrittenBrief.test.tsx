import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { afterEach, vi } from 'vitest';
import fixture from '../../test/fixtures/nyc_yellow.json';
import nycBrief from '../../test/fixtures/written-brief/nyc_yellow.json';
import cardBrief from '../../test/fixtures/written-brief/card_history.json';
import { API, renderApp, server, useMockServer } from '../../test/render';
import { describePractice, practiceTitle } from './WrittenBrief';
import { describePhone, describeStale, dropControls, plainMeasured, shownIn, type WrittenBrief } from './writtenBriefWords';

useMockServer();

function serve(brief: unknown, status = 200) {
  server.use(
    http.get(`${API}/families/nyc_yellow/written-brief`, () => HttpResponse.json(brief as Record<string, unknown>, { status })),
    ...Object.entries(fixture.routes).map(([path, body]) => http.get(`${API}${path}`, () => HttpResponse.json(body as Record<string, unknown>))),
    http.get(`${API}/*`, () => HttpResponse.json({ code: 'not_found', message: 'not in the fixture', details: [] }, { status: 404 })),
  );
}

function stubPhone(phone: boolean) {
  vi.stubGlobal('matchMedia', (query: string) => ({ matches: phone && query.includes('599px'), media: query, addEventListener: () => undefined, removeEventListener: () => undefined }));
}

afterEach(() => vi.unstubAllGlobals());

async function openBrief(): Promise<HTMLElement> {
  renderApp('/data/nyc_yellow');
  return screen.findByRole('region', { name: "CEAP's brief" });
}

test('the control and chip words leave the stored text, which the brief draws as buttons and chips', () => {
  expect(dropControls('Built 11 tables. More')).toBe('Built 11 tables.');
  expect(dropControls('Write a test. Already in force · Not yours to set · Source · See the plan')).toBe('Write a test.');
  expect(dropControls('Write a test. In force · Not your call · Source')).toBe('Write a test.');
  expect(dropControls('It reads this as taxi trips. Change')).toBe('It reads this as taxi trips.');
  expect(dropControls('More rides at 9:00.')).toBe('More rides at 9:00.');
});

test('a phone shows one key value of Built, Runs on its own and Costs', () => {
  expect(describePhone('built', nycBrief.built.text)).toBe('Built 11 tables, 37.6 GB.');
  expect(describePhone('runs', nycBrief.runs.text)).toBe('Runs on its own: next 21 Dec.');
  expect(describePhone('cost', nycBrief.cost.text)).toBe('Costs about 0.52 USD a quiet day.');
  expect(describePhone('cost', cardBrief.cost.text)).toBe('Costs under 0.01 USD a quiet day.');
  expect(describePhone('built', 'Built nothing yet. More')).toBe('Built nothing yet.');
});

test('a text is shown by the brief only when one brief item holds all of its numbers', () => {
  const said = nycBrief.learnt.map((l) => l.text);
  expect(shownIn('Rides fell 25.9% from 2011 (176,887,259) to 2016 (131,131,805).', said)).toBe(true);
  expect(shownIn('Rides fell 10.2% from Jan 2015.', said)).toBe(false);
  expect(shownIn('Rides fell.', said)).toBe(false);
});

test('a practice chip says both parts in short words, and its tooltip says them in full', () => {
  expect(describePractice({ data: 'in_force', setter: 'not_you' })).toBe('In force · Not your call');
  expect(describePractice({ data: 'not_checked', setter: 'you' })).toBe('Not checked · Your call');
  expect(practiceTitle({ data: 'in_force', setter: 'not_you', setterName: 'NYC Taxi and Limousine Commission' }))
    .toBe('Already in force · Not yours to set: set by NYC Taxi and Limousine Commission');
});

test('the brief draws its six sections in order, the chip, the source and the plan links, and the version line', async () => {
  localStorage.setItem('ceap.pipelineView', 'engineer');
  serve(nycBrief);
  const brief = await openBrief();
  const names = Array.from(brief.querySelectorAll('.brief-section')).map((s) => s.getAttribute('aria-label'));
  expect(names).toEqual(['Analysed', 'Learnt', 'Built', 'Runs on its own', 'Costs', 'Suggests']);
  expect(within(brief).getByRole('button', { name: 'Change' })).toBeInTheDocument();
  const suggests = within(brief).getByLabelText('Suggests');
  const items = within(suggests).getAllByRole('listitem');
  expect(items).toHaveLength(3);
  expect(items[2]).toHaveTextContent('In force · Not your call');
  expect(within(items[2]).getByRole('link', { name: 'Source' })).toHaveAttribute('href', 'https://www.nyc.gov/site/tlc/passengers/taxi-fare.page');
  expect(within(items[0]).getByRole('link', { name: 'See the plan' })).toHaveAttribute('href', '/data/nyc_yellow/actions?why=nyc_yellow-1');
  expect(within(brief).getByText('Built').closest('strong')).not.toBeNull();
  expect(brief).toHaveTextContent('Written for NYC Yellow version 2, 19 Dec 21:05 UTC. Built, Runs and Cost: now.');
  expect(within(brief).getAllByText('More')).toHaveLength(3);
  localStorage.removeItem('ceap.pipelineView');
});

test('the owner view leaves out what CEAP built and what it costs, and the version line says no engineer words', async () => {
  localStorage.removeItem('ceap.pipelineView');
  serve(nycBrief);
  const brief = await openBrief();
  const names = Array.from(brief.querySelectorAll('.brief-section')).map((s) => s.getAttribute('aria-label'));
  expect(names).toEqual(['Analysed', 'Learnt', 'Runs on its own', 'Suggests']);
  expect(brief).not.toHaveTextContent('Built, Runs and Cost');
  expect(brief.querySelector('.brief-controls')).not.toBeNull();
});

test('a family with no meanings picks its kind from the playbook list, and the choice is saved', async () => {
  let saved: unknown;
  serve(cardBrief);
  server.use(http.put(`${API}/families/nyc_yellow/domain`, async ({ request }) => { saved = await request.json(); return HttpResponse.json({ domain: 'card_payments' }); }));
  const brief = await openBrief();
  expect(brief).toHaveTextContent('CEAP does not recognise this kind of data yet: its columns have no meanings.');
  await userEvent.click(within(brief).getByRole('button', { name: 'Pick a kind' }));
  await userEvent.selectOptions(within(brief).getByRole('combobox', { name: 'Kind of data' }), 'card_payments');
  await userEvent.click(within(brief).getByRole('button', { name: 'Save' }));
  expect(await screen.findByText('Kind saved. CEAP writes the brief again.')).toBeInTheDocument();
  expect(saved).toEqual({ domain: 'card_payments' });
});

test('a brief of an older state says which sections are old and which are read now', async () => {
  const stale = { ...nycBrief, stale: true, main: { table: 'nyc_yellow', version: 1 } } as WrittenBrief;
  expect(describeStale(stale, 2)).toBe('Analysed, Learnt and Suggests: written for version 1; version 2 is being read. Built, Runs and Cost: now.');
  expect(describeStale({ ...stale, stale: false })).toBeUndefined();
  serve(stale);
  expect(await openBrief()).toHaveTextContent('Written for version 1; CEAP is reading version 2.');
});

test('with no brief the Summary says CEAP is still reading', async () => {
  serve({ code: 'not_found', message: 'no brief', details: [] }, 404);
  expect(await openBrief()).toHaveTextContent('CEAP is still reading this data.');
});

test('on a phone Learnt and Suggests show their first item with 2 more, and the lines one key value', async () => {
  localStorage.setItem('ceap.pipelineView', 'engineer');
  stubPhone(true);
  serve(nycBrief);
  const brief = await openBrief();
  const learnt = within(brief).getByLabelText('Learnt');
  expect(learnt.querySelector(':scope > ol')?.children).toHaveLength(1);
  expect(within(learnt).getByText('2 more')).toBeInTheDocument();
  expect(within(brief).getByLabelText('Built')).toHaveTextContent('Built 11 tables, 37.6 GB. More');
  expect(within(brief).getByLabelText('Runs on its own')).toHaveTextContent('Runs on its own: next 21 Dec. More');
  expect(within(brief).getByLabelText('Costs')).toHaveTextContent('Costs about 0.52 USD a quiet day. More');
  localStorage.removeItem('ceap.pipelineView');
});

test('Suggests says why it holds fewer than 3 actions', async () => {
  serve({ ...nycBrief, suggests: nycBrief.suggests.slice(0, 2), suggestsNote: '1 more action did not fit here: see Actions.' });
  const suggests = within(await openBrief()).getByLabelText('Suggests');
  expect(within(suggests).getAllByRole('listitem')).toHaveLength(2);
  expect(suggests).toHaveTextContent('1 more action did not fit here: see Actions.');
  expect(suggests).not.toHaveTextContent('no action passed its checks');
});

test('a measured forecast reads as two errors side by side, never as a gain', () => {
  expect(plainMeasured('Measured on your data, the rides forecast is off by 17.5% a zone-hour for days 1 to 7, a gain of 23.2% over the same hour a week earlier, and off by 18.5% for days 8 to 14, a gain of 28.6%.'))
    .toBe('Measured on your data, the rides forecast is off by 17.5% a zone-hour for days 1 to 7; the same hour a week earlier is off by 22.8%. For days 8 to 14 it is off by 18.5%; the same hour a week earlier is off by 25.9%.');
  const failed = 'Measured on your data, the rides forecast did not beat the same hour a week earlier, so it uses that pattern.';
  expect(plainMeasured(failed)).toBe(failed);
});

test('a learnt line links to its recipe, but not to a test recipe', async () => {
  const learnt = (rid: string) => ({ ...nycBrief, learnt: [{ text: 'Measured on your data, the rides forecast is off by 17.5% a zone-hour for days 1 to 7, a gain of 23.2% over the same hour a week earlier.', strength: 'model_checked', link: `/data/nyc_yellow/recipes/${rid}` }] });
  const recipes = [{ recipeId: 'live-one', title: 'Busy zone-hours', purpose: 'forecast' }, { recipeId: 'lane-t', title: 'Lane T', purpose: 'forecast', test: true }];
  serve(learnt('live-one'));
  server.use(http.get(`${API}/families/nyc_yellow/recipes`, () => HttpResponse.json({ recipes })));
  const brief = await openBrief();
  expect(await within(brief).findByRole('link', { name: 'See the recipe' })).toHaveAttribute('href', '/data/nyc_yellow/recipes/live-one');
  expect(brief).toHaveTextContent('the same hour a week earlier is off by 22.8%');
});

test('a learnt line measured on a test recipe gets no recipe link', async () => {
  const brief = { ...nycBrief, learnt: [{ text: 'A fact.', strength: 'model_checked', link: '/data/nyc_yellow/recipes/lane-t' }] };
  serve(brief);
  server.use(http.get(`${API}/families/nyc_yellow/recipes`, () => HttpResponse.json({ recipes: [{ recipeId: 'lane-t', title: 'Lane T', purpose: 'forecast', test: true }] })));
  const region = await openBrief();
  await within(region).findByText('A fact.');
  expect(within(region).queryByRole('link', { name: 'See the recipe' })).not.toBeInTheDocument();
});
