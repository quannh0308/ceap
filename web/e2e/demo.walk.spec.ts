import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

interface Stop {
  name: string;
  path: string;
  heading: string | RegExp;
}

const STOPS: Stop[] = [
  { name: 'home', path: '/', heading: /Good (morning|afternoon|evening)/ },
  { name: 'data', path: '/data', heading: 'Data' },
  { name: 'dataset', path: '/data/online_retail_full', heading: 'Online retail full' },
  { name: 'dataset-checks', path: '/data/online_retail_full?tab=checks', heading: 'Quality' },
  { name: 'data-summary', path: '/data/olist_orders', heading: 'Olist store' },
  { name: 'data-products', path: '/data/olist_orders/products', heading: 'Products' },
  { name: 'data-customers', path: '/data/olist_orders/customers', heading: 'Customers' },
  { name: 'data-actions', path: '/data/olist_orders/actions', heading: 'Actions' },
  { name: 'data-tables', path: '/data/olist_orders/details/tables', heading: 'Olist orders' },
  { name: 'data-adds', path: '/data/olist_orders/details/adds', heading: 'Columns CEAP adds' },
  { name: 'upload', path: '/data/new', heading: 'Add data' },
  { name: 'programs', path: '/programs', heading: 'Programs' },
  { name: 'program-overview', path: '/programs/catalog-fill', heading: 'Every stock code should have a correct description' },
  { name: 'program-runs', path: '/programs/catalog-fill?tab=runs', heading: 'Every stock code should have a correct description' },
  { name: 'program-setup', path: '/programs/catalog-fill?tab=setup', heading: 'Every stock code should have a correct description' },
  { name: 'new-program', path: '/programs/new', heading: 'New program' },
  { name: 'apps', path: '/apps', heading: 'Apps' },
  { name: 'app', path: '/apps/slack-ask', heading: 'Slack ask' },
  { name: 'models', path: '/models', heading: 'Model portfolio' },
  { name: 'data-pipeline', path: '/data/olist_orders/pipeline', heading: 'Pipeline' },
  { name: 'reports', path: '/reports', heading: 'Reports' },
  { name: 'agents', path: '/settings/agents', heading: 'Settings' },
  { name: 'about', path: '/settings/about', heading: 'Settings' },
];

async function openStop(page: Page, stop: Stop) {
  await page.goto(stop.path);
  await expect(page.getByText('Demo data')).toBeVisible();
  await expect(page.getByRole('heading', { level: 1, name: stop.heading })).toBeVisible();
  await page.waitForLoadState('networkidle');
}

