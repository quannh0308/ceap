import type { CSSProperties } from 'react';
import { fmt, pct } from './motion';

export function Bar({ label, part, whole, tone, text }: { label: string; part: number; whole: number; tone: 'lit' | 'dim'; text?: string }) {
  const width = pct(part, whole);
  const style = { '--w': `${Math.max(width, part > 0 ? 1 : 0)}%` } as CSSProperties;
  return (
    <div className="wl-bar">
      <div className="wl-bar-label">
        <span>{label}</span>
        <strong>{text ?? `${fmt(part)} of ${fmt(whole)}`}</strong>
      </div>
      <div className="wl-bar-track">
        <div className={`wl-bar-fill wl-${tone}`} style={style} />
      </div>
    </div>
  );
}

export function TreatedVsControl({ treated, control }: { treated: [number, number]; control: [number, number] }) {
  return (
    <div className="wl-bars">
      <Bar label="With CEAP" part={treated[0]} whole={treated[1]} tone="lit" />
      <Bar label="Control group" part={control[0]} whole={control[1]} tone="dim" />
    </div>
  );
}
