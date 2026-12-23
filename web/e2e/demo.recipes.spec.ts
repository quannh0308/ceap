import { expect, test } from '@playwright/test';

const shots = process.env.CEAP_RECIPE_SHOTS ?? '';

test.beforeEach(async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
});

for (const width of [1280, 390]) {
  test(`the recipe page at ${width} px shows the chains, approves a list, rolls back and never scrolls sideways`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/data/olist_orders/recipes');
    await page.getByRole('link', { name: 'Busy zone-hours in the next 7 days' }).click();
    await expect(page.getByText(/Live: version 1, model 3/)).toBeVisible();
    const score = page.getByRole('region', { name: 'Pick targets chain' });
    await expect(score.getByRole('listitem', { name: 'Filter block' })).toContainText('Left out: 40 in cool-down, 12 opted out.');
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    if (shots) await page.screenshot({ path: `${shots}/recipe-${width}.png`, fullPage: true });
    await score.getByRole('listitem', { name: 'Send block' }).getByRole('button', { name: 'Approve and send' }).click();
    await expect(score.getByRole('listitem', { name: 'Send block' })).toContainText('Passed');
    await page.getByRole('region', { name: 'Changes' }).getByRole('button', { name: 'Roll back to model 2' }).click();
    await expect(page.getByText(/Live: version 1, model 2/)).toBeVisible();
    await score.getByRole('listitem', { name: 'Select block' }).getByRole('link', { name: 'Open or change' }).click();
    await expect(page.getByRole('region', { name: 'Live against proposed' })).toContainText('how many: 10 becomes 12');
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    if (shots) await page.screenshot({ path: `${shots}/recipe-block-${width}.png`, fullPage: true });
    await expect(page.locator('body')).not.toContainText(/\/families\/|SageMaker|Step Functions/);
  });
}

for (const width of [1280, 390]) {
  test(`the Pipeline at ${width} px shows each step of a refused run as Refused with the reason`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto('/data/olist_orders/pipeline');
    const flow = page.locator('#flow-recipe-train-club-renewal');
    await expect(flow).toBeVisible({ timeout: 30_000 });
    await expect(flow.getByText('Refused').first()).toBeVisible();
    await expect(flow).toContainText('the train window has 12 positives');
    await expect(flow).not.toContainText(/Not started|✓ Done/);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
    if (shots) await flow.screenshot({ path: `${shots}/pipeline-refused-${width}.png` });
  });
}
