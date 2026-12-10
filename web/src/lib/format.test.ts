import { formatCell, formatCount, formatPercent, formatUsd } from './format';

test('formatCount adds thousands separators and keeps decimals', () => {
  expect(formatCount(1067371)).toBe('1,067,371');
  expect(formatCount(2.55)).toBe('2.55');
  expect(formatCount(0)).toBe('0');
});

test('formatPercent shows a share with one decimal', () => {
  expect(formatPercent(0.15)).toBe('15.0%');
  expect(formatPercent(0.0625)).toBe('6.3%');
  expect(formatPercent(-0.02)).toBe('-2.0%');
});

test('formatUsd shows dollars with two decimals', () => {
  expect(formatUsd(0.42)).toBe('$0.42');
  expect(formatUsd(1234.5)).toBe('$1,234.50');
});

test('formatCell formats numbers and passes text through', () => {
  expect(formatCell(16254)).toBe('16,254');
  expect(formatCell('16254.0')).toBe('16254.0');
  expect(formatCell(null)).toBe('');
  expect(formatCell(undefined)).toBe('');
});