async function openRun(page: Page) {
  await page.goto('/programs/catalog-fill');
  await page.getByRole('link', { name: 'Open the run' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.waitForLoadState('networkidle');
  await page.evaluate(() => window.scrollTo(0, 0));
}

async function readSeriousIssues(page: Page): Promise<string[]> {
  const results = await new AxeBuilder({ page }).analyze();
  return results.violations
    .filter((v) => v.impact === 'serious' || v.impact === 'critical')
    .map((v) => `${v.id}: ${v.help} (${v.nodes.length})`);
}

for (const width of [1280, 390]) {
  test(`the demo walk opens every page at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    for (const stop of STOPS) await openStop(page, stop);
    await openRun(page);
    await expect(page.getByRole('heading', { name: 'Where the records went' })).toBeVisible();
  });
}

test('the rail background reaches the bottom of a long page', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 844 });
  await openRun(page);
  const shell = await page.evaluate(() => {
    const el = document.querySelector('.shell') as HTMLElement;
    return { height: el.getBoundingClientRect().height, page: document.documentElement.scrollHeight, image: getComputedStyle(el).backgroundImage };
  });
  expect(shell.page).toBeGreaterThan(844);
  expect(shell.height).toBeGreaterThanOrEqual(shell.page);
  expect(shell.image).toContain('linear-gradient');
});

test('every demo page passes axe with no serious or critical issue', async ({ page }) => {
  test.setTimeout(120_000);
  await page.setViewportSize({ width: 1280, height: 844 });
  for (const stop of STOPS) {
    await openStop(page, stop);
    expect(await readSeriousIssues(page), stop.path).toEqual([]);
  }
  await openRun(page);
  expect(await readSeriousIssues(page), 'run').toEqual([]);
});

test('screenshots of every page for the GUI guide', async ({ page }) => {
  test.skip(!process.env.CEAP_SCREENSHOTS, 'run with make web-screenshots');
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
  for (const [width, suffix] of [[1280, ''], [390, '-phone']] as const) {
    await page.setViewportSize({ width, height: 844 });
    for (const stop of STOPS) {
      if (suffix && !['home', 'dataset', 'program-overview', 'new-program'].includes(stop.name)) continue;
      await openStop(page, stop);
      await page.screenshot({ path: `../docs/images/gui/${stop.name}${suffix}.png`, fullPage: !suffix });
    }
    if (suffix) continue;
    await openRun(page);
    await page.screenshot({ path: '../docs/images/gui/run.png', fullPage: true });
  }
});

test('screenshots of a recipe flow diagram in both views for the GUI guide', async ({ page }) => {
  test.skip(!process.env.CEAP_SCREENSHOTS, 'run with make web-screenshots');
  await page.addInitScript(() => localStorage.setItem('ceap.bankTour.step', '-1'));
  for (const [width, suffix] of [[1280, ''], [390, '-phone']] as const) {
    for (const view of ['customer', 'engineer']) {
      await page.setViewportSize({ width, height: 844 });
      await page.addInitScript((v) => localStorage.setItem('ceap.pipelineView', v), view);
      await openStop(page, STOPS.find((s) => s.name === 'data-pipeline')!);
      await page.addStyleTag({ content: '.top-bar { position: static !important; } .nav-rail { display: none !important; }' });
      const flow = page.getByRole('region', { name: 'Slowest orders a day: pick targets' });
      await flow.scrollIntoViewIfNeeded();
      await flow.screenshot({ path: `../docs/images/gui/pipeline-${view}${suffix}.png` });
    }
  }
});

test('a recipe flow diagram is clean, keyboard reachable and never scrolls the page sideways', async ({ page }) => {
  for (const width of [1280, 390]) {
    for (const view of ['customer', 'engineer']) {
      await page.setViewportSize({ width, height: 844 });
      await page.addInitScript((v) => localStorage.setItem('ceap.pipelineView', v), view);
      await openStop(page, STOPS.find((s) => s.name === 'data-pipeline')!);
      const flow = page.getByRole('region', { name: 'Slowest orders a day: pick targets' });
      const diagram = view === 'engineer' ? flow.getByRole('group', { name: /Architecture of/ }) : flow.getByRole('list', { name: /Stages of/ });
      await expect(diagram).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1)).toBe(true);
      expect(await readSeriousIssues(page)).toEqual([]);
    }
  }
});

test('the checks tab accepts the cancellation check and the finding turns proposed', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 844 });
  await openStop(page, STOPS[3]);
  const proposed = page.getByRole('list', { name: 'Proposed checks' }).getByRole('listitem').first();
  await expect(proposed).toContainText('Matches 19,494 of 1,067,371 rows');
  await proposed.getByText('Show the rule').click();
  await expect(proposed.locator('.check-rule p')).toHaveText("Quantity is below 0 and invoice starts with 'C'.");
  await proposed.getByRole('button', { name: 'Accept' }).click();
  await expect(page.getByText('Check accepted. It runs with the next checks.')).toBeVisible();
  await expect(page.getByRole('list', { name: 'Accepted checks' })).toContainText('Invoices starting with C are cancellations');
});

for (const width of [1280, 390]) {
  test(`the retail bank tour walks five steps at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await page.goto('/');
    const tour = page.getByRole('region', { name: 'Retail bank tour' });
    await tour.getByRole('button', { name: 'Start the tour' }).click();
    await expect(page.getByRole('heading', { level: 1, name: /paysim/i })).toBeVisible();
    for (const step of [2, 3, 4, 5]) {
      await tour.getByRole('button', { name: 'Next' }).click();
      await expect(tour).toContainText(`Step ${step} of 5`);
    }
    await page.waitForLoadState('networkidle');
    expect(await readSeriousIssues(page)).toEqual([]);
    if (process.env.CEAP_SCREENSHOTS && width === 1280) await page.screenshot({ path: '../docs/images/gui/bank-tour.png' });
    await tour.getByRole('button', { name: 'Finish' }).click();
    await expect(tour).toBeHidden();
  });
}
