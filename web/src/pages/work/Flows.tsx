import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { useAppConfig } from '../../api/context';
import { buildConsoleUrl } from '../../config';
import { CardDiagram, DiagramLegend } from '../../ui/CardDiagram';
import { Fold } from '../../ui/Surfaces';
import { RecipeFlowBody } from './FlowView';
import { isGrouped } from './flowView';
import { describeChanges, describeFlow, describeSource, describeTrouble, flowAnchor, isFolded, resolveLink, toStepCards } from './flowWords';
import type { Flow, Flows } from './queries';

export const VIEW_KEY = 'ceap.pipelineView';

export function readView(): 'customer' | 'engineer' {
  return globalThis.localStorage?.getItem(VIEW_KEY) === 'engineer' ? 'engineer' : 'customer';
}

export function ViewToggle({ view, onChange }: { view: 'customer' | 'engineer'; onChange: (v: 'customer' | 'engineer') => void }) {
  const pick = (v: 'customer' | 'engineer') => {
    globalThis.localStorage?.setItem(VIEW_KEY, v);
    onChange(v);
  };
  return (
    <div className="view-toggle" role="group" aria-label="View">
      <button type="button" aria-pressed={view === 'customer'} onClick={() => pick('customer')}>Customer view</button>
      <button type="button" aria-pressed={view === 'engineer'} onClick={() => pick('engineer')}>Engineer view</button>
    </div>
  );
}

function ConsoleLink({ flow }: { flow: Flow }) {
  const region = useAppConfig().region;
  const execution = flow.lastRun?.execution;
  const job = flow.steps.find((s) => s.engineer?.service === 'glue')?.engineer?.resource;
  const url = execution ? buildConsoleUrl(region, execution, job) : undefined;
  return url ? <a href={url} target="_blank" rel="noreferrer">Open in AWS console</a> : null;
}

function FlowFoot({ id, flow, engineer }: { id: string; flow: Flow; engineer: boolean }) {
  const decision = flow.state === 'proposed' ? flow.decision : undefined;
  const times = flow.kind === 'new_data' ? flow.link : undefined;
  return (
    <p className="flow-foot">
      {decision && <Link to={resolveLink(id, flow.link) ?? `/data/${id}/actions`}>{`Waits for you: ${decision}`}</Link>}
      {times && <Link to={times}>See times per step</Link>}
      {engineer && <><span className="muted">{describeSource(flow)}</span> <ConsoleLink flow={flow} /></>}
    </p>
  );
}

/** FlowBody draws a flow's steps: a recipe flow by its stages and counts, any other flow as its step diagram. */
function FlowBody({ id, flow, engineer, plain }: { id: string; flow: Flow; engineer: boolean; plain: boolean }) {
  if (isGrouped(flow)) return <RecipeFlowBody id={id} flow={flow} engineer={engineer} />;
  const lane = { name: `Steps of ${flow.title}`, cards: toStepCards(id, flow, engineer) };
  return lane.cards.length > 0 ? <CardDiagram label={lane.name} lanes={[lane]} plain={plain} hideLaneNames /> : null;
}

function FlowRow({ id, flow, engineer, plain }: { id: string; flow: Flow; engineer: boolean; plain: boolean }) {
  const proposed = flow.state === 'proposed';
  return (
    <section className={proposed ? 'flow-row flow-proposed' : 'flow-row'} aria-label={flow.title} id={flowAnchor(flow.id)}>
      <h2 className="flow-title">{proposed && <span className="flow-tag">Proposed</span>} {flow.title}</h2>
      <p className="flow-meta">{describeFlow(flow)}</p>
      {describeTrouble(flow) && <p className="flow-note flow-trouble" role="alert">{describeTrouble(flow)}</p>}
      {flow.note && <p className={flow.drift ? 'flow-note' : 'flow-note muted'} role={flow.drift ? 'note' : undefined}>{flow.note}</p>}
      <FlowBody id={id} flow={flow} engineer={engineer} plain={plain} />
      <FlowFoot id={id} flow={flow} engineer={engineer} />
    </section>
  );
}

function useScrollToFlow(ready: boolean) {
  const { hash } = useLocation();
  useEffect(() => {
    if (ready && hash.startsWith('#flow-')) document.getElementById(hash.slice(1))?.scrollIntoView?.({ block: 'start' });
  }, [ready, hash]);
}

function flowsWord(n: number): string {
  return `${n} ${n === 1 ? 'flow' : 'flows'}`;
}

function opened(flows: Flow[]): boolean {
  return flows.some((f) => window.location.hash === `#${flowAnchor(f.id)}`);
}

/** FlowsPanel draws the flows CEAP runs under a heading that counts them, then the flows that do not run yet and the
 * test and hidden ones, each in its own fold with its count, and announces state changes once per poll. */
export function FlowsPanel({ id, data, plain }: { id: string; data: Flows; plain: boolean }) {
  const [view, setView] = useState(readView);
  useScrollToFlow(data.flows.length > 0);
  const engineer = data.engineer && view === 'engineer';
  const real = data.flows.filter((f) => !isFolded(f));
  const tests = data.flows.filter(isFolded);
  const live = real.filter((f) => f.state === 'live');
  const proposed = real.filter((f) => f.state === 'proposed');
  return (
    <div className="flows">
      <div className="flows-head">
        <h2 className="loop-title">{`Flows CEAP runs (${live.length})`}</h2>
        {data.engineer && <ViewToggle view={view} onChange={setView} />}
      </div>
      <p className="visually-hidden" aria-live="polite">{describeChanges(real)}</p>
      {live.length === 0 && <p className="muted">No flow has run for this data yet.</p>}
      {live.map((f) => <FlowRow key={f.id} id={id} flow={f} engineer={engineer} plain={plain} />)}
      {proposed.length > 0 && (
        <Fold title={`Not running yet (${flowsWord(proposed.length)})`} open={opened(proposed)}>
          <p className="muted">Flows that wait for you: a recipe you have not accepted, or a proposal you have not turned on. None of them runs until you do.</p>
          {proposed.map((f) => <FlowRow key={f.id} id={id} flow={f} engineer={engineer} plain={plain} />)}
        </Fold>
      )}
      {tests.length > 0 && (
        <Fold title={`Test and hidden recipes (${flowsWord(tests.length)})`} open={opened(tests)}>
          <p className="muted">Flows of recipes and programs a build made to test CEAP, and of recipes you hid or whose data is not here. They are kept for the record.</p>
          {tests.map((f) => <FlowRow key={f.id} id={id} flow={f} engineer={engineer} plain={plain} />)}
        </Fold>
      )}
      {data.moreProposed > 0 && <p><Link to={`/data/${id}/proposals`}>{`${data.moreProposed} more in Proposals and Actions`}</Link></p>}
      {!plain && <DiagramLegend />}
    </div>
  );
}
