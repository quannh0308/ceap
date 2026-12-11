import type { components } from '../api/schema';
import { count, percent } from '../lib/format';

type ColumnProfile = components['schemas']['ColumnProfile'];

const WIDTH = 240;
const HEIGHT = 64;

function Bars({ values, label }: { values: number[]; label: string }) {
  const top = Math.max(1, ...values);
  const step = WIDTH / Math.max(1, values.length);
  return (
    <svg className="column-chart-svg" viewBox={`0 0 ${WIDTH} ${HEIGHT}`} role="img" aria-label={label} preserveAspectRatio="none">
      {values.map((v, i) => {
        const h = v === 0 ? 0 : Math.max(2, (v / top) * HEIGHT);
        return <rect key={i} x={i * step + 1} y={HEIGHT - h} width={Math.max(1, step - 2)} height={h} rx={1} />;
      })}
    </svg>
  );
}

function TopList({ column }: { column: ColumnProfile }) {
  const values = column.topValues ?? [];
  const top = Math.max(1, ...values.map((v) => v.count));
  return (
    <ul className="column-chart-top" aria-label={`Most common values of ${column.name}`}>
      {values.map((v) => (
        <li key={v.value}>
          <span className="column-chart-value" title={v.value}>{v.value === '' ? '(blank)' : v.value}</span>
          <span className="column-chart-track" aria-hidden="true"><span style={{ width: `${(v.count / top) * 100}%` }} /></span>
          <span className="muted">{count(v.count)}</span>
        </li>
      ))}
    </ul>
  );
}

function Body({ column }: { column: ColumnProfile }) {
  if (column.masked) return <p className="muted">Personal data: values are not shown.</p>;
  if (column.histogram) {
    const h = column.histogram;
    const extra = [h.below > 0 && `${count(h.below)} below`, h.above > 0 && `${count(h.above)} above`].filter(Boolean).join(', ');
    return (
      <>
        <Bars values={h.counts} label={`Spread of ${column.name} from ${h.low} to ${h.high}`} />
        <p className="column-chart-axis muted"><span>{h.low}</span><span>{h.high}</span></p>
        {extra && <p className="muted">{extra} the range shown</p>}
      </>
    );
  }
  if (column.rowsPerDay && column.rowsPerDay.length > 0) {
    const days = column.rowsPerDay;
    return (
      <>
        <Bars values={days.map((d) => d.count)} label={`Rows per day of ${column.name}, ${days[0].day} to ${days[days.length - 1].day}`} />
        <p className="column-chart-axis muted"><span>{days[0].day}</span><span>{days[days.length - 1].day}</span></p>
      </>
    );
  }
  return <TopList column={column} />;
}

export function ColumnChart({ column }: { column: ColumnProfile }) {
  const empty = column.rowCount === 0 ? 0 : column.nullCount / column.rowCount;
  return (
    <figure className="column-chart">
      <figcaption>
        <strong>{column.name}</strong> <span className="muted">{percent(empty)} empty</span>
      </figcaption>
      <Body column={column} />
    </figure>
  );
}
