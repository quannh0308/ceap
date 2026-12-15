import type { components } from '../api/schema';
import { compact, count, day, percent } from '../lib/format';
import type { ChartColors } from './chartTheme';

type ColumnProfile = components['schemas']['ColumnProfile'];
export type Histogram = NonNullable<ColumnProfile['histogram']>;
export type DayCount = NonNullable<ColumnProfile['rowsPerDay']>[number];
export type TopValue = NonNullable<ColumnProfile['topValues']>[number];

export interface Bucket {
  label: string;
  count: number;
  outside: boolean;
}

export interface ChartOption {
  [key: string]: unknown;
}

const GRID = { left: 4, right: 12, top: 12, bottom: 4, outerBoundsMode: 'same', outerBoundsContain: 'axisLabel' };
const NO_DECAL = { symbol: 'none' };

function formatEdge(value: number, width: number): string {
  if (Math.abs(value) >= 10_000) return compact(value);
  return width >= 1 ? String(Math.round(value)) : value.toFixed(1);
}

function formatLimit(value: number): string {
  return Math.abs(value) >= 10_000 ? compact(value) : String(value);
}

export function listBuckets(h: Histogram): Bucket[] {
  const width = h.counts.length === 0 ? 0 : (h.high - h.low) / h.counts.length;
  const inside = h.counts.map((c, i) => ({
    label: `${formatEdge(h.low + i * width, width)} to ${formatEdge(h.low + (i + 1) * width, width)}`,
    count: c,
    outside: false,
  }));
  const below = h.below > 0 ? [{ label: `Below ${formatLimit(h.low)}`, count: h.below, outside: true }] : [];
  const above = h.above > 0 ? [{ label: `Above ${formatLimit(h.high)}`, count: h.above, outside: true }] : [];
  return [...below, ...inside, ...above];
}

function rowsTooltip(name: string, value: number): string {
  return `${name}<br/><strong>${count(value)}</strong> rows`;
}

function valueAxis(colors: ChartColors) {
  return { type: 'value', splitNumber: 3, axisLabel: { formatter: (v: number) => compact(v) }, splitLine: { lineStyle: { color: colors.line, type: [2, 4] } } };
}

function pointTooltip() {
  return { trigger: 'item', formatter: (p: { name: string; value: number }) => rowsTooltip(p.name, p.value) };
}

export function buildHistogramOption(h: Histogram, colors: ChartColors): ChartOption {
  const buckets = listBuckets(h);
  const data = buckets.map((b) => ({
    name: b.label,
    value: b.count,
    itemStyle: b.outside ? { color: colors.muted, decal: { symbol: 'rect', dashArrayX: [1, 0], dashArrayY: [2, 3], rotation: Math.PI / 4, color: colors.track } } : { color: colors.accent, decal: NO_DECAL },
  }));
  return {
    animation: false,
    grid: GRID,
    tooltip: pointTooltip(),
    xAxis: { type: 'category', data: buckets.map((b) => b.label), axisLabel: { show: false } },
    yAxis: valueAxis(colors),
    series: [{ type: 'bar', data, barCategoryGap: '12%', itemStyle: { borderRadius: [2, 2, 0, 0] } }],
  };
}

export function labelValue(value: string): string {
  return value === '' ? '(blank)' : value;
}

function shorten(value: string): string {
  return value.length > 18 ? `${value.slice(0, 17)}…` : value;
}

export function buildTopValuesOption(values: TopValue[], colors: ChartColors, format: (n: number) => string = compact): ChartOption {
  const top = values.slice(0, 10).reverse();
  return {
    animation: false,
    grid: { ...GRID, right: 40 },
    tooltip: pointTooltip(),
    xAxis: { ...valueAxis(colors), splitLine: { show: false }, axisLabel: { show: false } },
    yAxis: { type: 'category', data: top.map((v) => labelValue(v.value)), axisLabel: { formatter: shorten } },
    series: [{
      type: 'bar',
      data: top.map((v) => ({ name: labelValue(v.value), value: v.count })),
      barCategoryGap: '30%',
      itemStyle: { color: colors.accent, borderRadius: [0, 2, 2, 0], decal: NO_DECAL },
      label: { show: true, position: 'right', color: colors.text, formatter: (p: { value: number }) => format(p.value) },
    }],
  };
}

