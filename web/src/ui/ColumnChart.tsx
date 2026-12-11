import type { components } from '../api/schema';
import { count, percent } from '../lib/format';
import Chart from './Chart';
import { buildHistogramOption, buildRowsPerDayOption, buildTopValuesOption, labelValue, listBuckets, type DayCount, type Histogram, type TopValue } from './chartOptions';
import type { ChartColors } from './chartTheme';

type ColumnProfile = components['schemas']['ColumnProfile'];

export interface FallbackRow {
  label: string;
  count: number;
}

export function FallbackTable({ caption, head, rows }: { caption: string; head: string; rows: FallbackRow[] }) {
  return (
    <div className="visually-hidden">
      <table>
        <caption>{caption}</caption>
        <thead><tr><th scope="col">{head}</th><th scope="col">Rows</th></tr></thead>
        <tbody>{rows.map((r) => <tr key={r.label}><th scope="row">{r.label}</th><td>{count(r.count)}</td></tr>)}</tbody>
      </table>
    </div>
  );
}

export function groupByMonth(days: DayCount[]): FallbackRow[] {
  const months = new Map<string, number>();
  for (const d of days) months.set(d.day.slice(0, 7), (months.get(d.day.slice(0, 7)) ?? 0) + d.count);
  return [...months].map(([label, n]) => ({ label, count: n }));
}

function Spread({ name, h, colors }: { name: string; h: Histogram; colors: ChartColors }) {
  const outside = [h.below > 0 && `${count(h.below)} below ${h.low}`, h.above > 0 && `${count(h.above)} above ${h.high}`].filter(Boolean).join(' and ');
  return (
    <>
      <Chart option={buildHistogramOption(h, colors)} label={`Spread of ${name} from ${h.low} to ${h.high}`} height={136} />
      <p className="column-chart-axis muted" aria-hidden="true"><span>{h.low}</span><span>{h.high}</span></p>
      {outside && <p className="column-chart-note muted">{outside}, in grey.</p>}
      <FallbackTable caption={`Rows of ${name} by range`} head="Range" rows={listBuckets(h)} />
    </>
  );
}

function PerDay({ name, days, colors }: { name: string; days: DayCount[]; colors: ChartColors }) {
  const first = days[0].day;
  const last = days[days.length - 1].day;
  return (
    <>
      <Chart option={buildRowsPerDayOption(days, colors)} label={`Rows per day of ${name}, ${first} to ${last}`} height={156} />
      <p className="column-chart-note muted">{count(days.length)} days with rows, {first} to {last}.</p>
      <FallbackTable caption={`Rows of ${name} by month`} head="Month" rows={groupByMonth(days)} />
    </>
  );
}

function TopValues({ name, values, colors }: { name: string; values: TopValue[]; colors: ChartColors }) {
  const top = values.slice(0, 10);
  return (
    <>
      <Chart option={buildTopValuesOption(top, colors)} label={`Most common values of ${name}`} height={Math.max(56, top.length * 22 + 16)} />
      <FallbackTable caption={`Most common values of ${name}`} head="Value" rows={top.map((v) => ({ label: labelValue(v.value), count: v.count }))} />
    </>
  );
}

function Body({ column, colors }: { column: ColumnProfile; colors: ChartColors }) {
  if (column.masked) return <p className="muted">Personal data: values are not shown.</p>;
  if (column.histogram) return <Spread name={column.name} h={column.histogram} colors={colors} />;
  if (column.rowsPerDay && column.rowsPerDay.length > 0) return <PerDay name={column.name} days={column.rowsPerDay} colors={colors} />;
  if (column.topValues && column.topValues.length > 0) return <TopValues name={column.name} values={column.topValues} colors={colors} />;
  return <p className="muted">No values to chart.</p>;
}

export function ColumnChart({ column, colors }: { column: ColumnProfile; colors: ChartColors }) {
  const empty = column.rowCount === 0 ? 0 : column.nullCount / column.rowCount;
  return (
    <figure className="column-chart">
      <figcaption>
        <strong>{column.name}</strong> <span className="muted">{percent(empty)} empty</span>
      </figcaption>
      <Body column={column} colors={colors} />
    </figure>
  );
}
