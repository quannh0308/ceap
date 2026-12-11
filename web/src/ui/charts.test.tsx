import { act, render, screen } from '@testing-library/react';
import fc from 'fast-check';
import { buildRetailDays, buildRetailFullColumns, RETAIL_FULL_ROWS } from '../demo/retailFull';
import { charts } from '../test/echarts';
import Chart, { withAria } from './Chart';
import { buildCompletenessOption, buildHistogramOption, buildRowsPerDayOption, buildTopValuesOption, listBuckets, type ChartOption } from './chartOptions';
import { buildChartTheme, readChartColors, readChartType, readFontSize, type ChartColors } from './chartTheme';
import { ColumnChart, groupByMonth } from './ColumnChart';

const colors: ChartColors = { accent: 'A', muted: 'M', track: 'T', text: 'X', strong: 'S', line: 'L', tooltip: 'P', onTooltip: 'O' };

interface Series { data: { name?: string; value: number; itemStyle?: { color: string } }[] | number[]; itemStyle?: { color: string }; label?: { formatter: (p: { value: number }) => string } }

function series(option: ChartOption): Series[] {
  return option.series as Series[];
}

function format(option: ChartOption, arg: unknown): string {
  return (option.tooltip as { formatter: (p: unknown) => string }).formatter(arg);
}

test('the histogram puts below and above in muted bars at the ends', () => {
  const option = buildHistogramOption({ low: 0, high: 10, counts: [5, 5], below: 2, above: 3, empty: 1 }, colors);
  const data = series(option)[0].data as { name: string; value: number; itemStyle: { color: string } }[];
  expect(data.map((d) => [d.name, d.value, d.itemStyle.color])).toEqual([['Below 0', 2, 'M'], ['0 to 5', 5, 'A'], ['5 to 10', 5, 'A'], ['Above 10', 3, 'M']]);
  expect(format(option, { name: '0 to 5', value: 12_345 })).toBe('0 to 5<br/><strong>12,345</strong> rows');
});

test('bucket edges stay readable for small and big ranges', () => {
  expect(listBuckets({ low: 0, high: 1, counts: [1, 1], below: 0, above: 0, empty: 0 }).map((b) => b.label)).toEqual(['0.0 to 0.5', '0.5 to 1.0']);
  expect(listBuckets({ low: 0, high: 40_000, counts: [1], below: 0, above: 0, empty: 0 })[0].label).toBe('0 to 40K');
  expect(listBuckets({ low: 0, high: 0, counts: [], below: 1, above: 0, empty: 0 })).toEqual([{ label: 'Below 0', count: 1, outside: true }]);
});

test('every histogram row count is kept: buckets plus below and above', () => {
  fc.assert(fc.property(fc.array(fc.nat(10_000), { minLength: 1, maxLength: 20 }), fc.nat(500), fc.nat(500), (counts, below, above) => {
    const buckets = listBuckets({ low: -3, high: 108, counts, below, above, empty: 0 });
    return buckets.reduce((sum, b) => sum + b.count, 0) === counts.reduce((a, b) => a + b, 0) + below + above;
  }));
});

test('top values show at most ten, largest first, with compact labels', () => {
  const values = Array.from({ length: 12 }, (_, i) => ({ value: i === 0 ? '' : `v${i}`, count: 12_000 - i * 1000 }));
  const option = buildTopValuesOption(values, colors);
  const axis = option.yAxis as { data: string[]; axisLabel: { formatter: (v: string) => string } };
  expect(axis.data).toHaveLength(10);
  expect(axis.data[9]).toBe('(blank)');
  expect(axis.axisLabel.formatter('a very long product description')).toBe('a very long produ…');
  expect(series(option)[0].label?.formatter({ value: 12_000 })).toBe('12K');
});

