import { count, percent } from '../lib/format';
import Chart from '../ui/Chart';
import { buildCompletenessOption, readFilled } from '../ui/chartOptions';
import { useChartColors, type ChartColors } from '../ui/chartTheme';
import { ColumnChart } from '../ui/ColumnChart';
import { Card } from '../ui/Surfaces';
import type { ColumnProfile } from './schemaForm';

function Completeness({ columns, colors }: { columns: ColumnProfile[]; colors: ChartColors }) {
  const gaps = columns.filter((c) => c.nullCount > 0).length;
  return (
    <Card title="Completeness">
      <p className="muted">{gaps === 0 ? 'Every column is filled in every row.' : `${gaps} of ${columns.length} columns have empty values. Grey shows the empty share.`}</p>
      <Chart option={buildCompletenessOption(columns, colors)} label={`Filled and empty share of ${columns.length} columns`} height={columns.length * 30 + 36} />
      <div className="visually-hidden">
        <table>
          <caption>Filled and empty values per column</caption>
          <thead><tr><th scope="col">Column</th><th scope="col">Filled</th><th scope="col">Empty rows</th></tr></thead>
          <tbody>{columns.map((c) => <tr key={c.name}><th scope="row">{c.name}</th><td>{percent(readFilled(c))}</td><td>{count(c.nullCount)}</td></tr>)}</tbody>
        </table>
      </div>
    </Card>
  );
}

export default function DatasetCharts({ columns }: { columns: ColumnProfile[] }) {
  const colors = useChartColors();
  if (columns.length === 0) return null;
  return (
    <>
      <Card title="Each column at a glance">
        <div className="column-chart-grid">
          {columns.map((c) => <ColumnChart key={c.name} column={c} colors={colors} />)}
        </div>
      </Card>
      <Completeness columns={columns} colors={colors} />
    </>
  );
}
