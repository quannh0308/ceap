import { count, percent } from '../lib/format';
import type { Segment } from '../lib/sentences';

const ROLES = ['acted', 'none', 'holdout', 'executed', 'deferred', 'allowed', 'failed', 'chosen'];

function roleOf(key: string, index: number): string {
  return ROLES.includes(key) ? key : String(index % 4);
}

export function Funnel({ label, heading, segments }: { label: string; heading?: string; segments: Segment[] }) {
  const total = segments.reduce((n, s) => n + s.count, 0);
  return (
    <figure className="funnel" aria-label={label}>
      {heading && <p className="funnel-heading">{heading}</p>}
      <div className="funnel-bar" aria-hidden="true">
        {segments.map((s, i) => (
          <span key={s.key} className={`funnel-seg funnel-seg-${roleOf(s.key, i)}`} style={{ flexGrow: Math.max(s.count, total / 50) }} />
        ))}
      </div>
      <ul className="funnel-legend">
        {segments.map((s, i) => (
          <li key={s.key}>
            <span className={`dot funnel-seg-${roleOf(s.key, i)}`} aria-hidden="true" />
            <span className="funnel-count">{count(s.count)}</span> {s.label}
          </li>
        ))}
      </ul>
      <figcaption className="visually-hidden">{`${label}: ${segments.map((s) => `${count(s.count)} ${s.label}`).join(', ')}, ${count(total)} in all`}</figcaption>
    </figure>
  );
}

interface Arm {
  label: string;
  rate: number;
  successes: number;
  outcomes: number;
}

export function ResultBars({ treated, trial, control, ci }: { treated: Arm; trial?: Arm; control: Arm; ci?: [number, number] }) {
  const arms = trial ? [treated, trial, control] : [treated, control];
  return (
    <figure className="result-bars" aria-label="Acted on compared with the control group">
      {arms.map((arm, i) => (
        <div key={arm.label} className="result-row">
          <span className="result-label">{arm.label}</span>
          <span className="result-track" aria-hidden="true">
            <span className={`result-fill result-fill-${i}`} style={{ width: `${Math.min(100, arm.rate * 100)}%` }} />
          </span>
          <span className="result-value">{percent(arm.rate)} <span className="muted">({count(arm.successes)} of {count(arm.outcomes)})</span></span>
        </div>
      ))}
      {ci && <figcaption className="muted">Range of the true difference: {Math.round(ci[0] * 100)} to {Math.round(ci[1] * 100)} points</figcaption>}
    </figure>
  );
}

export function Stepper({ steps, current }: { steps: string[]; current: number }) {
  const value = Math.round(((current + 1) / steps.length) * 100);
  return (
    <div className="stepper">
      <div className="progress" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={value} aria-label={`Step ${current + 1} of ${steps.length}`}>
        <span className="progress-fill" style={{ width: `${value}%` }} />
      </div>
      <ol className="stepper-steps">
        {steps.map((s, i) => (
          <li key={s} aria-current={i === current ? 'step' : undefined} className={i < current ? 'done' : i === current ? 'current' : ''}>{s}</li>
        ))}
      </ol>
    </div>
  );
}
