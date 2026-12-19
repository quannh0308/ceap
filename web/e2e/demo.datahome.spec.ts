import { expect, test } from '@playwright/test';

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
});

test('open the Olist family, read the summary, filter products, start a campaign and see it running', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto('/data');
  await page.getByRole('region', { name: 'Olist store (1 table)' }).getByRole('link', { name: 'Olist orders' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Olist store' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Suggested actions' }).getByRole('button', { name: 'Start daily campaign' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Data story' })).toBeVisible();
  const summary = await page.locator('.summary').boundingBox();
  expect((summary?.y ?? 0) + (summary?.height ?? 0)).toBeLessThanOrEqual(1900);
  const menu = page.getByRole('navigation', { name: 'Data sections' });
  await menu.getByRole('link', { name: /^Products/ }).click();
  await page.getByRole('button', { name: 'No review (162)' }).click();
  await expect(page.getByText('1\u201325 of 162')).toBeVisible();
  const boxes = page.getByRole('checkbox');
  await boxes.nth(0).check();
  await boxes.nth(1).check();
  await page.getByRole('button', { name: 'Start campaign for selected' }).click();
  await expect(page.getByText('Review campaign for products with none: running for 2 products')).toBeVisible();
  await menu.getByRole('link', { name: /^Actions/ }).click();
  await expect(menu.getByRole('link', { name: 'Actions 1 running' })).toBeVisible();
  const first = page.getByRole('group', { name: 'Suggested actions' }).getByRole('listitem').first();
  await expect(first).toContainText('Review campaign for products with none');
  await expect(first).toContainText('Running');
});

test('the data home picks sections from a list on a phone and never scrolls sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/data/olist_orders');
  await expect(page.getByRole('heading', { level: 1, name: 'Olist store' })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Data sections' })).toBeHidden();
  for (const [section, heading] of [['products', 'Products'], ['actions', 'Actions'], ['customers', 'Customers'], ['', 'Olist store']]) {
    await page.getByRole('combobox', { name: 'Section' }).selectOption(section);
    await expect(page.getByRole('heading', { level: 1, name: heading })).toBeVisible();
    await page.waitForLoadState('networkidle');
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), section).toBeLessThanOrEqual(0);
  }
});

test('the Evidence link of a model finding opens its model page, which says what it found and how CEAP checked it', async ({ page }) => {
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/data/olist_orders');
    await page.getByRole('region', { name: 'What the models found' }).getByRole('link', { name: 'Evidence' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Groups' })).toBeVisible();
    await expect(page.getByRole('region', { name: 'What it found' })).toContainText('One-time buyers: 61,200 customers.');
    await expect(page.getByRole('region', { name: 'How CEAP knows' })).toContainText('the bar is 0.80');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.getByRole('navigation', { name: 'Models' }).getByRole('link', { name: 'Forecast' }).click();
    await expect(page.getByRole('region', { name: 'What it found' })).toContainText('No forecast: the orders end in Oct 2018.');
  }
});
