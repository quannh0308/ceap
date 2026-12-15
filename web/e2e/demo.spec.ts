import { expect, test, type Page } from '@playwright/test';

const PAGES = ['/', '/data', '/data/online_retail', '/data/online_retail_full', '/data/olist_orders', '/data/olist_orders/products', '/data/olist_orders/customers', '/data/olist_orders/actions', '/data/olist_orders/details/adds', '/data/new', '/programs', '/programs/catalog-fill', '/programs/new', '/apps', '/apps/slack-ask', '/models', '/reports', '/data/olist_orders/pipeline', '/settings/agents', '/settings/about'];
const WIDTHS = [320, 390, 840, 1280];

async function readOverflow(page: Page): Promise<number> {
  return page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
}

for (const width of WIDTHS) {
  test(`no page is wider than a ${width} px screen`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    for (const path of PAGES) {
      await page.goto(path);
      await expect(page.getByText('Demo data')).toBeVisible();
      await page.waitForLoadState('networkidle');
      expect(await readOverflow(page), path).toBeLessThanOrEqual(0);
    }
  });
}
