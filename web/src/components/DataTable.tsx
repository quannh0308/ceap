import { maskPiiCells, type Row } from '../lib/mask';

interface DataTableProps {
  caption: string;
  columns: string[];
  rows: Row[];
  pii: string[];
  rowHeader?: string;
}

export function DataTable({ caption, columns, rows, pii, rowHeader }: DataTableProps) {
  const safe = maskPiiCells(rows, pii);
  return (
    <table>
      <caption>{caption}</caption>
      <thead>
        <tr>
          {rowHeader !== undefined && <th>{rowHeader}</th>}
          {columns.map((c) => (
            <th key={c}>{c}</th>
          ))}
        </tr>
      </thead>
      <tbody>
        {safe.map((row, i) => (
          <tr key={i}>
            {rowHeader !== undefined && <th>{String(row[rowHeader] ?? '')}</th>}
            {columns.map((c) => (
              <td key={c}>{row[c] === null || row[c] === undefined ? '' : String(row[c])}</td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
