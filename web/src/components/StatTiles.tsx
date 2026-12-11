export interface Stat {
  label: string;
  value: string;
  detail?: string;
  caption?: string;
}

export function StatTiles({ label, stats }: { label: string; stats: Stat[] }) {
  return (
    <ul aria-label={label} className="stat-tiles">
      {stats.map((s) => (
        <li key={s.label} className="stat-tile">
          <span className="stat-label">{s.label}</span>
          <span className="stat-value">{s.value}</span>
          {s.detail && <span className="stat-detail">{s.detail}</span>}
          {s.caption && <span className="stat-caption">{s.caption}</span>}
        </li>
      ))}
    </ul>
  );
}
