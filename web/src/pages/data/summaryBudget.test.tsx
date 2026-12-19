import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import fixture from '../../test/fixtures/nyc_yellow.json';
import nycBrief from '../../test/fixtures/written-brief/nyc_yellow.json';
import cardBrief from '../../test/fixtures/written-brief/card_history.json';
import paysimBrief from '../../test/fixtures/written-brief/paysim_full.json';
import telcoBrief from '../../test/fixtures/written-brief/telco_subscribers.json';
import finBrief from '../../test/fixtures/written-brief/fin_account.json';
import hdfsBrief from '../../test/fixtures/written-brief/hdfs_1b.json';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

type Routes = Record<string, unknown>;

function serveFixture(routes: Routes) {
  server.use(
    ...Object.entries(routes).map(([path, body]) => http.get(`${API}${path}`, () => HttpResponse.json(body as Record<string, unknown>))),
    http.get(`${API}/*`, () => HttpResponse.json({ code: 'not_found', message: 'not in the fixture', details: [] }, { status: 404 })),
  );
}

function hidden(el: Element): boolean {
  return el.tagName.toLowerCase() === 'title' || el.classList.contains('cd-run-hover') || el.classList.contains('visually-hidden') || el.getAttribute('aria-hidden') === 'true';
}

function folded(parent: Element, child: Element): boolean {
  return parent.tagName === 'DETAILS' && !(parent as HTMLDetailsElement).open && child.tagName !== 'SUMMARY';
}

function words(text: string | null): number {
  return (text ?? '').split(/\s+/).filter((w) => /[\p{L}\p{N}]/u.test(w)).length;
}

/** visibleText is the text a reader sees, with the same rules as visibleWords. */
export function visibleText(el: Element): string {
  if (hidden(el)) return '';
  return Array.from(el.childNodes).map((child) => {
    if (child.nodeType === Node.TEXT_NODE) return child.textContent ?? '';
    return child.nodeType === Node.ELEMENT_NODE && !folded(el, child as Element) ? ` ${visibleText(child as Element)}` : '';
  }).join('');
}

/** visibleWords counts the words a reader sees: closed folds, chart tooltips, hover-only run lines and screen-reader text stay out. */
export function visibleWords(el: Element): number {
  if (hidden(el)) return 0;
  let n = 0;
  for (const child of Array.from(el.childNodes)) {
    if (child.nodeType === Node.TEXT_NODE) n += words(child.textContent);
    else if (child.nodeType === Node.ELEMENT_NODE && !folded(el, child as Element)) n += visibleWords(child as Element);
  }
  return n;
}

/** LANE_GUI_WORDS is the nyc_yellow Summary's visible word bar from the spec 48 GUI lane (2bbbdd62); spec 49 keeps it with the brief on top. */
export const LANE_GUI_WORDS = 475;

/** BRIEF_WORDS and REST_WORDS split the bar: the brief takes at most 260 words, everything under it at most 215. */
export const BRIEF_WORDS = 260;
export const REST_WORDS = 215;

/** SECTION_WORDS are the brief's section budgets of Requirement 1.5, keyed by each section's accessible name. */
export const SECTION_WORDS: Record<string, number> = { Analysed: 48, Learnt: 63, Built: 20, 'Runs on its own': 28, Costs: 22, Suggests: 62 };

/** MEASURED is the split this test measured on the nyc_yellow fixture with the NYC Yellow brief, 19 Dec: brief 246, rest 182, total 428. */
export const MEASURED = { brief: 246, rest: 182, total: 428 };

const BRIEFS: Record<string, unknown> = { nyc_yellow: nycBrief, card_history: cardBrief, paysim_full: paysimBrief, telco_subscribers: telcoBrief, fin_account: finBrief, hdfs_1b: hdfsBrief };

interface Split { total: number; brief: number; rest: number; sections: Record<string, number>; version: number }

function withBrief(brief: unknown, routes: Routes = fixture.routes): Routes {
  return { ...routes, '/families/nyc_yellow/written-brief': brief };
}

