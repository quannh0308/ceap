import { useEffect, useState } from 'react';
import { useLocation, useParams, useSearchParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Card, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { DatasetQuestions } from '../DatasetQuestions';
import { ActionStart, describeOutput, StateChip } from './ActionStart';
import { useActions, useBrain, useDataHome, type LearnedModel, type SuggestedAction } from './homeQueries';
import { AllAnswers } from './CanAnswer';
import { AskedQuestions } from './AskedQuestions';
import { BusinessActions } from './BusinessActions';
import { useProposals } from './briefQueries';
import { TallyLine } from './Proposals';
import { describeReach, nameWho } from './homeWords';
import { NotReady } from './NotReady';
import { DriverBars } from './Brain';
import { countTreated, describeArithmetic, describeChance, describeExpected, describeLearning, describeRank, describeSource } from './brainWords';
import { plainWords } from '../../lib/plainWords';

export function showPanel(): void {
  if (!window.matchMedia?.('(max-width: 1099px)').matches) return;
  requestAnimationFrame(() => document.getElementById('why-panel')?.scrollIntoView?.({ behavior: 'smooth', block: 'start' }));
}

export function rankActions(actions: SuggestedAction[]): SuggestedAction[] {
  return [...actions].sort((a, b) => a.rank - b.rank || b.count - a.count);
}

export function groupActions(actions: SuggestedAction[]): { title: string; actions: SuggestedAction[] }[] {
  const groups = [
    { title: 'Can start now', actions: actions.filter((a) => a.state !== 'blocked') },
    { title: 'Waiting on a fix', actions: actions.filter((a) => a.state === 'blocked') },
  ];
  return groups.filter((g) => g.actions.length > 0);
}

interface CardProps { id: string; action: SuggestedAction; position: number; total: number; open: boolean; onWhy: () => void }

function ActionCard({ id, action, position, total, open, onWhy }: CardProps) {
  return (
    <li className={`action-card${open ? ' open' : ''}`}>
      <div className="action-card-head">
        <span className="who">{position} of {total}{' \u00b7 '}{nameWho(action)}</span>
        {action.state !== 'suggested' && <StateChip action={action} />}
      </div>
      <strong className="action-title">{plainWords(action.title)}</strong>
      <span className="muted">{plainWords(action.why)} Reaches {describeReach(action)}.</span>
      {describeOutput(action) && <span className="action-output">{describeOutput(action)}</span>}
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
  const held = action.kind === 'campaign' && action.holdout ? action.count - countTreated(action) : undefined;
  return (
    <ul className="value-list">
      <li><span>Records reached</span><span>{describeReach(action)}</span></li>
      {held !== undefined && <li><span title="CEAP leaves these people out on purpose, so it can show what the campaign changed">Kept as the control group</span><span>{count(held)}</span></li>}
      {action.blocked && <li><span>Can't start yet</span><span>{action.blocked}</span></li>}
    </ul>
  );
}

function WhyLearned({ action, models }: { action: SuggestedAction; models: LearnedModel[] }) {
  const expected = describeExpected(action);
  return (
    <div className="why-learned">
      <p>{describeLearning(action, models)}</p>
      {expected && <p className="expected">{expected}</p>}
      {expected && <p className="muted arithmetic">{describeArithmetic(action)}. {describeChance(action)}{action.decider === 'rule' ? '' : `, ${describeSource(action)}`}.</p>}
      {(action.drivers ?? []).length > 0 && <DriverBars drivers={action.drivers ?? []} label="What moves the chance" />}
    </div>
  );
}

function WhyPanel({ id, action, position, models, focus }: { id: string; action: SuggestedAction; position: number; models: LearnedModel[]; focus: boolean }) {
  const [cadence, setCadence] = useState(action.cadence ?? 'daily');
  const campaign = action.kind === 'campaign';
  useEffect(() => { if (focus) showPanel(); }, [focus]);
  return (
    <Card title={`Why: ${plainWords(action.title)}`} label="Why this action" variant="elevated">
      <span id="why-panel" />
      <p className="rank-why">{describeRank(action, position)}</p>
      <p>{plainWords(action.why)}</p>
      {describeOutput(action) && <p className="action-output">{describeOutput(action)}</p>}
      <WhyLearned action={action} models={models} />
      <WhyFacts action={action} />
      {action.evidence && <details className="evidence"><summary>Evidence</summary><pre><code>{action.evidence}</code></pre></details>}
      {campaign && action.state === 'suggested' && <CadencePicker value={cadence} onChange={setCadence} />}
      <ActionStart datasetId={id} action={action} primary body={campaign ? { cadence } : undefined} />
    </Card>
  );
}

function ActionGroups({ id, actions, openId, onWhy }: { id: string; actions: SuggestedAction[]; openId: string; onWhy: (id: string) => void }) {
  return (
    <div className="action-groups" role="group" aria-label="Suggested actions">
      {groupActions(actions).map((g) => (
        <section key={g.title} aria-label={g.title}>
          <h2 className="action-group-title">{g.title}</h2>
          <ol className="action-cards" aria-label={g.title}>
            {g.actions.map((a) => {
              const position = actions.indexOf(a) + 1;
              return <ActionCard key={a.id} id={id} action={a} position={position} total={actions.length} open={a.id === openId} onWhy={() => onWhy(a.id)} />;
            })}
          </ol>
        </section>
      ))}
    </div>
  );
}

function ActionList({ id }: { id: string }) {
  const list = useActions(id);
  const models = useBrain(id).data?.models ?? [];
  const [params] = useSearchParams();
  const asked = params.get('why');
  const [openId, setOpenId] = useState<string | null>(asked);
  const [focus, setFocus] = useState(asked !== null);
  if (list.isPending) return <Skeleton label="Loading actions" />;
  if (list.isError) return <NotReady what="The action list" error={list.error} onRetry={() => void list.refetch()} />;
  const actions = rankActions(list.data.actions);
  const open = actions.find((a) => a.id === openId) ?? actions[0];
  if (!open) return <NotReady what="The action list" reason="CEAP has no action to suggest for this data yet." />;
  return (
    <div className="actions-layout">
      <ActionGroups id={id} actions={actions} openId={open.id} onWhy={(a) => { setOpenId(a); setFocus(true); showPanel(); }} />
      <WhyPanel key={open.id} id={id} action={open} position={actions.indexOf(open) + 1} models={models} focus={focus} />
    </div>
  );
}

function AnswersFold({ id }: { id: string }) {
  const home = useDataHome(id).data;
  const asked = useLocation().hash === '#can-answer';
  useEffect(() => {
    if (asked && home) document.getElementById('can-answer')?.scrollIntoView();
  }, [asked, home]);
  if (!home) return null;
  return <Fold title="What your data can answer" id="can-answer" open={asked}><AllAnswers home={home} /></Fold>;
}

/** ActionTally says where the actions stand in the one sentence every page reads. */
function ActionTally({ id }: { id: string }) {
  const proposals = useProposals(id).data;
  const actions = useActions(id).data;
  return <TallyLine text={proposals?.tally?.text ?? actions?.tally?.text} />;
}

export function Actions() {
  const { id = '' } = useParams();
  const [params] = useSearchParams();
  return (
    <div className="data-page">
      <PageHeader title="Actions" subtitle="What to do next. Business actions come first, then data requests and status columns." />
      <ActionTally id={id} />
      <BusinessActions id={id} />
      <h2 className="action-group-title">Data requests and status columns</h2>
      <ActionList key={params.get('why') ?? ''} id={id} />
      <AnswersFold id={id} />
      <Fold title="Questions CEAP asked" id="asked" open><AskedQuestions id={id} fallback={<DatasetQuestions id={id} />} /></Fold>
    </div>
  );
}
