import { readFileSync } from 'node:fs';
import { expect, test, type Page } from '@playwright/test';

const nycBrief = readFileSync(new URL('../src/test/fixtures/written-brief/nyc_yellow.json', import.meta.url), 'utf8');

/** serveBrief answers the written-brief read with the NYC Yellow fixture, so the layout is measured on the longest proof brief. */
async function serveBrief(page: Page) {
  await page.context().route('**/families/*/written-brief', (route) => route.fulfill({ status: 200, contentType: 'application/json', body: nycBrief }));
}

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
  await serveBrief(page);
});

/** briefWordsAbove counts the brief's words a reader sees above the fold: drawn text whose box starts above the viewport bottom or the fixed bottom bar over it. */
function briefWordsAbove(page: Page): Promise<number> {
  return page.evaluate(() => {
    const brief = document.querySelector('.written-brief');
    if (!brief) return -1;
    const bars = Array.from(document.querySelectorAll('body *')).filter((e) => getComputedStyle(e).position === 'fixed' && Math.round(e.getBoundingClientRect().bottom) >= window.innerHeight && e.getBoundingClientRect().height > 0);
    const fold = Math.min(window.innerHeight, ...bars.map((e) => e.getBoundingClientRect().top));
    const walker = document.createTreeWalker(brief, NodeFilter.SHOW_TEXT);
    let words = 0;
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const range = document.createRange();
      range.selectNodeContents(node);
      const box = range.getBoundingClientRect();
      if (!node.parentElement?.checkVisibility() || box.height === 0 || box.top >= fold) continue;
      words += (node.textContent ?? '').split(/\s+/).filter((w) => /[\p{L}\p{N}]/u.test(w)).length;
    }
    return words;
  });
}

test('at 1280 px the Summary opens with the brief and stays under the 1,900 px bar', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto('/data/olist_orders');
  const brief = page.getByRole('region', { name: "CEAP's brief" });
  await expect(brief).toContainText('CEAP analysed NYC Yellow');
  await expect(page.getByRole('region', { name: 'Data story' })).toBeVisible();
  await page.waitForLoadState('networkidle');
  const bottom = await page.locator('.summary').evaluate((e) => Math.round(e.getBoundingClientRect().bottom + window.scrollY));
  console.info(`1280 px Summary bottom ${bottom}`);
  expect(bottom).toBeLessThanOrEqual(1900);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(1280);
});

test('at 390 x 844 px the brief stacks, shows at most 120 words above the fold and never scrolls sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/data/olist_orders');
  const brief = page.getByRole('region', { name: "CEAP's brief" });
  await expect(brief).toContainText('CEAP analysed NYC Yellow');
  await expect(brief.getByLabel('Built')).toHaveCount(0);
  await expect(brief.getByLabel('Learnt').getByText('2 more')).toBeVisible();
  await page.waitForLoadState('networkidle');
  const above = await briefWordsAbove(page);
  console.info(`390 px: ${above} brief words above the fold`);
  expect(above).toBeGreaterThan(0);
  expect(above).toBeLessThanOrEqual(120);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
  await page.evaluate(() => localStorage.setItem('ceap.pipelineView', 'engineer'));
  await page.reload();
  await expect(brief.getByLabel('Built')).toContainText('Built 11 tables, 37.6 GB. More');
  await brief.getByLabel('Costs').getByText('More').click();
  await expect(brief.getByLabel('Costs')).toContainText('Not counted: the API');
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
});
