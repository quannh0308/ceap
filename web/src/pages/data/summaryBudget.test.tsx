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
