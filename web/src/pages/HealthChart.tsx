import { count, percent } from '../lib/format';
import Chart from '../ui/Chart';
import { buildHealthOption } from '../ui/chartOptions';
import { useChartColors } from '../ui/chartTheme';
import type { Finding } from './DatasetStory';

export default function HealthChart({ findings }: { findings: Finding[] }) {
  const colors = useChartColors();
  return (
    <>
      <Chart option={buildHealthOption(findings, colors)} label={`Rows affected by ${findings.length} findings`} height={findings.length * 30 + 36} />
      <div className="visually-hidden">
        <table>
          <caption>Rows affected per finding</caption>
          <thead><tr><th scope="col">Finding</th><th scope="col">Rows</th><th scope="col">Share</th></tr></thead>
          <tbody>{findings.map((f) => <tr key={f.checkId}><th scope="row">{f.sentence ?? f.explain}</th><td>{count(f.failing)}</td><td>{percent(f.share)}</td></tr>)}</tbody>
        </table>
      </div>
    </>
  );
}
