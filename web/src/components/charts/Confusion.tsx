import { count, percent } from '../../lib/format';
import './charts.css';

export interface ConfusionData {
  labels?: string[];
  counts?: number[][];
}

interface Mistake {
  actual: string;
  predicted: string;
  n: number;
}

function totals(d: Required<ConfusionData>): { right: number; all: number; worst?: Mistake } {
  let right = 0;
  let all = 0;
  let worst: Mistake | undefined;
  d.counts.forEach((row, i) => row.forEach((n, j) => {
    all += n;
    if (i === j) right += n;
    else if (n > (worst?.n ?? 0)) worst = { actual: d.labels[i], predicted: d.labels[j], n };
  }));
  return { right, all, worst };
}

export function confusionWords(d: Required<ConfusionData>): string {
  const { right, all, worst } = totals(d);
  if (all === 0) return 'The test rows held no class.';
  const head = `On the test rows it names the right class for ${count(right)} of ${count(all)} (${percent(right / all)}).`;
  return worst ? `${head} The most common mistake reads ${worst.actual} as ${worst.predicted}, ${count(worst.n)} times.` : head;
}

function shade(n: number, rowTotal: number): string {
  return `${Math.round((40 * n) / Math.max(rowTotal, 1))}%`;
}

function Row({ label, row, diagonal }: { label: string; row: number[]; diagonal: number }) {
  const total = row.reduce((a, b) => a + b, 0);
  return (
    <tr>
      <th scope="row">{label}</th>
      {row.map((n, j) => (
        <td key={j} className={j === diagonal ? 'confusion-right' : 'confusion-wrong'} style={{ ['--share' as string]: shade(n, total) }}>{count(n)}</td>
      ))}
    </tr>
  );
}

/** Confusion draws a multi-class model's test rows as actual class against the class it named. */
export function Confusion({ data }: { data: ConfusionData }) {
  const labels = data.labels ?? [];
  const counts = data.counts ?? [];
  if (labels.length < 2 || counts.length !== labels.length) return null;
  const full = { labels, counts };
  return (
    <figure className="confusion">
      <figcaption>{confusionWords(full)}</figcaption>
      <div className="confusion-scroll">
        <table>
          <caption className="visually-hidden">Test rows by actual class (rows) and the class the model named (columns)</caption>
          <thead><tr><th scope="col">Actual, named as</th>{labels.map((l) => <th key={l} scope="col">{l}</th>)}</tr></thead>
          <tbody>{labels.map((l, i) => <Row key={l} label={l} row={counts[i] ?? []} diagonal={i} />)}</tbody>
        </table>
      </div>
      <p className="muted">Each row is one actual class, and the shade is the share of that row. The diagonal holds the rows it got right.</p>
    </figure>
  );
}
