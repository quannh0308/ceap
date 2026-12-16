import { useChartColors } from '../ui/chartTheme';
import { ColumnChart } from '../ui/ColumnChart';
import type { ColumnProfile } from './schemaForm';

export default function ColumnDetailChart({ column }: { column: ColumnProfile }) {
  return <ColumnChart column={column} colors={useChartColors()} />;
}
