import type { components } from '../../api/schema';
import { count, sentence } from '../../lib/format';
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

export function describeLeak(s: SlotResult): string | undefined {
  const leak = s.leak as { passed?: boolean; compared?: number; cuts?: number[] } | undefined;
  if (s.stage === 'model') return 'not needed: CEAP keeps the test labels';
  if (!leak) return undefined;
  const cuts = leak.cuts?.length ?? 0;
  return leak.passed ? `passed: ${count(leak.compared ?? 0)} rows at ${cuts} cut times` : 'failed';
}

/** describeNotes is the leak check when it ran, then the reason, each a sentence. */
export function describeNotes(s: SlotResult): string {
  const leak = describeLeak(s);
  return [leak && `Leak check: ${leak}.`, s.reason && sentence(s.reason)].filter(Boolean).join(' ');
}

/** SlotTable lists the stage apps judged on one outcome, with CEAP's own numbers beside the default's. */
export function SlotTable({ slots }: { slots: SlotResult[] }) {
  if (slots.length === 0) return null;
  return (
    <section className="slot-list" aria-label="Stage apps judged on this outcome">
      <span className="who">Stage apps judged on this outcome, on the full test window</span>
      <ul>
        {slots.map((s) => (
          <li key={s.app}>
            <p><strong>{s.app}</strong> <span className="muted">{s.stage} stage</span> {STATES[s.state] ?? s.state}{s.champion && <> <Chip tone="success">Champion</Chip></>}</p>
            {s.prAuc !== undefined && <p>PR-AUC {measure(s.prAuc)}, default {measure(s.defaultPrAuc)}, rule {measure(s.rulePrAuc)}. Gap over the default, 95%: {describeGap(s)}.</p>}
            <p className="muted">{describeNotes(s)}</p>
          </li>
        ))}
      </ul>
    </section>
  );
}