async function measure(routes: Routes): Promise<Split> {
  serveFixture(routes);
  const { container } = renderApp('/data/nyc_yellow');
  await screen.findByRole('region', { name: 'Data story' });
  await screen.findByRole('region', { name: 'What CEAP understood' });
  await screen.findByText(/^CEAP analysed/);
  await new Promise((r) => setTimeout(r, 50));
  const summary = container.querySelector('.summary');
  const card = screen.getByRole('region', { name: "CEAP's brief" });
  if (!summary) throw new Error('no summary');
  const sections = Object.fromEntries(Object.keys(SECTION_WORDS).map((name) => [name, visibleWords(card.querySelector(`[aria-label="${name}"]`) as Element)]));
  const total = visibleWords(summary);
  const brief = visibleWords(card);
  return { total, brief, rest: total - brief, sections, version: visibleWords(card.querySelector('.brief-version') as Element) };
}

test.each(Object.keys(BRIEFS))('the %s brief keeps every section budget, the brief bar and the Summary bar with folds closed', async (family) => {
  const split = await measure(withBrief(BRIEFS[family]));
  console.info(`${family}: total ${split.total}, brief ${split.brief}, rest ${split.rest}, sections ${JSON.stringify(split.sections)}, version ${split.version}`);
  for (const [name, budget] of Object.entries(SECTION_WORDS)) expect(split.sections[name], name).toBeLessThanOrEqual(budget);
  expect(split.version).toBeLessThanOrEqual(15);
  expect(split.brief).toBeLessThanOrEqual(BRIEF_WORDS);
  expect(split.rest).toBeLessThanOrEqual(REST_WORDS);
  expect(split.total).toBeLessThan(LANE_GUI_WORDS);
});

test('the NYC Yellow split is the one recorded in MEASURED', async () => {
  const split = await measure(withBrief(nycBrief));
  expect({ brief: split.brief, rest: split.rest, total: split.total }).toEqual(MEASURED);
});

test('the picture of what CEAP understood sits in a closed fold under the evidence, and the evidence opens item by item', async () => {
  await measure(withBrief(nycBrief));
  const fold = screen.getByRole('region', { name: 'What CEAP understood' }).closest('details');
  expect(fold).not.toBeNull();
  expect(fold?.open).toBe(false);
  expect(fold?.querySelector('summary')?.textContent).toBe('What CEAP understood');
  const evidence = screen.getByRole('region', { name: 'The evidence' });
  expect(evidence.compareDocumentPosition(fold as Node) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  const findings = screen.getByRole('region', { name: 'What the models found' });
  expect(findings.querySelectorAll('li')).toHaveLength(1);
  await userEvent.click(screen.getByRole('button', { name: '3 more' }));
  expect(screen.getByRole('region', { name: 'What the models found' }).querySelectorAll('li')).toHaveLength(4);
});

test('the Summary opens with the brief: no subtitle, no headline tiles, no Suggested actions and no What CEAP learned', async () => {
  await measure(withBrief(nycBrief));
  const summary = document.body.querySelector('.summary') as Element;
  expect(summary.children[1].getAttribute('aria-label')).toBe("CEAP's brief");
  expect(summary.querySelector('.page-subtitle')).toBeNull();
  expect(screen.queryByRole('list', { name: 'Headline numbers' })).toBeNull();
  expect(screen.queryByRole('region', { name: 'Suggested actions' })).toBeNull();
  expect(screen.queryByRole('region', { name: 'What CEAP learned' })).toBeNull();
  expect(screen.getByRole('region', { name: 'Data quality' })).toHaveTextContent('CEAP can fix this: Write status columns on every taxi ride');
  const story = screen.getByRole('region', { name: 'Data story' });
  expect(story).not.toHaveTextContent('Rides fell 25.9%');
  expect(story).not.toHaveTextContent('10.5 mph');
  const load = screen.getByRole('region', { name: 'How long the load took' });
  expect(load.closest('details')?.querySelector('summary')?.textContent).toBe('More');
});

test('without findings the card is not drawn and the Summary stays within the bar', async () => {
  const split = await measure(withBrief(nycBrief, { ...fixture.routes, '/families/nyc_yellow/findings': { id: 'nyc_yellow', items: [], skipped: [] } }));
  expect(screen.queryByRole('region', { name: 'What the models found' })).toBeNull();
  console.info(`nyc_yellow Summary with no findings: total ${split.total}, rest ${split.rest}`);
  expect(split.total).toBeLessThan(LANE_GUI_WORDS);
});

test('the customer view of the Summary names no table id', async () => {
  await measure(withBrief(nycBrief));
  const summary = document.body.querySelector('.summary');
  const text = summary ? visibleText(summary) : '';
  for (const table of ['nyc_yellow', 'taxi_zones', 'weather_central_park', 'fhv_trips', 'ds_', '__cube']) expect(text).not.toContain(table);
});
