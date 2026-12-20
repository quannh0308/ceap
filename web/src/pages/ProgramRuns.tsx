import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useApi } from '../api/context';
import { ranForReal, sortRuns, useRuns, type Run, type RunSummary } from '../api/queries';
import { readData } from '../api/result';
import { count } from '../lib/format';
import { label } from '../lib/words';
import { Button } from '../ui/Button';
import { StatusChip } from '../ui/Chip';
import { DataTable, type Column } from '../ui/DataTable';
import { Dialog } from '../ui/Dialog';
import { Card, ErrorState } from '../ui/Surfaces';
import { useSnackbar } from '../ui/Snackbar';
import { RelativeTime } from '../ui/Text';

export function actedOn(run?: Run): number {
  const proposed = run?.preview?.proposed ?? {};
  return Object.entries(proposed).reduce((n, [k, v]) => (k === 'none' ? n : n + v), 0);
}

function describeTotals(run?: Run): string {
  if (!run?.preview) return run?.status === 'running' ? 'Counting\u2026' : '';
  return `${count(run.preview.eligibleGaps)} could act, ${count(actedOn(run))} acted on`;
}

export function readHandOffFormat(spec: { actions?: { kind: string; format?: string }[] }): string | undefined {
  const action = (spec.actions ?? []).find((a) => a.kind === 'hand_off');
  return action ? (action.format ?? 'jsonl') : undefined;
}

export function handOffFile(programId: string, run: RunSummary, format: string, detail?: Run): string {
  if (!ranForReal(run) || !detail?.counts) return '';
  return `${count(detail.counts.executed)} in handoff/${programId}/${run.runId}.${format}`;
}

export const DEFAULT_RECEIPT_DAYS = 3;
const DAY_MS = 86_400_000;

export function readReceiptDays(spec: { receipts?: { window_days?: number } }): number {
  return spec.receipts?.window_days ?? DEFAULT_RECEIPT_DAYS;
}

export function describeReceipts(detail: Run | undefined, receiptDays: number, now: number): string {
  if (detail?.mode !== 'live' || !detail.counts) return '';
  const r = detail.counts.receipts ?? { sent: 0, skipped: 0, failed: 0 };
  const missing = Math.max(detail.counts.executed - r.sent - r.skipped - r.failed, 0);
  const ended = Date.parse(detail.finishedAt ?? detail.startedAt) + receiptDays * DAY_MS;
  const parts = [`${count(r.sent)} sent`, `${count(r.skipped)} skipped`, `${count(r.failed)} failed`];
  if (missing > 0) parts.push(`${count(missing)} ${now > ended ? 'unknown' : 'pending'}`);
  return parts.join(', ');
}

export function useStartRun(id: string, mode: 'live' | 'dry_run') {
  const api = useApi();
  const navigate = useNavigate();
  const client = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async () => {
      const path = { params: { path: { id } }, body: {} };
      return mode === 'live' ? readData(await api.POST('/programs/{id}/runs', path)) : readData(await api.POST('/programs/{id}/preview', path));
    },
    onSuccess: (run) => {
      snack(mode === 'live' ? 'Real run started.' : 'Practice run started. Nothing will change.');
      void client.invalidateQueries({ queryKey: ['program-runs', id] });
      navigate(`/runs/${run.runId}`);
    },
  });
}

export function StartRealRun({ id, latestPractice, title }: { id: string; latestPractice?: Run; title: string }) {
  const [open, setOpen] = useState(false);
  const start = useStartRun(id, 'live');
  const touched = actedOn(latestPractice);
  return (
    <>
      <Button icon="play" onClick={() => setOpen(true)}>Start a real run</Button>
      <Dialog title="Start a real run?" open={open} confirmLabel="Start the real run" busy={start.isPending} onClose={() => setOpen(false)} onConfirm={() => start.mutate()}>
        <p>CEAP will act on real records for &ldquo;{title}&rdquo;: it fills values and sends asks within today&rsquo;s budgets.</p>
        {latestPractice && <p>The latest practice run would touch about <strong>{count(touched)}</strong> records. A share is kept as the control group and left alone.</p>}
        <p>The first real run of a program waits for an approver before anything is sent.</p>
        {start.isError && <ErrorState error={start.error} />}
      </Dialog>
    </>
  );
}

interface ProgramRunsProps {
  id: string;
  runs: RunSummary[];
  title: string;
  handOff?: string;
  receiptDays?: number;
}

export function ProgramRuns({ id, runs, title, handOff, receiptDays = DEFAULT_RECEIPT_DAYS }: ProgramRunsProps) {
  const sorted = sortRuns(runs);
  const details = useRuns(sorted.map((r) => r.runId));
  const byId = new Map(details.flatMap((d) => (d.data ? [[d.data.runId, d.data] as const] : [])));
  const practice = useStartRun(id, 'dry_run');
  const latestPractice = sorted.find((r) => r.mode === 'dry_run');
  const columns: Column<RunSummary>[] = [
    { key: 'type', header: 'Run', render: (r) => <Link to={`/runs/${r.runId}`}>{label(r.mode)}</Link> },
    { key: 'status', header: 'Status', render: (r) => <StatusChip status={r.status} /> },
    { key: 'started', header: 'Started', render: (r) => <RelativeTime iso={r.startedAt} /> },
    { key: 'totals', header: 'Records', render: (r) => describeTotals(byId.get(r.runId)) },
  ];
  if (handOff) {
    const now = Date.now();
    columns.push({ key: 'file', header: 'Handed off (artifacts bucket)', render: (r) => handOffFile(id, r, handOff, byId.get(r.runId)) });
    columns.push({ key: 'receipts', header: 'Receipts from your tool', render: (r) => describeReceipts(byId.get(r.runId), receiptDays, now) });
  }
  const actions = (
    <>
      <Button variant="tonal" onClick={() => practice.mutate()} disabled={practice.isPending}>Practice run</Button>
      <StartRealRun id={id} title={title} latestPractice={latestPractice ? byId.get(latestPractice.runId) : undefined} />
    </>
  );
  return (
    <Card title="Runs" actions={actions}>
      <p className="muted">A practice run shows what CEAP would do and changes nothing. A real run acts on your records.</p>
      {practice.isError && <ErrorState error={practice.error} />}
      <DataTable caption="Runs" columns={columns} rows={sorted} rowKey={(r) => r.runId} empty="No run yet. Start with a practice run." />
    </Card>
  );
}
