import { expect, test } from 'vitest';
import { describeIssueShare } from './homeWords';
import { blockRole, ruleWords } from './recipeWords';

test('a rule expression reads from its own shape, over any columns', () => {
  expect(ruleWords('visit_date is not null')).toBe('rows with a visit date');
  expect(ruleWords('account is null')).toBe('rows with no account');
  expect(ruleWords("renewed = 'true'")).toBe('rows where renewed is true');
  expect(ruleWords('spend >= 0.2 * fee')).toBe('rows where spend is at least 0.2 times fee');
  expect(ruleWords("tier in ('gold', 'silver')")).toBe('rows where tier is gold or silver');
});

test('a block role takes the recipe unit noun', () => {
  expect(blockRole('filter', 'member')).toBe('Drops the members that may not be asked.');
  expect(blockRole('filter', 'zone_hour')).toBe('Drops the zone-hours that may not be asked.');
  expect(blockRole('score', 'member')).toBe('Scores each of the members with the live model.');
  expect(blockRole('filter')).toBe('Drops the units that may not be asked.');
});

test('an issue that counts no table rows shows no share', () => {
  const base = { id: 'x', label: 'x', dataset: 'club', fixBy: 'ceap', share: 0 };
  expect(describeIssueShare({ ...base, count: 1, unit: 'problem' })).toBe('1 problem');
  expect(describeIssueShare({ ...base, count: 4, of: 100, unit: 'visits', share: 0.04 })).toBe('4 of 100 visits (4%)');
});
