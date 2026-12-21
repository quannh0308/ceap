import { expect, test, type Page } from '@playwright/test';

const email = process.env.CEAP_SMOKE_EMAIL ?? '';
const password = process.env.CEAP_SMOKE_PASSWORD ?? '';
const recipes = (process.env.CEAP_E2E_RECIPES ?? '').split(',').filter(Boolean);
const rollback = process.env.CEAP_E2E_ROLLBACK_RECIPE ?? '';
const shots = process.env.CEAP_RECIPE_SHOTS ?? '';

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByLabel('User').fill(email);
  await page.getByLabel('Password').fill(password);
  await page.getByRole('button', { name: 'Sign in with password' }).click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible({ timeout: 30_000 });
}

async function noSideScroll(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
}

test.beforeEach(async ({ page }) => {
  test.skip(!email || !password || recipes.length === 0, 'needs CEAP_SMOKE_EMAIL, CEAP_SMOKE_PASSWORD and CEAP_E2E_RECIPES (family/recipe,...)');
  await signIn(page);
});

for (const width of [1280, 390]) {
  test(`each recipe page at ${width} px shows its chains, its changes and links to the Pipeline tab`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    for (const ref of recipes) {
      const [family, rid] = ref.split('/');
      await page.goto(`/data/${family}/recipes`);
      await expect(page.getByRole('heading', { level: 1, name: 'Model recipes' })).toBeVisible({ timeout: 30_000 });
      await page.goto(`/data/${family}/recipes/${rid}`);
      await expect(page.getByRole('region', { name: 'Learn chain' })).toBeVisible({ timeout: 30_000 });
      await expect(page.getByRole('region', { name: 'Pick targets chain' })).toBeVisible();
      await expect(page.getByRole('region', { name: 'Changes' })).toBeVisible();
      await expect(page.locator('main')).not.toContainText(/\/families\/|SageMaker|Step Functions|undefined|NaN/);
      await noSideScroll(page);
      if (shots) await page.screenshot({ path: `${shots}/dev-${rid}-${width}.png`, fullPage: true });
      const scored = (await page.getByRole('region', { name: 'Pick targets chain' }).getByRole('link', { name: 'See it on the Pipeline tab' }).count()) > 0;
      const [chain, kind] = scored ? ['Pick targets chain', 'score'] : ['Learn chain', 'train'];
      await page.getByRole('region', { name: chain }).getByRole('link', { name: 'See it on the Pipeline tab' }).click();
      await expect(page).toHaveURL(new RegExp(`/data/${family}/pipeline#flow-recipe-${kind}-${rid}$`));
      const flow = page.locator(`#flow-recipe-${kind}-${rid}`);
      await expect(flow).toBeVisible({ timeout: 30_000 });
      await expect(flow.getByRole('link').first()).toHaveAttribute('href', new RegExp(`/data/${family}/recipes/${rid}`));
      await noSideScroll(page);
      if (shots) await flow.screenshot({ path: `${shots}/dev-pipeline-${rid}-${width}.png` });
    }
  });
}

const measured = process.env.CEAP_E2E_MEASURED ?? '';

test('the Summary keeps the busy-zone practice not checked and states the measured forecast as its own fact', async ({ page }) => {
  test.skip(!measured, 'needs CEAP_E2E_MEASURED, family:number,number,... from the live forecast judge output');
  const [family, numbers] = measured.split(':');
  await page.goto(`/data/${family}`);
  const fact = page.getByText(/^Measured on your data/);
  await expect(fact).toBeVisible({ timeout: 60_000 });
  for (const n of numbers.split(',')) await expect(fact).toContainText(n);
  const action = page.getByRole('listitem').filter({ hasText: 'busy here now' }).first();
  await expect(action).toBeVisible();
  await expect(action).not.toContainText('Measured on your data');
  if (process.env.CEAP_E2E_NOT_CHECKED === '1') await expect(action).toContainText('not checked on your data');
  if (shots) await page.screenshot({ path: `${shots}/dev-summary-${family}.png`, fullPage: true });
});

test('one click rolls a recipe back to the version or model it replaced', async ({ page }) => {
  test.skip(!rollback, 'needs CEAP_E2E_ROLLBACK_RECIPE, a family/recipe whose newest move can be undone');
  const [family, rid] = rollback.split('/');
  await page.goto(`/data/${family}/recipes/${rid}`);
  const changes = page.getByRole('region', { name: 'Changes' });
  const back = changes.getByRole('button', { name: /^Roll back to (version|model) \d+$/ });
  await expect(back).toBeVisible({ timeout: 30_000 });
  const label = (await back.textContent()) ?? '';
  const [, kind, n] = /Roll back to (version|model) (\d+)/.exec(label) ?? [];
  await back.click();
  await expect(changes.getByText('Rolled back. The next run uses the earlier version.')).toBeVisible({ timeout: 30_000 });
  await expect(page.getByText(new RegExp(kind === 'model' ? `model ${n},` : `Live: version ${n},`))).toBeVisible({ timeout: 30_000 });
  if (shots) await page.screenshot({ path: `${shots}/dev-rollback-${rid}.png`, fullPage: true });
});
