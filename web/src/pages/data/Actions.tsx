import { useState } from 'react';
import { useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { DatasetQuestions } from '../DatasetQuestions';
import { ActionStart, StateChip } from './ActionStart';
import { useActions, type SuggestedAction } from './homeQueries';
import { describeReach, WHO } from './homeWords';
import { NotReady } from './NotReady';
import { DriverBars } from './Brain';
import { describeChance, describeExpected, describeSource, NOT_LEARNED } from './brainWords';

export function showPanel(): void {
  if (!window.matchMedia?.('(max-width: 1099px)').matches) return;
  requestAnimationFrame(() => document.getElementById('why-panel')?.scrollIntoView?.({ behavior: 'smooth', block: 'start' }));
}

export function rankActions(actions: SuggestedAction[]): SuggestedAction[] {
  return [...actions].sort((a, b) => a.rank - b.rank || b.count - a.count);
}

function ActionCard({ id, action, position, total, open, onWhy }: { id: string; action: SuggestedAction; position: number; total: number; open: boolean; onWhy: () => void }) {
  return (
    <li className={`action-card${open ? ' open' : ''}${position === 1 ? ' top' : ''}`}>
      <div className="action-card-head">
        <span className="who">{position} of {total}{' \u00b7 '}{WHO[action.by] ?? action.by}</span>
        {action.state !== 'suggested' && <StateChip action={action} />}
      </div>
      <strong className="action-title">{action.title}</strong>
      <span className="muted">{action.why} Reaches {describeReach(action)}.</span>
      {action.expectedValue !== undefined && <span className="expected">{describeExpected(action)}</span>}
      <div className="action-card-foot">
        <ActionStart datasetId={id} action={action} primary={position === 1} />
        <Button variant="text" aria-expanded={open} onClick={onWhy}>Why</Button>
      </div>
    </li>
  );
}

function CadencePicker({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <fieldset className="cadence">
      <legend>How often</legend>
      {['daily', 'weekly'].map((c) => (
        <label key={c}><input type="radio" name="cadence" value={c} checked={value === c} onChange={() => onChange(c)} /> {c === 'daily' ? 'Daily' : 'Weekly'}</label>
      ))}
    </fieldset>
  );
}

function WhyFacts({ action }: { action: SuggestedAction }) {
  const held = action.kind === 'campaign' && action.holdout ? Math.round(action.count * action.holdout) : undefined;
  return (
    <ul className="value-list">
      <li><span>Records reached</span><span>{describeReach(action)}</span></li>
      {held !== undefined && <li><span title="CEAP leaves these people out on purpose, so it can show what the campaign changed">Kept as a comparison group</span><span>{count(held)}</span></li>}
      {action.blocked && <li><span>Can't start yet</span><span>{action.blocked}</span></li>}
    </ul>
  );
}

function WhyLearned({ action }: { action: SuggestedAction }) {
  const expected = describeExpected(action);
  if (!expected) return <p className="muted">{NOT_LEARNED}</p>;
  return (
    <div className="why-learned">
      <p className="expected">{expected}</p>
      <p className="muted">{describeChance(action)}, {describeSource(action)}.</p>
      {(action.drivers ?? []).length > 0 && <DriverBars drivers={action.drivers ?? []} label="What moves the chance" />}
    </div>
  );
}

function WhyPanel({ id, action }: { id: string; action: SuggestedAction }) {
  const [cadence, setCadence] = useState(action.cadence ?? 'daily');
  const campaign = action.kind === 'campaign';
  return (
    <Card title={`Why: ${action.title}`} label="Why this action" variant="elevated">
      <span id="why-panel" />
      <p>{action.why}</p>
      <WhyLearned action={action} />
      <WhyFacts action={action} />
      {action.evidence && <details className="evidence"><summary>Evidence</summary><pre><code>{action.evidence}</code></pre></details>}
      {campaign && action.state === 'suggested' && <CadencePicker value={cadence} onChange={setCadence} />}
      <ActionStart datasetId={id} action={action} primary body={campaign ? { cadence } : undefined} />
    </Card>
  );
}

function ActionList({ id }: { id: string }) {
  const list = useActions(id);
  const [openId, setOpenId] = useState<string | null>(null);
  if (list.isPending) return <Skeleton label="Loading actions" />;
  if (list.isError) return <NotReady what="The action list" />;
  const actions = rankActions(list.data.actions);
  const open = actions.find((a) => a.id === openId) ?? actions[0];
  if (!open) return <NotReady what="The action list" reason="CEAP has no action to suggest for this data yet." />;
  return (
    <div className="actions-layout">
      <ol className="action-cards" aria-label="Suggested actions">
        {actions.map((a, i) => <ActionCard key={a.id} id={id} action={a} position={i + 1} total={actions.length} open={a.id === open.id} onWhy={() => { setOpenId(a.id); showPanel(); }} />)}
      </ol>
      <WhyPanel key={open.id} id={id} action={open} />
    </div>
  );
}

export function Actions() {
  const { id = '' } = useParams();
  return (
    <div className="data-page">
      <PageHeader title="Actions" subtitle="What to do next. Actions that can run come first, then the ones that wait on a fix." />
      <ActionList id={id} />
      <Fold title="Questions CEAP asked about this data"><DatasetQuestions id={id} /></Fold>
    </div>
  );
}
