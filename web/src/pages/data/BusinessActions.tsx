import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { count } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip, type Tone } from '../../ui/Chip';
import { Fold, Skeleton } from '../../ui/Surfaces';
import { Link } from 'react-router-dom';
import { useProposals } from './briefQueries';
import { useActions, type SuggestedAction } from './homeQueries';
import { ModelPlan } from './ModelPlans';
import { plainWords } from '../../lib/plainWords';

type BusinessAction = components['schemas']['BusinessAction'];
type AskCheck = components['schemas']['AskCheck'];
type GuidancePlan = components['schemas']['GuidancePlan'];
type GuidanceRead = components['schemas']['GuidanceRead'];
type GuidanceTest = components['schemas']['GuidanceTest'];

export const STRENGTH_WORDS: Record<string, string> = {
  observed: 'Observed',
  estimated_from_change: 'Estimated from a change',
  proven_by_test: 'Proven by test',
};
const STRENGTH_TONE: Record<string, Tone> = { observed: 'neutral', estimated_from_change: 'warning', proven_by_test: 'success' };
const KIND_WORDS: Record<string, string> = {
  guidance: 'Guidance through Route',
  route: 'Route to your system',
  ask: 'Ask with a holdout',
  review: 'Review queue',
  plan: 'Plan',
  price_test: 'Price test',
  peak_push: 'Peak push',
  warning: 'Warning',
};

/** zoneWords names a zone by its lookup name with its id, such as "Midtown Center (161)". */
export function zoneWords(id: string, name?: string): string {
  return name ? `${name} (${id})` : `zone ${id}`;
}

function signed(v: number): string {
  return `${v > 0 ? '+' : ''}${v.toFixed(1)}`;
}

/** ReplayBlock shows a past window read as if a test ran on it, under its "replay, not a test" label. */
export function ReplayBlock({ read }: { read: GuidanceRead }) {
  return (
    <div className="replay" aria-label="Replay, not a test">
      <Chip tone="warning">Replay, not a test</Chip>
      <p>{plainWords(read.text)}</p>
      <p>
        Mean per-pair difference {signed(read.effectPct)} points, 95% interval {signed(read.lowPct)} to {signed(read.highPct)}, over {read.pairs} pairs and{' '}
        {read.weeks} weeks ({read.from} to {read.to}). Half-way upper bound {signed(read.halfHigh)}: {read.stopped ? 'a test would stop here' : 'a test would go on'}.
      </p>
    </div>
  );
}

function useStartGuidance(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (goalMetric?: string) =>
      readData(await api.POST('/datasets/{id}/guidance', { params: { path: { id } }, body: goalMetric ? { goalMetric } : {} })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['data-proposals', id] }),
  });
}

/** GuidanceStart starts the test once its power check passed; a goal conflict asks for the goal metric first. */
export function StartedTest({ test }: { test: GuidanceTest }) {
  return (
    <p className="guidance-test" aria-label="Started test">
      <Chip tone="primary">{test.state === 'waiting_for_data' ? 'Started, waiting for new data' : 'Reading'}</Chip>{' '}
      Window {test.start} to {test.end}. {test.read.text}
    </p>
  );
}

function GuidanceStart({ id, plan, test, stopped }: { id: string; plan: GuidancePlan; test?: GuidanceTest; stopped?: boolean }) {
  const start = useStartGuidance(id);
  if (test) return <StartedTest test={test} />;
  if (!plan.power.passed || plan.refused || stopped) return null;
  const metrics = plan.conflict ? ['rides', 'revenue'] : [undefined];
  return (
    <div className="guidance-start">
      {metrics.map((m) => (
        <Button key={m ?? 'start'} variant="tonal" disabled={start.isPending} onClick={() => start.mutate(m)}>
          {m ? `Start the test, goal metric ${m}` : 'Start the test'}
        </Button>
      ))}
      {start.isError && <p role="alert">The test did not start: {String(start.error)}</p>}
    </div>
  );
}