test('rows per day is an area line with formatted tooltips', () => {
  const option = buildRowsPerDayOption([{ day: '2010-12-01', count: 1500 }, { day: '2010-12-02', count: 900 }], colors);
  expect(series(option)[0]).toMatchObject({ type: 'line', data: [1500, 900], areaStyle: { color: 'A' } });
  expect(format(option, [{ name: '2010-12-01', value: 1500 }])).toBe('Dec 1 2010<br/><strong>1,500</strong> rows');
  expect((option.xAxis as { axisLabel: { formatter: (v: string) => string } }).axisLabel.formatter('2010-12-01')).toBe('Dec 1 ’10');
});

test('completeness stacks filled and empty to 100 percent', () => {
  const columns = buildRetailFullColumns();
  const option = buildCompletenessOption(columns, colors);
  const [filled, empty] = series(option).map((s) => s.data as number[]);
  filled.forEach((f, i) => expect(f + empty[i]).toBeCloseTo(100, 5));
  expect((option.yAxis as { data: string[] }).data[0]).toBe('country');
  expect(format(option, [{ dataIndex: 1 }])).toBe('customer_id<br/><strong>77.2%</strong> filled, 243,007 empty');
  expect(buildCompletenessOption([{ ...columns[0], rowCount: 0, nullCount: 0 }], colors).series).toBeDefined();
});

test('the demo retail data has the real shape', () => {
  const days = buildRetailDays();
  expect(days).toHaveLength(604);
  expect([days[0].day, days[days.length - 1].day]).toEqual(['2009-12-01', '2011-12-09']);
  expect(days.reduce((sum, d) => sum + d.count, 0)).toBe(RETAIL_FULL_ROWS);
  const quantity = buildRetailFullColumns().find((c) => c.name === 'quantity')?.histogram;
  expect(quantity && quantity.counts.reduce((a, b) => a + b, 0) + quantity.below + quantity.above).toBe(RETAIL_FULL_ROWS);
  expect(groupByMonth(days)).toHaveLength(25);
});

test('the theme reads the M3 roles and type scale, with fallbacks', () => {
  document.documentElement.style.setProperty('--md-sys-color-primary', '#123456');
  document.documentElement.style.setProperty('--md-sys-typescale-label-medium', '500 0.75rem/1rem Roboto');
  expect(readChartColors().accent).toBe('#123456');
  expect(readChartColors().muted).toBe('#757780');
  expect(readChartType().label).toBe(12);
  expect(readFontSize('500 13px/1rem x')).toBe(13);
  expect(readFontSize('bold')).toBeNull();
  const theme = buildChartTheme(colors, { family: 'F', label: 12, body: 14 });
  expect(theme).toMatchObject({ color: ['A', 'M'], tooltip: { backgroundColor: 'P', textStyle: { color: 'O' } } });
  document.documentElement.removeAttribute('style');
});

test('the chart wrapper renders SVG with aria and decals, resizes and disposes', () => {
  const { unmount } = render(<Chart option={{ series: [] }} label="Spread" height={100} />);
  expect(charts).toHaveLength(1);
  expect(charts[0].options[0]).toEqual(withAria({ series: [] }, 'Spread'));
  expect(charts[0].options[0]).toMatchObject({ aria: { enabled: true, decal: { show: true } } });
  expect(charts[0].resize).toHaveBeenCalled();
  unmount();
  expect(charts[0].dispose).toHaveBeenCalled();
});

test('a color scheme change builds the chart again with the new theme', () => {
  let listener: () => void = () => undefined;
  const query = { matches: false, addEventListener: (_: string, l: () => void) => { listener = l; }, removeEventListener: vi.fn() };
  const original = window.matchMedia;
  vi.stubGlobal('matchMedia', () => query);
  render(<Chart option={{ series: [] }} label="Spread" height={100} />);
  query.matches = true;
  act(() => listener());
  expect(charts).toHaveLength(2);
  expect(charts[0].dispose).toHaveBeenCalled();
  vi.stubGlobal('matchMedia', original);
});

test('a column with nothing to chart says so', () => {
  const column = { ...buildRetailFullColumns()[0], topValues: [] };
  render(<ColumnChart column={column} colors={colors} />);
  expect(screen.getByText('No values to chart.')).toBeInTheDocument();
});
