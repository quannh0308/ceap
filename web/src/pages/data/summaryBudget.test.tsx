import { screen } from '@testing-library/react';
import { http, HttpResponse } from 'msw';
import fixture from '../../test/fixtures/nyc_yellow.json';
import { API, renderApp, server, useMockServer } from '../../test/render';

useMockServer();

type Routes = Record<string, unknown>;

/** PRE_48_WORDS is the nyc_yellow Summary's visible word count on develop 694b4da (before spec 48), measured on this fixture. */
export const PRE_48_WORDS = 792;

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

async function summaryWords(routes: Routes): Promise<number> {
  serveFixture(routes);
  const { container } = renderApp('/data/nyc_yellow');
  await screen.findByRole('region', { name: 'Data story' });
  await screen.findByRole('region', { name: 'What CEAP understood' });
  await new Promise((r) => setTimeout(r, 50));
  const summary = container.querySelector('.summary');
  if (!summary) throw new Error('no summary');
  const parts = Array.from(summary.children).map((c) => `${c.getAttribute('aria-label') ?? c.querySelector('[aria-label]')?.getAttribute('aria-label') ?? c.className}=${visibleWords(c)}`);
  console.info(`sections: ${parts.join(' | ')}`);
  return visibleWords(summary);
}

test('the nyc_yellow Summary holds no more words with the models card than before spec 48', async () => {
  const words = await summaryWords(fixture.routes);
  expect(screen.getByRole('region', { name: 'What the models found' })).toBeInTheDocument();
  expect(screen.queryByText(/The top 15 of 265 zones hold/)).toBeNull();
  console.info(`nyc_yellow Summary: ${words} visible words with 4 findings, pre-48 ${PRE_48_WORDS}`);
  expect(words).toBeLessThanOrEqual(PRE_48_WORDS);
});

test('without findings the card is not drawn and the story keeps its places sentence', async () => {
  const routes = { ...fixture.routes, '/families/nyc_yellow/findings': { id: 'nyc_yellow', items: [], skipped: [] } };
  const words = await summaryWords(routes);
  expect(screen.queryByRole('region', { name: 'What the models found' })).toBeNull();
  console.info(`nyc_yellow Summary: ${words} visible words with no findings`);
  expect(words).toBeLessThanOrEqual(PRE_48_WORDS);
});

/** LANE_GUI_WORDS is the nyc_yellow Summary's visible word count with 4 findings after the spec 48 GUI lane (2bbbdd62). */
export const LANE_GUI_WORDS = 475;

const peakAction = {
  id: 'pp-ab3bfbb2b9e5a8e7', goal: 'Fewer riders caught in forecast traffic peaks', rank: 1, lever: 'move', kind: 'guidance', title: 'Warn riders before forecast traffic peaks',
  where: '10 zone-hours in 6 zones, Tue 3 Jan 16:00 to Thu 5 Jan 14:00', effect: 'Effect unknown, needs a test.', who: "you, through your app's push route",
  next: 'holdout test with matched zone pairs', questionId: '', evidence: [], saw: [], score: 0,
  peak: { kind: 'peak_push', planId: 'pp-ab3bfbb2b9e5a8e7', state: 'proposed', label: 'replay, not a test', route: 'webhook', leadMinutes: 45, slots: [], control: [],
    audience: { rides: 6000, low: 5000, high: 7000, label: 'rides expected, not people reached' }, method: '', measure: '', waits: '', stop: '', feePolicy: false, text: '', sql: '' },
  accept: { can: true },
};

function withPeak(): Routes {
  const proposals = fixture.routes['/datasets/nyc_yellow/proposals'] as { business: unknown[] };
  const business = [peakAction, ...proposals.business.map((b, i) => ({ ...(b as object), rank: i + 2 }))];
  return { ...fixture.routes, '/datasets/nyc_yellow/proposals': { ...proposals, business } };
}

test('the Summary leads with the model-driven action and stays within the GUI lane word count', async () => {
  const words = await summaryWords(withPeak());
  const suggested = screen.getByRole('region', { name: 'Suggested actions' });
  expect(suggested.querySelector('.business-lead strong')?.textContent).toBe('Warn riders before forecast traffic peaks');
  console.info(`nyc_yellow Summary: ${words} visible words with the peak push leading, GUI lane ${LANE_GUI_WORDS}`);
  expect(words).toBeLessThanOrEqual(LANE_GUI_WORDS);
});

test('the customer view of the Summary names no table id', async () => {
  await summaryWords(withPeak());
  const summary = document.body.querySelector('.summary');
  const text = summary ? visibleText(summary) : '';
  for (const table of ['nyc_yellow', 'taxi_zones', 'weather_central_park', 'fhv_trips', 'ds_', '__cube']) expect(text).not.toContain(table);
});
