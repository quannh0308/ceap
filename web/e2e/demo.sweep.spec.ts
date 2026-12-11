import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

const PAGES = ['/', '/data', '/data/online_retail', '/data/online_retail_full', '/data/online_retail?tab=columns', '/data/online_retail_full?tab=checks', '/data/new', '/programs', '/programs/catalog-fill', '/programs/catalog-fill?tab=runs', '/programs/catalog-fill?tab=setup', '/programs/new', '/apps', '/apps/slack-ask', '/settings/models', '/settings/agents', '/settings/about'];
const WIDTHS = [320, 390, 840, 1280];
const SCHEMES = ['light', 'dark'] as const;

const EXPECTED_404 = [/\/models\/[^/]+$/, /\/readout$/, /\/apps\/[^/]+\/install$/];
const notFound = new Set<string>();

function watchPage(page: Page): string[] {
  const problems: string[] = [];
  page.on('console', (m) => { if (m.type() === 'error' && !m.text().includes('status of 404')) problems.push(`console: ${m.text()}`); });
  page.on('pageerror', (e) => problems.push(`error: ${e.message}`));
  page.on('response', (r) => {
    if (r.status() === 404) notFound.add(new URL(r.url()).pathname);
    else if (r.status() >= 400) problems.push(`request ${r.status()}: ${r.url()}`);
  });
  page.on('requestfailed', (r) => problems.push(`request failed: ${r.url()}`));
  return problems;
}

async function findClippedText(page: Page): Promise<string[]> {
  return page.evaluate(() => [...document.querySelectorAll<HTMLElement>('body *')]
    .filter((el) => {
      const style = getComputedStyle(el);
      if (el.classList.contains('visually-hidden')) return false;
      const hides = style.overflowX === 'hidden' || style.overflow === 'hidden';
      const text = [...el.childNodes].some((n) => n.nodeType === 3 && (n.textContent ?? '').trim() !== '');
      return hides && text && el.scrollWidth > el.clientWidth + 1 && style.textOverflow !== 'ellipsis' && !el.title;
    })
    .map((el) => `${el.tagName.toLowerCase()}.${el.className}: ${(el.textContent ?? '').slice(0, 40)}`));
}

async function readLinks(page: Page): Promise<string[]> {
  return page.evaluate(() => [...document.querySelectorAll<HTMLAnchorElement>('a[href^="/"]')].map((a) => a.getAttribute('href') ?? ''));
}

for (const scheme of SCHEMES) {
  for (const width of WIDTHS) {
    test(`every page is clean at ${width} px in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme });
      await page.setViewportSize({ width, height: 800 });
      const problems = watchPage(page);
      for (const path of PAGES) {
        await page.goto(path);
        await expect(page.getByText('Demo data')).toBeVisible();
        await page.waitForLoadState('networkidle');
        for (const clipped of await findClippedText(page)) problems.push(`${path} clipped ${clipped}`);
        if (width === 1280) {
          const result = await new AxeBuilder({ page }).withRules(['color-contrast']).analyze();
          for (const v of result.violations) problems.push(`${path} ${scheme} contrast: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`);
        }
      }
      for (const path of notFound) if (!EXPECTED_404.some((r) => r.test(path))) problems.push(`unexpected 404: ${path}`);
      expect(problems).toEqual([]);
    });
  }
}

test('no internal link leads to a dead page', async ({ page }) => {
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
