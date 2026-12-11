import { expect, test, type Page } from '@playwright/test';

export async function walkStages(page: Page, shoot: (stage: number) => Promise<void> = async () => undefined) {
  await page.goto('/');
  await expect(page.getByText('Demo data')).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Stage 1: Deploy' })).toBeVisible();
  await shoot(1);
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Data' }).click();
  await expect(page.getByRole('main').getByRole('link', { name: 'online_retail' })).toBeVisible();
  await shoot(2);
  await page.getByRole('main').getByRole('link', { name: 'online_retail' }).click();
  await expect(page.getByText(/The language model proposed these roles/)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Save the column table' })).toBeVisible();
  await shoot(3);
  await page.getByRole('button', { name: 'Save the column table' }).click();
  await expect(page.getByText('Schema: CONFIRMED')).toBeVisible();
  await page.goto('/programs/new');
  await page.getByLabel('Dataset id').fill('online_retail');
  await page.getByLabel('Template').selectOption('catalog-fill');
  await page.getByRole('button', { name: 'Draft the program' }).click();
  await page.getByRole('button', { name: 'Save the program' }).click();
  await expect(page.getByText('Saved catalog-fill version 2')).toBeVisible();
  await shoot(4);
  await page.getByRole('main').getByRole('link', { name: 'Preview it' }).click();
  await page.getByRole('button', { name: 'Preview' }).click();
  await expect(page.getByText(/412 gaps in 3000 rows/)).toBeVisible();
  await shoot(5);
  await page.getByRole('main').getByRole('link', { name: 'Connect actions' }).click();
  await page.getByLabel('Ask webhook URL').fill('https://hooks.example.com/ask');
  await page.getByRole('button', { name: 'Save ask' }).click();
  await expect(page.getByText('ask webhook: enabled (secret not set)')).toBeVisible();
  await shoot(6);
  await page.goto('/programs/catalog-fill/results');
  await page.getByRole('button', { name: 'Start a live run' }).click();
  await expect(page.getByRole('button', { name: 'Approve' })).toBeVisible();
  await shoot(7);
  await page.getByRole('button', { name: 'Approve' }).click();
  await expect(page.locator('strong', { hasText: 'succeeded' })).toBeVisible();
  await page.getByRole('main').getByRole('link', { name: 'Results' }).click();
  await expect(page.getByText(/Lift 15.0%/)).toBeVisible();
  await shoot(8);
}

test('the demo walks all 8 stages for catalog-fill', async ({ page }) => {
  await walkStages(page);
});

test('the demo serves review-request too', async ({ page }) => {
  await page.goto('/programs/review-request/results');
  await expect(page.getByText('Demo data')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Model' })).toBeVisible();
});

test('the demo lists the ranking models', async ({ page }) => {
  await page.goto('/');
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Models' }).click();
  await expect(page.getByRole('region', { name: 'response-propensity' })).toContainText('champion');
  await expect(page.getByRole('region', { name: 'fraud-risk' })).toContainText('Not trained yet.');
});

test('screenshots of every stage for the GUI guide', async ({ page }) => {
  test.skip(!process.env.CEAP_SCREENSHOTS, 'run with make web-screenshots');
  await page.setViewportSize({ width: 1200, height: 900 });
  await walkStages(page, async (stage) => {
    await page.screenshot({ path: `../docs/images/gui/stage-${stage}.png`, fullPage: true });
  });
  await page.goto('/models');
  await expect(page.getByRole('region', { name: 'fraud-risk' })).toContainText('Not trained yet.');
  await page.screenshot({ path: '../docs/images/gui/models.png', fullPage: true });
});
