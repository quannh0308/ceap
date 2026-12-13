import { expect, test, type Page } from '@playwright/test';

const email = process.env.CEAP_SMOKE_EMAIL ?? '';
const password = process.env.CEAP_SMOKE_PASSWORD ?? '';
const programId = process.env.CEAP_E2E_TOKEN_PROGRAM ?? '';

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByRole('button', { name: 'Sign in' }).first().click();
  await page.locator('input[name="username"]:visible').fill(email);
  await page.locator('input[name="password"]:visible').fill(password);
  await page.locator('[type="submit"]:visible').first().click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible({ timeout: 30_000 });
}

test.beforeEach(async ({ page }) => {
  test.skip(!email || !password, 'needs CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD');
  await signIn(page);
});

test('the deployed GUI signs in and shows the stage health', async ({ page }) => {
  await expect(page.getByText('Demo data')).toHaveCount(0);
  await page.goto('/settings/about');
  await expect(page.getByText('Working', { exact: true })).toBeVisible();
});

test('the deployed GUI lists datasets and programs', async ({ page }) => {
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Data' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Programs' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('the deployed GUI shows a token secret once and revokes the token', async ({ page }) => {
  test.skip(!programId, 'needs CEAP_E2E_TOKEN_PROGRAM, a program whose ask approvers include the smoke user');
  const label = `e2e-${Date.now()}`;
  await page.goto('/settings/agents');
  await page.getByLabel('Program').selectOption(programId);
  await page.getByLabel('Name, so you recognise it later').fill(label);
  await page.getByRole('button', { name: 'Create token' }).click();
  const secret = page.getByRole('form', { name: 'Create an agent token' }).locator('code');
  await expect(secret).toHaveText(/^ceap_at_/);
  const value = (await secret.textContent()) ?? '';
  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Programs' }).click();
  await page.goBack();
  await expect(page.getByRole('button', { name: `Revoke ${label}` })).toBeVisible();
  expect(await page.content()).not.toContain(value);
  await page.getByRole('button', { name: `Revoke ${label}` }).click();
  await expect(page.getByRole('button', { name: `Revoke ${label}` })).toHaveCount(0);
  await expect(page.getByRole('row', { name: new RegExp(label) })).toContainText('Revoked');
});

test('the deployed GUI shows drift and the online scoring cost of an online program', async ({ page }) => {
  const runId = process.env.CEAP_E2E_ONLINE_RUN ?? '';
  await page.goto('/programs/review-request?tab=candidates');
  await expect(page.getByRole('heading', { name: 'Drift' })).toBeVisible({ timeout: 30_000 });
  await expect(page.getByRole('region', { name: 'Drift per model input table' })).toBeVisible();
  test.skip(!runId, 'needs CEAP_E2E_ONLINE_RUN, a practice run of an online program');
  await page.goto(`/runs/${runId}`);
  await expect(page.getByRole('list', { name: 'Key numbers' })).toContainText('Online scoring');
});
