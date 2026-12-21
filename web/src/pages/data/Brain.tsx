import type { ReactNode } from 'react';
import { Link, useParams } from 'react-router-dom';
import { count, dateTime, percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { Banner, Card, describeProblem, PageHeader, Skeleton } from '../../ui/Surfaces';
import { describeArrow, describeBandCaption, describeExpected, describeLabelCount, describeModel, describeRuleUse, describeUseLine, describeSplit, hintMeasure, isLearning, listMeasures, listUsers, LOOP_STATES, MODEL_STATES, nameLearnButton, refusedChip } from './brainWords';
import { useActions, useBrain, useLearnAgain, type DataBrain, type Driver, type LearnedModel, type SuggestedAction } from './homeQueries';
import { OutcomeCardView } from './OutcomeCardView';
import { SlotTable } from './SlotTable';
import { NotReady } from './NotReady';
import { TrustDetails, TrustLine } from '../Trust';
import { plainWords } from '../../lib/plainWords';

export function shortTime(iso: string): string {
  return dateTime(iso);
}

export function DriverBars({ drivers, label }: { drivers: Driver[]; label: string }) {
  const top = Math.max(...drivers.map((d) => d.weight), 0.01);
  return (
    <ul className="driver-list" aria-label={label}>
      {drivers.slice(0, 4).map((d) => {
        const { arrow, words } = describeArrow(d);
        return (
          <li key={d.feature}>
            <span className="driver-label"><span aria-hidden="true" className={`driver-arrow ${d.direction ?? 'mixed'}`}>{arrow}</span> {plainWords(words)}</span>
            <span className="meter" aria-hidden="true"><i style={{ width: `${Math.max(4, Math.round((d.weight / top) * 100))}%` }} /></span>
          </li>
        );
      })}
    </ul>
  );
}


function Measures({ model }: { model: LearnedModel }) {
  const rows = listMeasures(model);
  if (rows.length === 0) return null;
  return (
    <details className="evidence">
      <summary>How we measured</summary>
      <ul className="value-list measures">
        {rows.map(([k, v]) => <li key={k}><span>{k}{hintMeasure(k) && <small className="measure-hint">{hintMeasure(k)}</small>}</span><span>{v}</span></li>)}
        {model.trainedAt && <li><span>Learned</span><span>{dateTime(model.trainedAt)}</span></li>}
      </ul>
      {model.decider === 'rule' && <BandTable model={model} />}
    </details>
  );
}

function BandTable({ model }: { model: LearnedModel }) {
  const bands = model.bands ?? [];
  if (bands.length === 0) return null;
  return (
    <table className="band-table">
      <caption>{describeBandCaption(model)}</caption>
      <thead><tr><th scope="col">Band</th><th scope="col">Examples</th><th scope="col">Rate</th></tr></thead>
      <tbody>
        {bands.map((b) => <tr key={b.label}><td>{b.label}</td><td>{count(b.examples)}</td><td>{percent(b.rate)}</td></tr>)}
      </tbody>
    </table>
  );
}

function UsedBy({ id, model, actions }: { id: string; model: LearnedModel; actions: SuggestedAction[] }) {
  const users = listUsers(model, actions);
  if (users.length === 0) return null;
  return (
    <p className="used-by">
      <span className="who">Used by</span>{' '}
      {users.map((a, i) => (
        <span key={a.id}>{i > 0 && ', '}<Link to={`/data/${id}/actions?why=${a.id}`}>{a.title}</Link>{a.expectedValue !== undefined && ` (${describeExpected(a)?.replace('Expected outcomes: ', '')})`}</span>
      ))}
    </p>
  );
}

const USE_STATES: Record<string, { label: string; tone: 'success' | 'warning' | 'neutral' }> = {
  in_use: { label: 'In use', tone: 'success' },
  test_only: { label: 'Champion, test only', tone: 'warning' },
  rule_in_use: { label: 'Rule in use', tone: 'neutral' },
  not_used: { label: 'Not in use', tone: 'neutral' },
};

function chipOf(model: LearnedModel) {
  if (model.state === 'champion' && model.use) return USE_STATES[model.use.state];
  return refusedChip(model) ?? MODEL_STATES[model.state] ?? { label: model.state, tone: 'neutral' as const };
}

function ModelCard({ id, model, actions }: { id: string; model: LearnedModel; actions: SuggestedAction[] }) {
  const state = chipOf(model);
  const drivers = model.decider === 'rule' ? [] : model.drivers ?? [];
  const title = <>{plainWords(model.outcome)} <Chip tone={state.tone}>{state.label}</Chip></>;
  const trained = model.version !== undefined;
  const use = describeUseLine(model);
  return (
    <li className={`model-card ${model.state}`}>
      <Card title={title} label={plainWords(model.outcome)}>
        {trained && <TrustLine recipe={model.recipe} trust={model.trust} />}
        <p className="verdict">{describeModel(model)}</p>
        {!trained && <LabelCount model={model} />}
        {use && <p className="use-line">{use}</p>}
        {model.action && <ModelActionLine action={model.action} />}
        <RuleLines model={model} />
        <UsedBy id={id} model={model} actions={actions} />
        <ModelExtras id={id} model={model} drivers={drivers} />
        {trained && <><Measures model={model} /><TrustDetails recipe={model.recipe} trust={model.trust} /><p><Link to={`/models/${model.name}@${id}/health`}>Model health</Link></p></>}
      </Card>
    </li>
  );
}

/** ModelActionLine says what a model's scores feed, or why no action reads them, with its alert budget. */
function ModelActionLine({ action }: { action: NonNullable<LearnedModel['action']> }) {
  return (
    <div className="model-action" aria-label="What these scores feed">
      {action.weak && <Chip tone="warning">{action.weak}</Chip>}
      <p>{plainWords(action.text)}</p>
      {action.budget && <p className="muted">{action.budget}</p>}
    </div>
  );
}

function ModelExtras({ id, model, drivers }: { id: string; model: LearnedModel; drivers: Driver[] }) {
  return (
    <>
      {drivers.length > 0 && <><span className="who">What moves it</span><DriverBars drivers={drivers} label={`What moves: ${plainWords(model.outcome)}`} /></>}
      {model.card && <OutcomeCardView id={id} model={model} card={model.card} />}
      {model.slots && <SlotTable slots={model.slots} />}
    </>
  );
}

function LabelCount({ model }: { model: LearnedModel }) {
  const text = describeLabelCount(model);
  return text ? <p className="muted label-count">{text}</p> : null;
}

function RuleLines({ model }: { model: LearnedModel }) {
  const use = describeRuleUse(model);
  const split = describeSplit(model);
  return <>{use && <p className="rule-use">{use}</p>}{split && <p className="muted">{split}</p>}</>;
}

function LearningLoop({ loop }: { loop: DataBrain['loop'] }) {
  if (loop.length === 0) return null;
  return (
    <Card title="How CEAP learns" label="Learning loop">
      <ol className="loop-steps">
        {loop.map((s) => {
          const state = LOOP_STATES[s.state] ?? { label: s.state, tone: 'neutral' as const };
          return (
            <li key={s.step} className={`loop-step ${s.state}`}>
              <strong>{s.label}</strong>
              <Chip tone={state.tone}>{state.label}</Chip>
              {(s.at || s.state !== 'done') && <span className="muted loop-at">{s.at ? shortTime(s.at) : 'Not yet'}</span>}
              {s.note && <span className="loop-note">{s.note}</span>}
            </li>
          );
        })}
      </ol>
    </Card>
  );
}

function LearnButton({ id, brain }: { id: string; brain: DataBrain }) {
  const learn = useLearnAgain(id);
  const notify = useSnackbar();
  const busy = learn.isPending || isLearning(brain);
  if (brain.state === 'unavailable') return null;
  return (
    <Button icon="play" variant="outlined" disabled={busy} onClick={() => learn.mutate(undefined, { onError: (e) => notify(`Could not start learning: ${describeProblem(e)}`) })}>
      {nameLearnButton(brain, busy)}
    </Button>
  );
}

function BrainBody({ id, brain }: { id: string; brain: DataBrain }) {
  const actions = useActions(id).data?.actions ?? [];
  if (brain.state === 'unavailable' && brain.models.length === 0) return <NotReady titled what="Learning" reason={brain.reason} />;
  return (
    <>
      {isLearning(brain) && <Banner tone="info" icon="schedule">CEAP is learning from the latest outcomes. This takes a few minutes.</Banner>}
      <LearningLoop loop={brain.loop} />
      <ol className="model-cards" aria-label="Models">
        {brain.models.map((m) => <ModelCard key={m.name} id={id} model={m} actions={actions} />)}
      </ol>
    </>
  );
}

export function Brain() {
  const { id = '' } = useParams();
  const brain = useBrain(id);
  const header = (actions?: ReactNode) => <PageHeader title="What CEAP learned" subtitle="CEAP learns from this data's own outcomes, tests each model against a simple rule, and ranks actions with the winner." actions={actions} />;
  const programModels = <p className="muted">Programs train their own models too. <Link to="/models">See program models on Models</Link>.</p>;
  if (brain.isPending) return <Skeleton label="Loading what CEAP learned" />;
  if (brain.isError) return <div className="data-page">{header()}<NotReady titled failed what="Learning" error={brain.error} onRetry={() => void brain.refetch()} reason="CEAP is still setting up learning for this data. Check back soon." /></div>;
  return (
    <div className="data-page brain">
      {header(<LearnButton id={id} brain={brain.data} />)}
      <BrainBody id={id} brain={brain.data} />
      {programModels}
    </div>
  );
}
