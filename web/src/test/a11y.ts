import { axe } from 'vitest-axe';

export async function expectNoSeriousIssues(container: Element): Promise<void> {
  const results = await axe(container, { rules: { 'color-contrast': { enabled: false }, region: { enabled: false } } });
  const serious = results.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical');
  expect(serious.map((v) => `${v.id}: ${v.help}`)).toEqual([]);
}
