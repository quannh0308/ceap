import type { components } from '../../api/schema';
import { compact, percent } from '../../lib/format';
import type { ChartOption } from '../../ui/chartOptions';
import type { ChartColors } from '../../ui/chartTheme';

export type CurvePoint = components['schemas']['ModelCurvePoint'];
export type ForecastPoint = components['schemas']['ModelForecastPoint'];

const GRID = { left: 8, right: 16, top: 12, bottom: 8, outerBoundsMode: 'same', outerBoundsContain: 'axisLabel' };
const SHARE_AXIS = { type: 'value', min: 0, max: 1, splitNumber: 4, axisLabel: { formatter: (v: number) => percent(v) } };

function line(name: string, data: [number, number][], color: string, dashed = false) {
  return { name, type: 'line', data, showSymbol: false, lineStyle: { width: dashed ? 1.25 : 2, color, type: dashed ? [4, 4] : 'solid' }, itemStyle: { color } };
}

/** withStart puts the (0, 0) corner in front of a curve, so a gains or ROC line starts where nothing is picked. */
function withStart(points: [number, number][]): [number, number][] {
  return [[0, 0], ...points];
}

/** buildGainsOption is the share of the outcome the model and its rule find in the top share of rows, beside picking
 * at random. */
export function buildGainsOption(curve: CurvePoint[], colors: ChartColors, baseline: string): ChartOption {
  const model = withStart(curve.map((p) => [p.share ?? 0, p.recall ?? 0]));
  const rule = withStart(curve.map((p) => [p.share ?? 0, p.ruleRecall ?? 0]));
  return {
    animation: false,
    grid: GRID,
    tooltip: { trigger: 'axis', valueFormatter: (v: number) => percent(v) },
    xAxis: { ...SHARE_AXIS, name: 'rows picked', nameLocation: 'middle', nameGap: 24 },
    yAxis: { ...SHARE_AXIS, name: 'outcomes found' },
    series: [line('The model', model, colors.accent), line(baseline, rule, colors.muted), line('Picking at random', [[0, 0], [1, 1]], colors.line, true)],
  };
}

/** buildRocOption is the true-positive rate against the false-positive rate of the model and its rule. */
export function buildRocOption(curve: CurvePoint[], colors: ChartColors, baseline: string): ChartOption {
  const model = withStart(curve.map((p) => [p.fpr ?? 0, p.recall ?? 0]));
  const rule = withStart(curve.map((p) => [p.ruleFpr ?? 0, p.ruleRecall ?? 0]));
  return {
    animation: false,
    grid: GRID,
    tooltip: { trigger: 'axis', valueFormatter: (v: number) => percent(v) },
    xAxis: { ...SHARE_AXIS, name: 'false alarms', nameLocation: 'middle', nameGap: 24 },
    yAxis: { ...SHARE_AXIS, name: 'outcomes found' },
    series: [line('The model', model, colors.accent), line(baseline, rule, colors.muted), line('Picking at random', [[0, 0], [1, 1]], colors.line, true)],
  };
}

/** buildPrecisionOption is how often the rows picked hold the outcome, at each share of the outcome found. */
export function buildPrecisionOption(curve: CurvePoint[], colors: ChartColors, baseline: string): ChartOption {
  return {
    animation: false,
    grid: GRID,
    tooltip: { trigger: 'axis', valueFormatter: (v: number) => percent(v) },
    xAxis: { ...SHARE_AXIS, name: 'outcomes found', nameLocation: 'middle', nameGap: 24 },
    yAxis: { ...SHARE_AXIS, name: 'picked rows right' },
    series: [line('The model', curve.map((p) => [p.recall ?? 0, p.precision ?? 0]), colors.accent), line(baseline, curve.map((p) => [p.ruleRecall ?? 0, p.rulePrecision ?? 0]), colors.muted)],
  };
}

/** buildForecastOption is the backtest's actual totals beside the forecast, its range and the baseline. */
export function buildForecastOption(points: ForecastPoint[], colors: ChartColors, baseline: string): ChartOption {
  const steps = points.map((p) => String(p.step ?? 0));
  const low = points.map((p) => p.low ?? null);
  const band = points.map((p) => (p.high != null && p.low != null ? p.high - p.low : null));
  return {
    animation: false,
    grid: GRID,
    tooltip: { trigger: 'axis', valueFormatter: (v: number) => compact(v) },
    xAxis: { type: 'category', data: steps, boundaryGap: false, name: 'step of the backtest', nameLocation: 'middle', nameGap: 24, axisLabel: { interval: 'auto', hideOverlap: true } },
    yAxis: { type: 'value', splitNumber: 3, axisLabel: { formatter: (v: number) => compact(v) }, splitLine: { lineStyle: { color: colors.line, type: [2, 4] } } },
    series: [
      { name: 'range low', type: 'line', data: low, stack: 'range', showSymbol: false, lineStyle: { opacity: 0 }, tooltip: { show: false } },
      { name: 'The forecast range', type: 'line', data: band, stack: 'range', showSymbol: false, lineStyle: { opacity: 0 }, areaStyle: { color: colors.accent, opacity: 0.14 }, tooltip: { show: false } },
      { name: 'What happened', type: 'line', data: points.map((p) => p.actual ?? null), showSymbol: false, lineStyle: { width: 2, color: colors.strong }, itemStyle: { color: colors.strong } },
      { name: 'The forecast', type: 'line', data: points.map((p) => p.forecast ?? null), showSymbol: false, lineStyle: { width: 2, color: colors.accent }, itemStyle: { color: colors.accent } },
      { name: baseline, type: 'line', data: points.map((p) => p.baseline ?? null), showSymbol: false, lineStyle: { width: 1.25, color: colors.muted, type: [4, 4] }, itemStyle: { color: colors.muted } },
    ],
  };
}
