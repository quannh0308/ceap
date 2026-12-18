import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { Chip } from '../../ui/Chip';

export type SlotResult = components['schemas']['SlotResult'];

const STATES: Record<string, string> = {
  running: 'Running',
  passed: 'Passed the gate',
  failed: 'Failed',
  leaked: 'Failed the leak check',
  refused: 'Refused before spend',
  error: 'Stopped',
};

function measure(v: number | undefined): string {
  return v === undefined ? '-' : v.toFixed(3);
}

/** describeGap reads the 95% bounds of the app's gap over the default stage, PR-AUC for a rare outcome. */
export function describeGap(s: SlotResult): string {
  if (s.gapLow === undefined || s.gapHigh === undefined) return '-';
  const sign = (v: number) => `${v >= 0 ? '+' : ''}${v.toFixed(3)}`;
  return `${sign(s.gapLow)} to ${sign(s.gapHigh)}`;
}

export function describeLeak(s: SlotResult): string {
  const leak = s.leak as { passed?: boolean; compared?: number; cuts?: number[] } | undefined;
  if (s.stage === 'model') return 'not needed: CEAP keeps the test labels';
  if (!leak) return '-';
  const cuts = leak.cuts?.length ?? 0;
  return leak.passed ? `passed: ${count(leak.compared ?? 0)} rows at ${cuts} cut times` : 'failed';
}

/** SlotTable lists the stage apps judged on one outcome, with CEAP's own numbers beside the default's. */
export function SlotTable({ slots }: { slots: SlotResult[] }) {
  if (slots.length === 0) return null;
  return (
    <table className="compare-table slot-table">
      <caption>Stage apps judged on this outcome, on the full test window</caption>
      <thead>
        <tr>
          <th scope="col">App</th><th scope="col">Stage</th><th scope="col">Result</th><th scope="col">PR-AUC</th>
          <th scope="col">Default</th><th scope="col">Gap over default, 95%</th><th scope="col">Rule</th><th scope="col">Leak check</th>
        </tr>
      </thead>
      <tbody>
        {slots.map((s) => (
          <tr key={s.app}>
            <td>{s.app}</td>
            <td>{s.stage}</td>
            <td>{STATES[s.state] ?? s.state}{s.champion && <> <Chip tone="success">Champion</Chip></>}{s.reason && <p className="muted">{s.reason}</p>}</td>
            <td>{measure(s.prAuc)}</td>
            <td>{measure(s.defaultPrAuc)}</td>
            <td>{describeGap(s)}</td>
            <td>{measure(s.rulePrAuc)}</td>
            <td>{describeLeak(s)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
