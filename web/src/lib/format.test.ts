import fc from 'fast-check';
import { cents, compact, count, dateTime, day, formatCell, money, percent, points, relative, shortId } from './format';

test('count adds thousands separators and parses back', () => {
  expect(count(1067371)).toBe('1,067,371');
  fc.assert(fc.property(fc.integer({ min: -1e12, max: 1e12 }), (n) => Number(count(n).replaceAll(',', '')) === n));
});

test('percent shows at most one decimal', () => {
  expect(percent(0.15)).toBe('15%');
  expect(percent(0.0625)).toBe('6.3%');
  expect(percent(0)).toBe('0%');
  expect(percent(0.00093)).toBe('under 0.1%');
  expect(percent(0.99996)).toBe('99.9%');
  expect(percent(1)).toBe('100%');
  fc.assert(fc.property(fc.double({ min: 0, max: 1, noNaN: true }), (s) => /^(under 0\.1|\d+(\.\d)?)%$/.test(percent(s))));
  fc.assert(fc.property(fc.double({ min: 0, max: 1, noNaN: true }), (s) => s >= 1 || percent(s) !== '100%'));
});

test('points and money read like words', () => {
  expect(points(0.559)).toBe('56 points');
  expect(points(-0.01)).toBe('1 point');
  expect(money(1234.5)).toBe('$1,234.50');
  expect(cents(0.0042)).toBe('$0.0042');
  expect(cents(2)).toBe('$2.00');
});

test('relative says how long ago or ahead', () => {
  const now = Date.parse('2026-12-11T12:00:00Z');
  expect(relative('2026-12-11T10:00:00Z', now)).toBe('2 hours ago');
  expect(relative('2026-12-09T12:00:00Z', now)).toBe('2 days ago');
  expect(relative('2026-12-11T11:59:50Z', now)).toBe('just now');
  expect(relative('2026-12-12T12:00:00Z', now)).toBe('tomorrow');
  expect(relative('not a time', now)).toBe('not a time');
});

test('dates, ids and cells', () => {
  expect(day('2026-12-11')).toBe('Dec 11');
  expect(day('nope')).toBe('nope');
  expect(dateTime('nope')).toBe('nope');
  expect(dateTime('2026-12-11T10:00:00Z')).toMatch(/2026/);
  expect(shortId('01M9GBAWN9CTKF57DP3KYS14YA')).toBe('01M9GBAW');
  expect(shortId('abc')).toBe('abc');
  expect(formatCell(16254)).toBe('16,254');
  expect(formatCell(null)).toBe('');
  expect(formatCell('x')).toBe('x');
});

test('compact shortens big numbers for axis labels', () => {
  expect(compact(950)).toBe('950');
  expect(compact(10_197)).toBe('10.2K');
  expect(compact(1_067_371)).toBe('1.1M');
});
