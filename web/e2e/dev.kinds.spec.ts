import { expect, test, type Page } from '@playwright/test';
import { CHART_CARDS } from '../src/components/charts/fixtures';

const email = process.env.CEAP_SMOKE_EMAIL ?? '';
const password = process.env.CEAP_SMOKE_PASSWORD ?? '';
const families = (process.env.CEAP_E2E_FAMILIES ?? '').split(',').filter(Boolean);
const recipes = (process.env.CEAP_E2E_RECIPES ?? '').split(',').filter(Boolean);
const models = (process.env.CEAP_E2E_MODELS ?? '').split(',').filter(Boolean);
const shots = process.env.CEAP_KINDS_SHOTS ?? '';

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByLabel('User').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in with password' }).click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible({ timeout: 30_000 });
}

function watchErrors(page: Page): string[] {
  const errors: string[] = [];
  page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text().slice(0, 300)); });
  page.on('pageerror', (e) => errors.push(String(e).slice(0, 300)));
  return errors;
}

async function settle(page: Page, path: string, width: number, name: string) {
  await page.goto(path);
  await page.waitForLoadState('networkidle', { timeout: 60_000 }).catch(() => undefined);
  await expect(page.locator('main')).not.toContainText(/undefined|NaN|\[object Object\]/);
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
  if (shots) await page.screenshot({ path: `${shots}/${name}-${width}.png`, fullPage: true });
}

test.beforeEach(async ({ page }) => {
  test.skip(!email || !password, 'needs CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD');
  await signIn(page);
});

for (const width of [1280, 390]) {
  test(`Settings, Columns, recipe and model pages load at ${width} px with no console error`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const errors = watchErrors(page);
    await settle(page, '/settings/compute', width, 'settings-compute');
    await expect(page.getByRole('heading', { name: 'Compute budget' })).toBeVisible({ timeout: 30_000 });
    await expect(page.getByRole('heading', { name: 'Quotas' })).toBeVisible();
    for (const family of families) {
      await settle(page, `/data/${family}/details/columns`, width, `columns-${family}`);
      await expect(page.locator('main')).toContainText(/Columns|What each column means/, { timeout: 30_000 });
      await expect(page.locator('.input-kinds')).toContainText(/Kind of input: not recorded|CEAP (found|reads)/);
    }
    for (const ref of recipes) {
      const [family, rid] = ref.split('/');
      await settle(page, `/data/${family}/recipes/${rid}`, width, `recipe-${rid}`);
      await expect(page.getByRole('region', { name: 'Changes' })).toBeVisible({ timeout: 30_000 });
      await expect(page.getByRole('region', { name: 'How it learns' })).toContainText(/Not recorded|winner|won|refused/);
    }
    for (const ref of models) {
      await settle(page, `/models/${encodeURIComponent(ref)}`, width, `model-${ref.replace(/\W+/g, '_')}`);
      await expect(page.getByRole('heading', { name: 'How good it is' })).toBeVisible({ timeout: 30_000 });
    }
    expect(errors).toEqual([]);
  });

  test(`each new chart kind renders from a fixture card at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const errors = watchErrors(page);
    for (const card of CHART_CARDS) {
      await page.route('**/models/*/view', (route) => route.fulfill({ json: card }));
      await settle(page, `/models/${encodeURIComponent(card.ref)}`, width, `chart-${card.chart.kind}`);
      const chart = page.locator('.card', { has: page.getByRole('heading', { name: 'The chart for this kind of model' }) });
      await expect(chart.locator('.confusion, .saliency, .clips')).toBeVisible({ timeout: 30_000 });
      await expect(chart).toContainText('Drawn from the judge step test rows.');
      await page.unroute('**/models/*/view');
    }
    expect(errors).toEqual([]);
  });
}
