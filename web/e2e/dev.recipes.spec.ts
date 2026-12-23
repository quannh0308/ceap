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

const RAW = [
  { kind: 'person id', re: /\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b/ },
  { kind: 'ISO time', re: /\b\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2})?\b/ },
  { kind: 'raw key or table', re: /\b[a-z]+(?:_[a-z0-9]+)+\b/ },
  { kind: 'raw map', re: /\bmap\[/ },
  { kind: 'reason key', re: /\b[a-z]+:[a-z]/ },
  { kind: 'rule expression', re: /\b[a-z][a-z_]*\s?(?:>=|<=|!=|=)\s?'?[\w.]|\bis not null\b/i },
  { kind: 'metric code', re: /\b(?:PR-AUC|AUC|WAPE|MAE|RMSE|PSI)\b/ },
  { kind: 'repeated phrase', re: /\b([a-z][a-z'-]*(?: [a-z][a-z'-]*){0,5}) \1\b/i },
  { kind: 'units where the recipe has its own noun', re: /\bunits?\b/ },
];
const STOCK = ['Builds the inputs the model sees.', 'Trains a new model.', 'Checks the new model against its bar.', 'Reads the rows the model learns from.', 'It learns again only when you start it.'];

async function rawWords(page: Page, recipe = true): Promise<string[]> {
  const text = await page.locator('main').innerText();
  const hits = RAW.filter((r) => recipe || !r.kind.startsWith('units')).flatMap((r) => {
    const m = r.re.exec(text);
    return m ? [`${r.kind}: ${m[0]} in "${text.slice(Math.max(0, m.index - 60), m.index + m[0].length + 30).replace(/\s+/g, ' ')}"`] : [];
  });
  const passedStock = await page.locator('.block-card.block-passed .block-sentence').allInnerTexts();
  const chip = /Its last measure beat the baseline/.test(text) && !/Beat the baseline/.test(text) ? ['a measure that beat the baseline shows no verdict chip'] : [];
  return [...hits, ...chip, ...passedStock.filter((s) => STOCK.includes(s.trim())).map((s) => `stock text on a passed block: ${s}`)];
}

async function refusedNotStarted(page: Page): Promise<string[]> {
  const refused = page.locator('[id^="flow-"]').filter({ hasText: 'CEAP refused the last run' });
  const texts = await refused.allInnerTexts();
  return texts.filter((t) => /Not started|✓ Done/.test(t)).map((t) => `a refused flow shows steps as not started or done: ${t.split('\n')[0]}`);
}

const ONE_PLURAL = /(?<![\d.,])\b1 (?!(?:is|was|has|does|this|its|plus|as|us)\b)(?![a-z]*ss\b)[a-z]+s\b/;

