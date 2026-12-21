import AxeBuilder from '@axe-core/playwright';
import { expect, test } from '@playwright/test';

import { SCHEMES, WIDTHS, findClippedText, findSidewaysScroll, findSpecNumbers, listUnexpected404, readLinks, watchPage } from './sweep';

const PAGES = ['/', '/data', '/data/online_retail', '/data/online_retail_full', '/data/olist_orders', '/data/olist_orders/products', '/data/olist_orders/customers', '/data/olist_orders/actions', '/data/olist_orders/details/adds', '/data/online_retail?tab=columns', '/data/online_retail_full?tab=checks', '/data/new', '/programs', '/programs/catalog-fill', '/programs/catalog-fill?tab=runs', '/programs/catalog-fill?tab=setup', '/programs/new', '/apps', '/apps/slack-ask', '/models', '/reports', '/data/olist_orders/pipeline', '/settings/agents', '/settings/organization', '/settings/organization?tab=members', '/settings/about'];
const notFound = new Set<string>();

for (const scheme of SCHEMES) {
  for (const width of WIDTHS) {
    test(`every page is clean at ${width} px in ${scheme} mode`, async ({ page }) => {
      test.setTimeout(120_000);
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: 800 });
      const problems = watchPage(page, notFound);
      for (const path of PAGES) {
        await page.goto(path);
        await expect(page.getByText('Demo data')).toBeVisible();
        await page.waitForLoadState('networkidle');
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

test('no internal link leads to a dead page', async ({ page }) => {
  test.setTimeout(120_000);
  const seen = new Set<string>();
  for (const path of PAGES) {
    await page.goto(path);
    await page.waitForLoadState('networkidle');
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
