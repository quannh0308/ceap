import type { components } from '../api/schema';

type ColumnProfile = components['schemas']['ColumnProfile'];
type DayCount = NonNullable<ColumnProfile['rowsPerDay']>[number];
type TopValue = NonNullable<ColumnProfile['topValues']>[number];

export const RETAIL_FULL_ROWS = 1_067_371;

const HOLIDAYS = new Set(['2010-04-02', '2010-04-05', '2010-05-03', '2010-05-31', '2010-08-30', '2011-04-22', '2011-04-25', '2011-04-29', '2011-05-02', '2011-05-30']);
const QUANTITY = [0, 160_000, 215_000, 60_000, 45_000, 70_000, 20_000, 18_000, 12_000, 9_000, 15_000, 4_000, 3_000, 2_500, 2_000, 1_800, 1_500, 1_200, 3_000, 1_000];
const PRICE = [0, 182_000, 151_000, 133_000, 96_000, 71_000, 52_000, 41_000, 33_000, 28_000, 22_000, 18_000, 15_000, 12_000, 10_000, 9_000, 7_000, 6_000, 5_000, 4_500];

function isTradingDay(date: Date): boolean {
  const iso = date.toISOString().slice(0, 10);
  const month = date.getUTCMonth();
  const dayOfMonth = date.getUTCDate();
  const winterBreak = (month === 11 && dayOfMonth >= 23) || (month === 0 && dayOfMonth <= 3);
  return date.getUTCDay() !== 6 && !winterBreak && !HOLIDAYS.has(iso);
}

function weighDay(date: Date, index: number): number {
  const yearDay = (date.getTime() - Date.UTC(date.getUTCFullYear(), 0, 1)) / 86_400_000;
  const season = 0.8 + 0.9 * Math.exp(-(((yearDay - 318) / 38) ** 2));
  const weekday = date.getUTCDay() === 0 ? 0.6 : 1;
  const wobble = 1 + 0.06 * Math.sin(index * 1.7) + 0.04 * Math.sin(index * 0.31);
  return season * weekday * wobble;
}

export function buildRetailDays(): DayCount[] {
  const weights: { day: string; weight: number }[] = [];
  for (let t = Date.UTC(2009, 11, 1); t <= Date.UTC(2011, 11, 9); t += 86_400_000) {
    const date = new Date(t);
    if (isTradingDay(date)) weights.push({ day: date.toISOString().slice(0, 10), weight: weighDay(date, weights.length) });
  }
  const total = weights.reduce((sum, w) => sum + w.weight, 0);
  const days = weights.map((w) => ({ day: w.day, count: Math.round((w.weight / total) * RETAIL_FULL_ROWS) }));
  const drift = RETAIL_FULL_ROWS - days.reduce((sum, d) => sum + d.count, 0);
  days[days.length - 2].count += drift;
  return days;
}

function fill(counts: number[], inside: number): number[] {
  const rest = counts.slice(1).reduce((sum, c) => sum + c, 0);
  return [inside - rest, ...counts.slice(1)];
}

function top(pairs: [string, number][]): TopValue[] {
  return pairs.map(([value, n]) => ({ value, count: n }));
}

function column(name: string, type: string, nullCount: number, distinctCount: number, extra: Partial<ColumnProfile>): ColumnProfile {
  return { name, type, rowCount: RETAIL_FULL_ROWS, nullCount, nonNullCount: RETAIL_FULL_ROWS - nullCount, distinctCount, min: null, max: null, mean: null, topValues: null, masked: false, ...extra };
}

export function buildRetailFullColumns(): ColumnProfile[] {
  const days = buildRetailDays();
  return [
    column('invoice', 'string', 0, 53_628, { topValues: top([['537434', 675], ['538071', 652], ['537638', 601], ['537237', 597], ['536876', 593], ['580729', 572], ['581219', 539], ['581492', 537], ['559820', 509], ['540153', 503]]) }),
    column('stock_code', 'string', 0, 5_305, { topValues: top([['85123A', 5_829], ['22423', 4_424], ['85099B', 4_216], ['21212', 3_395], ['20725', 3_334], ['84879', 2_919], ['47566', 2_819], ['22086', 2_762], ['22197', 2_758], ['20727', 2_642]]) }),
    column('description', 'string', 4_382, 5_698, { topValues: top([['WHITE HANGING HEART T-LIGHT HOLDER', 5_918], ['REGENCY CAKESTAND 3 TIER', 4_412], ['JUMBO BAG RED RETROSPOT', 3_469], ['ASSORTED COLOUR BIRD ORNAMENT', 2_958], ['PARTY BUNTING', 2_765], ['LUNCH BAG RED RETROSPOT', 2_639], ['STRAWBERRY CERAMIC TRINKET BOX', 2_540], ['SET OF 3 CAKE TINS PANTRY DESIGN', 2_506], ['POPCORN HOLDER', 2_436], ['HEART OF WICKER SMALL', 2_365]]) }),
    column('quantity', 'bigint', 0, 1_057, { min: '-80995', max: '80995', mean: 9.94, histogram: { low: -3, high: 108, counts: fill(QUANTITY, RETAIL_FULL_ROWS - 9_668 - 10_197), below: 9_668, above: 10_197, empty: 0 } }),
    column('invoice_date', 'timestamp', 0, 47_635, { min: '2009-12-01 07:45:00', max: '2011-12-09 12:50:00', rowsPerDay: days }),
    column('price', 'double', 0, 2_807, { min: '-53594.36', max: '38970.0', mean: 4.65, histogram: { low: 0.21, high: 14.95, counts: fill(PRICE, RETAIL_FULL_ROWS - 7_231 - 10_553), below: 7_231, above: 10_553, empty: 0 } }),
    column('customer_id', 'string', 243_007, 5_942, { masked: true }),
    column('country', 'string', 0, 43, { topValues: top([['United Kingdom', 981_330], ['EIRE', 17_866], ['Germany', 17_624], ['France', 14_330], ['Netherlands', 5_140], ['Spain', 3_811], ['Switzerland', 3_189], ['Belgium', 3_123], ['Portugal', 2_620], ['Australia', 1_913]]) }),
  ];
}