for (const width of [1280, 390]) {
  test(`no recipe page, block page or Pipeline at ${width} px shows a raw id, key, ISO time or stock text`, async ({ page }) => {
    test.setTimeout(15 * 60_000);
    const errors: string[] = [];
    page.on('console', (m) => { if (m.type() === 'error') errors.push(m.text()); });
    page.on('pageerror', (e) => errors.push(e.message));
    await page.setViewportSize({ width, height: 900 });
    const families = new Set<string>();
    for (const ref of recipes) {
      const [family, rid] = ref.split('/');
      families.add(family);
      await page.goto(`/data/${family}/recipes/${rid}`);
      await expect(page.getByRole('region', { name: 'Learn chain' })).toBeVisible({ timeout: 30_000 });
      expect.soft(await rawWords(page), `${rid}`).toEqual([]);
      for (const block of ['data', 'features', 'target', 'train', 'judge', 'accept', 'score', 'store', 'monitor', 'filter', 'select', 'arm', 'send', 'measure']) {
        await page.goto(`/data/${family}/recipes/${rid}?block=${block}`);
        await expect(page.getByRole('region', { name: 'Block detail' })).toBeVisible({ timeout: 30_000 });
        expect.soft(await rawWords(page), `${rid} ${block}`).toEqual([]);
      }
    }
    for (const family of families) {
      await page.goto(`/data/${family}/pipeline`);
      await expect(page.getByRole('heading', { name: /^Flows CEAP runs/ })).toBeVisible({ timeout: 30_000 });
      expect.soft(await rawWords(page, false), `${family} pipeline`).toEqual([]);
      expect.soft(await refusedNotStarted(page), `${family} pipeline`).toEqual([]);
      await noSideScroll(page);
      if (shots) await page.screenshot({ path: `${shots}/dev-pipeline-${family}-${width}.png`, fullPage: true });
      await page.goto(`/data/${family}/quality`);
      await expect(page.locator('.issue-row').first()).toBeVisible({ timeout: 60_000 });
      const quality = await page.locator('main').innerText();
      const one = ONE_PLURAL.exec(quality);
      expect.soft(one ? quality.slice(Math.max(0, one.index - 80), one.index + 30).replace(/\s+/g, ' ') : '', `${family} quality count noun`).toBe('');
      const labels = await page.locator('.issue-row strong').allInnerTexts();
      expect.soft(labels.filter((l, i) => labels.indexOf(l) !== i), `${family} quality labels that read the same`).toEqual([]);
      await noSideScroll(page);
      if (shots) await page.screenshot({ path: `${shots}/dev-quality-${family}-${width}.png`, fullPage: true });
    }
    expect(errors).toEqual([]);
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

const writeRecipe = process.env.CEAP_E2E_WRITE_RECIPE ?? '';

test('every owner write the recipe list offers works live: Hide, read back, Show it again, read back', async ({ page }) => {
  test.skip(!writeRecipe, 'needs CEAP_E2E_WRITE_RECIPE, a family/recipe to hide and show again');
  const [family, rid] = writeRecipe.split('/');
  const row = () => page.locator('li.recipe-row').filter({ has: page.locator(`a[href$="/recipes/${rid}"]`) });
  const open = async () => {
    await page.goto(`/data/${family}/recipes`);
    await expect(page.getByRole('heading', { level: 1, name: 'Model recipes' })).toBeVisible({ timeout: 30_000 });
    await expect(row()).toHaveCount(1, { timeout: 30_000 });
  };
  await open();
  await row().getByRole('button', { name: 'Hide' }).click();
  const show = () => row().locator('button', { hasText: 'Show it again' });
  await expect(show()).toBeAttached({ timeout: 30_000 });
  await expect(page.getByRole('alert')).toHaveCount(0);
  await open();
  await expect(show()).toBeAttached();
  if (shots) await page.screenshot({ path: `${shots}/dev-hide-${rid}.png`, fullPage: true });
  await page.locator('summary', { hasText: /^Hidden recipes/ }).click();
  await show().click();
  await expect(row().getByRole('button', { name: 'Hide' })).toBeAttached({ timeout: 30_000 });
  await open();
  await expect(row().getByRole('button', { name: 'Hide' })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

const TEST_WORK = /\b(?:Lane [A-Z0-9]+\b|Fixture |S50)/;

for (const width of [1280, 390]) {
  test(`no list surface at ${width} px shows test work outside its test fold`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    for (const [path, ready] of [['/', 'Your programs'], ['/programs', 'Programs'], ['/models', 'Model portfolio'], ['/reports', 'Reports']] as const) {
      await page.goto(path);
      await expect(page.getByRole('heading', { name: ready }).first()).toBeVisible({ timeout: 60_000 });
      await page.waitForLoadState('networkidle');
      const shown = await page.locator('main').evaluate((m) => {
        const clone = m.cloneNode(true) as HTMLElement;
        clone.querySelectorAll('details').forEach((d) => d.remove());
        return clone.innerText;
      });
      expect(TEST_WORK.exec(shown)?.[0] ?? '', `${path} at ${width} px`).toBe('');
      await noSideScroll(page);
      if (shots) await page.screenshot({ path: `${shots}/dev-surface${path.replace(/\//g, '-')}-${width}.png`, fullPage: true });
    }
  });
}
