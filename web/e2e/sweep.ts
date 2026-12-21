import type { Page } from '@playwright/test';

export const WIDTHS = [320, 390, 840, 1280];
export const SCHEMES = ['light', 'dark'] as const;
export const HOST_NETWORK_ERRORS = ['net::ERR_ABORTED', 'net::ERR_NETWORK_CHANGED'];
export const EXPECTED_404 = [/\/models\/[^/]+$/, /\/readout$/, /\/apps\/[^/]+\/install$/];

export function watchPage(page: Page, notFound: Set<string>): string[] {
  const problems: string[] = [];
  page.on('console', (m) => { if (m.type() === 'error' && !m.text().includes('status of 404') && !HOST_NETWORK_ERRORS.some((e) => m.text().includes(e))) problems.push(`console: ${m.text()}`); });
  page.on('pageerror', (e) => problems.push(`error: ${e.message}`));
  page.on('response', (r) => {
    if (r.status() === 404) notFound.add(new URL(r.url()).pathname);
    else if (r.status() >= 400) problems.push(`request ${r.status()}: ${r.url()}`);
  });
  page.on('requestfailed', (r) => { if (!HOST_NETWORK_ERRORS.includes(r.failure()?.errorText ?? '')) problems.push(`request failed: ${r.url()}`); });
  return problems;
}

export async function findClippedText(page: Page): Promise<string[]> {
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

export async function findSidewaysScroll(page: Page): Promise<string[]> {
  const wide = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  return wide > 1 ? [`page scrolls sideways by ${wide} px`] : [];
}

export async function readLinks(page: Page): Promise<string[]> {
  return page.evaluate(() => [...document.querySelectorAll<HTMLAnchorElement>('a[href^="/"]')].map((a) => a.getAttribute('href') ?? ''));
}

export function listUnexpected404(notFound: Set<string>): string[] {
  return [...notFound].filter((path) => !EXPECTED_404.some((r) => r.test(path))).map((path) => `unexpected 404: ${path}`);
}

export async function findSpecNumbers(page: Page): Promise<string[]> {
  const text = await page.evaluate(() => document.body.innerText);
  return [...text.matchAll(/[^\n]{0,40}\bmilestones?\s*\d[^\n]{0,20}/gi)].map((m) => `spec number in page text: ${m[0].trim()}`);
}