/** GuidanceDetail shows the guidance program: the fixed matched pairs, the power check, the goal check and the replay. */
export function GuidanceDetail({ plan, id = '', test, stopped }: { plan: GuidancePlan; id?: string; test?: GuidanceTest; stopped?: boolean }) {
  const pw = plan.power;
  return (
    <div className="guidance">
      <p>Message: {plan.message} Sent {plan.schedule}. CEAP sends no message to riders; your system gets the zone list.</p>
      <p className="muted">{plan.newData}</p>
      {plan.conflict && <p className="warning-text" role="alert">{plan.conflict}</p>}
      <p>
        <Chip tone={pw.passed ? 'success' : 'error'}>{pw.passed ? 'Power check passed' : 'Power check refused'}</Chip>{' '}
        A/A read on the last {pw.weeks} weeks with the same {pw.pairs} pairs: the test can see {pw.mdePct.toFixed(1)}% in {pw.duration} weeks; the target is {pw.targetPct.toFixed(1)}%.
      </p>
      {plan.refused && <p className="warning-text">{plan.refused}</p>}
      <Fold title={`${plan.pairs.length} matched pairs of zones that do not touch`}>
        <table className="pairs">
          <caption>Pairs matched on weekday daytime rides per weekday and trip speed, {plan.from} to {plan.to}. One zone of each pair is held out.</caption>
          <thead><tr><th scope="col">Treated zone</th><th scope="col">Rides a day</th><th scope="col">mph</th><th scope="col">Held-out zone</th><th scope="col">Rides a day</th><th scope="col">mph</th></tr></thead>
          <tbody>
            {plan.pairs.map((p) => (
              <tr key={p.treated}>
                <td>{zoneWords(p.treated, p.treatedName)}</td><td>{count(Math.round(p.rides))}</td><td>{p.speed.toFixed(1)}</td>
                <td>{zoneWords(p.held, p.heldName)}</td><td>{count(Math.round(p.heldRides))}</td><td>{p.heldSpeed.toFixed(1)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </Fold>
      {plan.replay && <ReplayBlock read={plan.replay} />}
      {id && <GuidanceStart id={id} plan={plan} test={test} stopped={stopped} />}
    </div>
  );
}

/** Plan shows the action's guidance program, and says first when the data stopped and the plan is a worked example. */
function Plan({ id, action }: { id: string; action: BusinessAction }) {
  return (
    <>
      {action.example && <p className="warning-text example-note">{action.example}</p>}
      {action.guidance && <GuidanceDetail plan={action.guidance} id={id} test={action.test} stopped={!!action.example} />}
    </>
  );
}

function BusinessCard({ id, action, total }: { id: string; action: BusinessAction; total: number }) {
  return (
    <li className={`action-card business${action.rank === 1 ? ' top' : ''}`}>
      <div className="action-card-head">
        <span className="who">{action.rank} of {total} · {KIND_WORDS[action.kind] ?? plainWords(action.kind.toLowerCase())}</span>
        {action.strength ? <Chip tone={STRENGTH_TONE[action.strength] ?? 'neutral'}>{STRENGTH_WORDS[action.strength]}</Chip> : <Chip tone="warning">Effect unknown</Chip>}
      </div>
      <strong className="action-title">{plainWords(action.title)}</strong>
      {action.weak && <Chip tone="warning">{action.weak}</Chip>}
      <dl className="business-facts">
        <dt>Goal</dt><dd>{plainWords(action.goal)}</dd>
        <dt>Where</dt><dd>{plainWords(action.where)}</dd>
        <dt>Expected effect</dt><dd>{action.effect}</dd>
        <dt>Who can do it</dt><dd>{action.who}</dd>
        <dt>Next rung</dt><dd>{action.next}</dd>
      </dl>
      <Plan id={id} action={action} />
      <ModelPlan id={id} action={action} />
      {action.saw.length > 0 && (
        <Fold title="What CEAP saw">
          <ul className="saw">{action.saw.map((s) => <li key={s}>{plainWords(s)}</li>)}</ul>
        </Fold>
      )}
    </li>
  );
}

/** AskCard says who CEAP can ask in this data, and what is possible without a person key. */
export function AskCard({ ask }: { ask: AskCheck }) {
  return (
    <section className="ask-check" aria-label="Who CEAP can ask">
      <h3>Who CEAP can ask</h3>
      <p>{plainWords(ask.text)}</p>
      {ask.notPossible.length > 0 && <p className="muted">Not possible: {ask.notPossible.join('; ')}.</p>}
      <p className="muted">Possible: {ask.possible.join('; ')}.</p>
    </section>
  );
}

/** goalSteps are the checks, campaigns and programs that serve the family's goal, the steps the brief suggests when no
 * business action passed its checks; the list below holds them with the data requests and status columns. */
export function goalSteps(actions: SuggestedAction[]): SuggestedAction[] {
  return actions.filter((a) => a.state !== 'blocked' && ['check', 'campaign', 'program'].includes(a.kind)).sort((a, b) => a.rank - b.rank);
}

function GoalSteps({ steps }: { steps: SuggestedAction[] }) {
  return (
    <>
      <p className="muted">No business action passed its checks yet. CEAP suggests these steps for your goal:</p>
      <ul className="goal-steps" aria-label="Steps for your goal">
        {steps.map((a) => <li key={a.id}><Link to={`?why=${encodeURIComponent(a.id)}`}>{plainWords(a.title)}</Link></li>)}
      </ul>
    </>
  );
}

function BusinessList({ id, business, reason }: { id: string; business: BusinessAction[]; reason?: string }) {
  const steps = goalSteps(useActions(id).data?.actions ?? []);
  if (business.length === 0 && steps.length > 0) return <GoalSteps steps={steps} />;
  if (business.length === 0) return <p className="muted">No business action yet{reason ? `: ${reason}` : '.'}</p>;
  return (
    <ol className="action-cards" aria-label="Business actions">
      {business.map((a) => <BusinessCard key={a.id} id={id} action={a} total={business.length} />)}
    </ol>
  );
}

/** BusinessActions shows the business actions under their goal, above the data requests and status columns. */
export function BusinessActions({ id }: { id: string }) {
  const q = useProposals(id);
  if (q.isPending) return <Skeleton label="Loading business actions" />;
  return (
    <section className="business-actions" aria-label="Business actions">
      <h2 className="action-group-title">Business actions</h2>
      <BusinessList id={id} business={q.data?.business ?? []} reason={q.data?.businessReason} />
      {q.data?.ask && <AskCard ask={q.data.ask} />}
    </section>
  );
}
