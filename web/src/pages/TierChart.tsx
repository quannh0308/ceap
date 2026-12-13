import { count } from '../lib/format';
import Chart from '../ui/Chart';
import { buildTierOption, type TierBar } from '../ui/chartOptions';
import { useChartColors } from '../ui/chartTheme';

export default function TierChart({ tiers }: { tiers: TierBar[] }) {
  const colors = useChartColors();
  return (
    <>
      <Chart option={buildTierOption(tiers, colors)} label={`Customers in ${tiers.length} value tiers`} height={tiers.length * 30 + 36} />
      <div className="visually-hidden">
        <table>
          <caption>Customers per value tier</caption>
          <thead><tr><th scope="col">Tier</th><th scope="col">Customers</th></tr></thead>
          <tbody>{tiers.map((t) => <tr key={t.tier}><th scope="row">{t.label}</th><td>{count(t.customers)}</td></tr>)}</tbody>
        </table>
      </div>
    </>
  );
}
