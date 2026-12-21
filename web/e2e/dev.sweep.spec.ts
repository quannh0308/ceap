import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

import { SCHEMES, WIDTHS, findClippedText, findSidewaysScroll, findSpecNumbers, listUnexpected404, readLinks, watchPage } from './sweep';

const email = process.env.CEAP_SMOKE_EMAIL ?? '';
const password = process.env.CEAP_SMOKE_PASSWORD ?? '';
const dataset = process.env.CEAP_E2E_DATASET ?? 'online_retail_full';
const program = process.env.CEAP_E2E_PROGRAM ?? 'catalog-fill';
const PAGES = ['/', '/data', `/data/${dataset}`, `/data/${dataset}?tab=columns`, `/data/${dataset}?tab=checks`, '/data/new',
  '/programs', `/programs/${program}`, `/programs/${program}?tab=runs`, `/programs/${program}?tab=setup`, '/programs/new',
  '/apps', '/apps/slack-ask', '/models', '/reports', '/settings/agents', '/settings/about'];

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByRole('button', { name: 'Sign in' }).first().click();
  await page.locator('input[name="username"]:visible').fill(email);
  await page.locator('input[name="password"]:visible').fill(password);
  await page.locator('[type="submit"]:visible').first().click();
  await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible({ timeout: 30_000 });
}

async function visit(page: Page, path: string) {
  await page.goto(path);
  await page.waitForLoadState('networkidle');
  await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible();
}

test.beforeEach(async ({ page }) => {
  test.skip(!email || !password, 'needs CEAP_SMOKE_EMAIL and CEAP_SMOKE_PASSWORD');
  test.setTimeout(300_000);
  await signIn(page);
});

for (const scheme of SCHEMES) {
  for (const width of WIDTHS) {
    test(`every deployed page is clean at ${width} px in ${scheme} mode`, async ({ page }) => {
      const notFound = new Set<string>();
      const problems = watchPage(page, notFound);
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: 800 });
      for (const path of PAGES) {
        await visit(page, path);
        for (const clipped of await findClippedText(page)) problems.push(`${path} clipped ${clipped}`);
        for (const spec of await findSpecNumbers(page)) problems.push(`${path} ${spec}`);
        for (const wide of await findSidewaysScroll(page)) problems.push(`${path} ${wide}`);
        if (width === 1280) {
          const result = await new AxeBuilder({ page }).withRules(['color-contrast']).analyze();
          for (const v of result.violations) problems.push(`${path} ${scheme} contrast: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`);
        }
      }
      problems.push(...listUnexpected404(notFound));
      expect(problems).toEqual([]);
    });
  }
}

test('no internal link on the deployed site leads to a dead page', async ({ page }) => {
  const seen = new Set<string>();
  for (const path of PAGES) {
    await visit(page, path);
    for (const href of await readLinks(page)) seen.add(href);
  }
  const dead: string[] = [];
  for (const href of seen) {
    await page.goto(href);
    await page.waitForLoadState('networkidle');
    const landed = new URL(page.url()).pathname;
    if (landed === '/' && !href.startsWith('/?') && href !== '/') dead.push(href);
    if (await page.getByText(/not found|no such/i).first().isVisible().catch(() => false)) dead.push(href);
  }
  expect(dead).toEqual([]);
});
