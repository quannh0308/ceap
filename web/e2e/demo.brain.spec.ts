import { expect, test } from '@playwright/test';

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
});

test('open what CEAP learned, read a model, learn again and see the chance in the Why panel', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto('/data/olist_orders');
  const menu = page.getByRole('navigation', { name: 'Data sections' });
  await menu.getByRole('link', { name: /^What CEAP learned/ }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'What CEAP learned' })).toBeVisible();
  const risk = page.getByRole('region', { name: 'The order gets a 1 or 2 star review' });
  await expect(risk).toContainText('Good enough to use: finds 80% more');
  await expect(page.getByRole('region', { name: 'Learning loop' }).getByRole('listitem')).toHaveCount(5);
  await page.getByRole('button', { name: 'Learn again' }).click();
  await expect(page.getByText('CEAP is learning from the latest outcomes.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Learn again' })).toBeEnabled({ timeout: 10_000 });
  await expect(risk).toContainText('In use');
  await menu.getByRole('link', { name: /^Actions/ }).click();
  await expect(page.getByRole('region', { name: 'Why this action' })).toContainText('Expected outcomes: about 42 reviews');
});

test('the brain page fits a phone without sideways scroll', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/data/olist_orders/brain');
  await expect(page.getByRole('region', { name: 'The order gets a 1 or 2 star review' })).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
});
