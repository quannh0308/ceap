import { readSpec, useProgram, type Program, type Run } from '../api/queries';
import { Button } from '../ui/Button';
import { Card } from '../ui/Surfaces';
import { describeReceipts, handOffFile, readHandOffFormat, readReceiptDays } from './ProgramRuns';

export const HANDOFF_FIELDS = ['runId', 'actionId', 'subject', 'reason', 'suggested', 'tier', 'expiresAt', 'receiptToken'];

interface HandOffSpec {
  actions?: { kind: string; format?: string; to?: string; suggested?: string }[];
}

function readSuggested(spec: HandOffSpec): string {
  return (spec.actions ?? []).find((a) => a.kind === 'hand_off')?.suggested ?? '';
}

export function buildTestBatch(programId: string, format: string, suggested: string): string {
  const rows = [1, 2, 3].map((n) => ({
    runId: 'test', actionId: `test-${n}`, subject: `test-customer-${n}`, reason: 'test row, not a real customer',
    suggested, tier: '', expiresAt: '', receiptToken: `test-${programId}-${n}`,
  }));
  if (format === 'csv') {
    const lines = rows.map((r) => HANDOFF_FIELDS.map((f) => r[f as keyof typeof r]).join(','));
    return [HANDOFF_FIELDS.join(','), ...lines].join('\n') + '\n';
  }
  return rows.map((r) => JSON.stringify(r)).join('\n') + '\n';
}

function downloadTestBatch(programId: string, format: string, suggested: string) {
  const blob = new Blob([buildTestBatch(programId, format, suggested)], { type: format === 'csv' ? 'text/csv' : 'application/x-ndjson' });
  const link = document.createElement('a');
  link.href = URL.createObjectURL(blob);
  link.download = `${programId}-test-batch.${format}`;
  link.click();
  URL.revokeObjectURL(link.href);
}

export function HandOffCard({ program }: { program: Program }) {
  const spec = readSpec(program.specYaml) as HandOffSpec & { receipts?: { window_days?: number } };
  const format = readHandOffFormat(spec);
  if (!format) return null;
  const suggested = readSuggested(spec);
  const days = readReceiptDays(spec);
  const download = <Button variant="outlined" onClick={() => downloadTestBatch(program.id, format, suggested)}>Download a test batch</Button>;
  return (
    <Card title="Hand off to your campaign tool" actions={download}>
      <p>CEAP decides who should get &ldquo;{suggested || 'the offer'}&rdquo;. Your own tool sends it. Each real run writes one {format.toUpperCase()} file to <code>handoff/{program.id}/&lt;run id&gt;.{format}</code> in the artifacts bucket.</p>
      <p>Each row has these fields: {HANDOFF_FIELDS.join(', ')}. The control group is never in the file.</p>
      <p>Tell CEAP what your tool did within {days} days: post each <code>receiptToken</code> with status sent, skipped or failed to <code>POST /results</code>, or drop <code>&lt;run id&gt;.receipts.jsonl</code> next to the file. A row with no receipt counts as unknown, never as sent.</p>
      <p className="muted">The test batch has three made-up rows in the same format, so you can set up your tool before the first real run. Their receipt tokens are not valid.</p>
    </Card>
  );
}

export function RunHandOff({ run, specYaml, now }: { run: Run; specYaml?: string; now: number }) {
  const spec = readSpec(specYaml) as HandOffSpec & { receipts?: { window_days?: number } };
  const format = readHandOffFormat(spec);
  if (run.mode !== 'live' || !format || !run.counts) return null;
  return (
    <Card title="Handed off to your campaign tool">
      <p>{handOffFile(run.programId, run, format, run)} (artifacts bucket).</p>
      <p>Receipts so far: {describeReceipts(run, readReceiptDays(spec), now)}.</p>
    </Card>
  );
}

export function RunHandOffCard({ run }: { run: Run }) {
  const program = useProgram(run.programId);
  return <RunHandOff run={run} specYaml={program.data?.specYaml} now={Date.now()} />;
}