export function buildRowsPerDayOption(days: DayCount[], colors: ChartColors): ChartOption {
  return {
    animation: false,
    grid: { ...GRID, right: 28 },
    tooltip: { trigger: 'axis', formatter: (p: { name: string; value: number }[]) => rowsTooltip(day(p[0].name) + ` ${p[0].name.slice(0, 4)}`, p[0].value) },
    xAxis: { type: 'category', data: days.map((d) => d.day), boundaryGap: false, axisLabel: { interval: 'auto', hideOverlap: true, formatter: (v: string) => day(v) + ` ’${v.slice(2, 4)}` } },
    yAxis: valueAxis(colors),
    series: [{
      type: 'line',
      data: days.map((d) => d.count),
      showSymbol: false,
      smooth: false,
      lineStyle: { width: 1.5, color: colors.accent },
      itemStyle: { color: colors.accent, decal: NO_DECAL },
      areaStyle: { color: colors.accent, opacity: 0.16 },
    }],
  };
}

export function readFilled(column: ColumnProfile): number {
  return column.rowCount === 0 ? 0 : (column.rowCount - column.nullCount) / column.rowCount;
}

function completeTooltip(columns: ColumnProfile[]) {
  return (p: { dataIndex: number }[]) => {
    const c = columns[p[0].dataIndex];
    return `${c.name}<br/><strong>${percent(readFilled(c))}</strong> filled, ${count(c.nullCount)} empty`;
  };
}

export function buildCompletenessOption(columns: ColumnProfile[], colors: ChartColors): ChartOption {
  const ordered = [...columns].reverse();
  const filled = ordered.map((c) => Math.round(readFilled(c) * 1000) / 10);
  return {
    animation: false,
    grid: { ...GRID, right: 16 },
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' }, formatter: completeTooltip(ordered) },
    xAxis: { type: 'value', max: 100, interval: 25, axisLabel: { formatter: '{value}%' }, splitLine: { lineStyle: { color: colors.line, type: [2, 4] } } },
    yAxis: { type: 'category', data: ordered.map((c) => c.name), axisLabel: { formatter: shorten, color: colors.strong } },
    series: [
      { name: 'Filled', type: 'bar', stack: 'all', data: filled, barWidth: 14, itemStyle: { color: colors.accent, decal: NO_DECAL } },
      { name: 'Empty', type: 'bar', stack: 'all', data: filled.map((f) => Math.round((100 - f) * 10) / 10), barWidth: 14, itemStyle: { color: colors.track, decal: { symbol: 'rect', dashArrayX: [1, 0], dashArrayY: [2, 3], rotation: Math.PI / 4, color: colors.muted } } },
    ],
  };
}

type HealthFinding = Pick<components['schemas']['Finding'], 'checkId' | 'column' | 'kind' | 'failing'> & { fit?: { label: string } | null };

const FINDING_NAMES: Record<string, (column: string) => string> = {
  not_empty: (c) => `no ${c}`,
  non_negative: (c) => `negative ${c}`,
  pattern: (c) => `odd ${c}`,
  unique_key: (c) => `repeated ${c}`,
  volume: () => 'unusual days',
  fresh: (c) => `stale ${c}`,
  relation: (c) => `no matching ${c}`,
};

export function nameFinding(f: HealthFinding): string {
  const column = f.column.replace(/_id$/, '').replace(/_/g, ' ');
  return (FINDING_NAMES[f.kind] ?? ((c: string) => `${f.kind.replace(/_/g, ' ')} ${c}`))(column);
}

export function buildHealthOption(findings: HealthFinding[], colors: ChartColors): ChartOption {
  const ordered = [...findings].reverse();
  return {
    animation: false,
    grid: { ...GRID, right: 16 },
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v: unknown) => `${count(Number(v))} rows` },
    xAxis: { type: 'value', axisLabel: { formatter: (v: number) => compact(v) }, splitLine: { lineStyle: { color: colors.line, type: [2, 4] } } },
    yAxis: { type: 'category', data: ordered.map(nameFinding), axisLabel: { formatter: shorten, color: colors.strong } },
    series: [{ name: 'Rows affected', type: 'bar', data: ordered.map((f) => f.failing), barWidth: 14, itemStyle: { color: colors.accent, decal: NO_DECAL } }],
  };
}

export type TierBar = components['schemas']['ValueTier'];

export function buildTierOption(tiers: TierBar[], colors: ChartColors): ChartOption {
  const ordered = [...tiers].reverse();
  return {
    animation: false,
    grid: { ...GRID, right: 16 },
    tooltip: { trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v: unknown) => `${count(Number(v))} customers` },
    xAxis: { type: 'value', axisLabel: { formatter: (v: number) => compact(v) }, splitLine: { lineStyle: { color: colors.line, type: [2, 4] } } },
    yAxis: { type: 'category', data: ordered.map((t) => t.label), axisLabel: { formatter: shorten, color: colors.strong } },
    series: [{ name: 'Customers', type: 'bar', data: ordered.map((t) => t.customers), barWidth: 14, itemStyle: { color: colors.accent, decal: NO_DECAL } }],
  };
}
