import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { DataTable, type Column } from '../../ui/DataTable';
import { Card, EmptyState, ErrorState, Skeleton } from '../../ui/Surfaces';
import { useUnits } from './Tree';
import { UnitPick, usd } from './UnitPick';

type Budget = components['schemas']['BudgetLimit'];
type Limits = components['schemas']['UnitLimits'];
type Input = components['schemas']['LimitsInput'];

const BUDGET_NAMES: Record<string, string> = { ai: 'AI budget (model calls)', glue: 'Data jobs (copies, model training, large queries)' };

function fromText(b: Budget, unit: string): string {
  if (b.limit === undefined) return 'No unit on the path sets one';
  return b.from === unit ? 'Set here' : `From ${b.fromName}`;
}

const BUDGET_COLUMNS = (unit: string): Column<Budget>[] => [
  { key: 'kind', header: 'Budget', render: (b) => BUDGET_NAMES[b.kind] },
  { key: 'limit', header: 'Limit per month', render: (b) => usd(b.limit) },
  { key: 'from', header: 'Comes from', render: (b) => fromText(b, unit) },
  { key: 'spent', header: 'Spent this month', render: (b) => usd(b.spent) },
  { key: 'reserved', header: 'Held for running jobs', render: (b) => usd(b.reserved) },
  { key: 'parent', header: 'Limit above', render: (b) => usd(b.parentLimit) },
];

function quietText(hours: number[]): string {
  if (hours.length === 0) return 'none';
  return `${hours.length} UTC hours: ${hours.join(', ')}`;
}

function readNumber(v: string): number | undefined {
  return v.trim() === '' ? undefined : Number(v);
}

function readForm(f: Record<string, string>): Input {
  const out: Input = { aiUsdMonth: readNumber(f.ai), glueUsdMonth: readNumber(f.glue), asksPerPerson30d: readNumber(f.asks),
    experimentUsd: readNumber(f.expUsd), experimentTrials: readNumber(f.expTrials) };
  if (f.from !== '' && f.to !== '') out.quietHours = { from: Number(f.from), to: Number(f.to) };
  if (f.auto !== '') out.autoTrainFirstModel = f.auto === 'on';
  return out;
}

function text(v: number | undefined): string {
  return v === undefined ? '' : String(v);
}

function writeForm(own: Input): Record<string, string> {
  return { ai: text(own.aiUsdMonth), glue: text(own.glueUsdMonth), asks: text(own.asksPerPerson30d), from: text(own.quietHours?.from), to: text(own.quietHours?.to),
    expUsd: text(own.experimentUsd), expTrials: text(own.experimentTrials),
    auto: own.autoTrainFirstModel === undefined ? '' : own.autoTrainFirstModel ? 'on' : 'off' };
}

function LimitsForm({ limits }: { limits: Limits }) {
  const api = useApi();
  const client = useQueryClient();
  const [f, setF] = useState<Record<string, string>>(() => writeForm(limits.own));
  const save = useMutation({
    mutationFn: async () => readData(await api.PUT('/org/units/{id}/limits', { params: { path: { id: limits.unit } }, body: readForm(f) })),
    onSuccess: () => void client.invalidateQueries({ queryKey: ['org', 'limits'] }),
  });
  const field = (key: string, text: string) => (
    <label className="field">{text}<input inputMode="decimal" value={f[key]} onChange={(e) => setF({ ...f, [key]: e.target.value })} /></label>
  );
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate(); };
  return (
    <form onSubmit={submit} aria-label="Set the limits" className="org-form">
      {field('ai', 'AI budget, USD per month')}{field('glue', 'Data jobs budget, USD per month')}
      {field('asks', 'Most asks per person in 30 days')}{field('from', 'Quiet from, UTC hour')}{field('to', 'Quiet until, UTC hour')}
      {field('expUsd', 'Most one experiment spends, USD (0.01 to 20; empty is 2.00)')}{field('expTrials', 'Most trials per experiment (1 to 8; empty is 8)')}
      <label className="field">Train a capped first model on each settled version
        <select value={f.auto} onChange={(e) => setF({ ...f, auto: e.target.value })}>
          <option value="">As the unit above (on by default)</option><option value="on">On</option><option value="off">Off</option>
        </select>
      </label>
      <Button type="submit" disabled={save.isPending}>Save the limits</Button>
      {save.isError && <ErrorState error={save.error} />}
    </form>
  );
}

function AutoTrainLine({ on, from }: { on: boolean; from?: string }) {
  const where = from ? ` (set on ${from})` : ' (the default)';
  return <p>Capped first model (at most 0.50 USD) on each settled version with a label: {on ? 'on' : 'off'}{where}. Nothing scores or acts until a person accepts it.</p>;
}

function ExperimentCapsLine({ own }: { own: Input }) {
  const defaults = own.experimentUsd === undefined && own.experimentTrials === undefined ? ' (the defaults)' : '';
  return (
    <>
      <p>One experiment spends at most {(own.experimentUsd ?? 2).toFixed(2)} USD on at most {own.experimentTrials ?? 8} trials{defaults}.</p>
      <p className="muted">An experiment tests a proposed change to a model recipe on your stored data before anyone accepts it. A trial is one set of settings the experiment tries; it sends nothing to anyone.</p>
    </>
  );
}

function LimitsCard({ unit, admin }: { unit: string; admin: boolean }) {
  const api = useApi();
  const limits = useQuery({ queryKey: ['org', 'limits', unit], queryFn: async () => readData(await api.GET('/org/units/{id}/limits', { params: { path: { id: unit } } })) });
  if (limits.isPending) return <Skeleton lines={3} />;
  if (limits.isError) return <ErrorState error={limits.error} onRetry={() => void limits.refetch()} />;
  const l = limits.data;
  return (
    <>
      <DataTable caption={`Budgets of ${l.unitName}`} columns={BUDGET_COLUMNS(unit)} rows={l.budgets} rowKey={(b) => b.kind} />
      <p>Most asks per person in 30 days: {l.asksPerPerson30d ?? 'no rule'}{l.asksFrom && l.asksFrom !== unit ? ` (from ${l.asksFrom})` : ''}. Asks by every unit count toward one person.</p>
      <p>Quiet hours: {quietText(l.quietHours)}{l.quietFrom.length > 0 ? `, set on ${l.quietFrom.join(', ')}` : ''}.</p>
      <AutoTrainLine on={l.autoTrainFirstModel !== false} from={l.autoTrainFrom} />
      <ExperimentCapsLine own={l.own} />
      {admin && <LimitsForm key={unit} limits={l} />}
    </>
  );
}

export function LimitsTab() {
  const units = useUnits();
  const [picked, setPicked] = useState('');
  if (units.isPending) return <Skeleton lines={3} />;
  if (units.isError) return <EmptyState title="No organization yet" text="Run the move to a root unit on this stage first." />;
  const reach = units.data.items.filter((u) => u.inReach);
  const unit = reach.find((u) => u.id === picked) ?? reach[0];
  if (!unit) return <EmptyState title="No role yet" text="An admin of a unit can give you a role." />;
  return (
    <Card title="Limits">
      <p className="muted">Spend counts toward the unit and every unit above it. A data job counts at its largest possible cost while it runs, so two jobs cannot pass a limit together. At a limit CEAP stops new automatic work and names the unit. A limit is never above the limit of the unit above.</p>
      <UnitPick units={reach} value={unit.id} onChange={setPicked} />
      <LimitsCard unit={unit.id} admin={unit.role === 'admin'} />
    </Card>
  );
}
