import { count, duration, money } from '../../lib/format';
import type { DataHome } from './homeQueries';

type Timing = NonNullable<DataHome['timing']>;
type Load = NonNullable<Timing['first']>;
type Step = Load['steps'][number];

const STEP_NAMES: Record<string, string> = {
  copy: 'Import (copy)', ingest: 'Load', profile: 'Profile', checks: 'Checks', anomaly: 'Anomaly scan', mining: 'Mining',
};

const STOPPED: Record<string, string> = { failed: 'failed', skipped: 'skipped', not_started: 'not started', not_recorded: 'not recorded' };

function describeRunning(s: Step): string {
  const late = Boolean(s.expectedSeconds && s.timeoutSeconds && s.seconds > s.expectedSeconds);
  const note = late ? `taking longer than the estimate; it stops at ${duration(s.timeoutSeconds ?? 0)}`
    : s.expectedSeconds ? `estimate ${duration(s.expectedSeconds)}` : '';
  return `running for ${duration(s.seconds)}${note ? ` (${note})` : ''}`;
}

/** describeStep says how long one step took, or why it has no time. */
export function describeStep(s: Step): string {
  if (s.state === 'running') return describeRunning(s);
  const stopped = STOPPED[s.state];
  if (stopped) return s.reason ? `${stopped}: ${s.reason}` : stopped;
  const notes = [
    s.waitedSeconds ? `waited ${duration(s.waitedSeconds)} for a free Glue slot` : '',
    s.runs && s.runs > 1 ? `ran ${s.runs} times; the latest took ${duration(s.seconds)}` : '',
  ].filter(Boolean);
  return [duration(s.seconds), ...notes].join(', ');
}

function loadEstimate(l: Load): number {
  return l.steps.filter((s) => s.step === 'ingest' || s.step === 'profile').reduce((sum, s) => sum + (s.expectedSeconds ?? 0), 0);
}

/** describeLoad is the one line under the headline: how long the load took, its rows, its cost and the estimate. */
export function describeLoad(label: string, l: Load): string {
  if (!l.recorded) return `${label} (v${l.version}): times are not recorded for this version.`;
  const time = l.running ? `running for ${duration(l.wallSeconds)}` : duration(l.wallSeconds);
  const cost = l.costUsd > 0 ? `, about ${money(l.costUsd)}` : '';
  const estimate = loadEstimate(l);
  return `${label}: ${time} for ${count(l.rows)} rows${cost}.${estimate ? ` The estimate for load and profile was ${duration(estimate)}.` : ''}`;
}

function StepRows({ load }: { load: Load }) {
  return (
    <table className="load-steps">
      <tbody>
        {load.steps.map((s) => (
          <tr key={s.step}>
            <th scope="row">{STEP_NAMES[s.step] ?? s.step}</th>
            <td>{describeStep(s)}</td>
            <td className="num">{s.rows ? `${count(s.rows)} rows` : ''}</td>
            <td className="num">{s.costUsd ? money(s.costUsd) : ''}</td>
            <td className="muted">{s.state === 'done' && s.expectedSeconds ? `estimate ${duration(s.expectedSeconds)}` : ''}</td>
          </tr>
        ))}
        {load.recorded && load.waitSeconds > 0 && <tr><th scope="row">Waiting and start-up</th><td>{duration(load.waitSeconds)}</td><td /><td /><td /></tr>}
      </tbody>
    </table>
  );
}

export function LoadTimes({ timing }: { timing?: DataHome['timing'] }) {
  const first = timing?.first;
  if (!first) return null;
  const latest = timing.latest;
  const tables = timing.tables.length > 1 ? timing.tables : [];
  return (
    <section className="load-times" aria-label="How long the load took">
      <p className="muted">
        {describeLoad('First load', first)}
        {latest && <> {describeLoad(`Latest version (v${latest.version})`, latest)}</>}
      </p>
      <details className="evidence">
        <summary>How long each step took</summary>
        <StepRows load={first} />
        {tables.length > 0 && (
          <ul className="plain-list">
            {tables.map((t) => (
              <li key={t.dataset}>{t.dataset}: first load {t.firstSeconds ? duration(t.firstSeconds) : 'not recorded'}
                {t.latestVersion !== t.firstVersion && `, latest (v${t.latestVersion}) ${t.latestSeconds ? duration(t.latestSeconds) : 'not recorded'}`}</li>
            ))}
          </ul>
        )}
      </details>
    </section>
  );
}
