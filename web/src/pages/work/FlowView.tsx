import { Link } from 'react-router-dom';
import { useAppConfig } from '../../api/context';
import { flowAnchor, plainStepText, resolveLink, stepState } from './flowWords';
import { ArchDiagram, StageDiagram } from './FlowDiagrams';
import { stageAnchor } from './flowDiagram';
import {
  consoleLink, describeRows, describeStage, describeStepCost, describeStepTime, funnelOf, groupTone, groupsOf, historyWords, type StepGroup,
} from './flowView';
import type { Flow, FlowStep } from './queries';

function Verdict({ flow }: { flow: Flow }) {
  const v = flow.verdict;
  if (!v) return null;
  return (
    <p className={`flow-verdict flow-verdict-${v.tone}`} role="status">
      <strong>{v.words}</strong>
      {v.next && <> {v.next}</>}
    </p>
  );
}

function ModelLine({ id, flow }: { id: string; flow: Flow }) {
  const m = flow.model;
  if (!m) return null;
  return <p className="flow-meta">Runs on <Link to={resolveLink(id, m.link) ?? m.link}>{m.name}</Link></p>;
}

function Funnel({ flow }: { flow: Flow }) {
  const stages = funnelOf(flow);
  if (stages.length === 0) return null;
  return (
    <ol className="flow-funnel" aria-label={`Counts of ${flow.title}`}>
      {stages.map((st, i) => (
        <li key={`${st.label}-${i}`}>
          <span className="flow-funnel-count">{describeStage(st)}</span>
          {st.note && <span className="flow-funnel-note">{st.note}</span>}
        </li>
      ))}
    </ol>
  );
}

function stepLine(s: FlowStep): string | undefined {
  if (s.state === 'failed') return s.reason ?? 'This step failed.';
  if (s.state === 'waiting_for_you') return s.needs;
  return s.text ? plainStepText(s.text) : s.reason;
}

function GroupCard({ id, group, anchor }: { id: string; group: StepGroup; anchor: string }) {
  return (
    <li className={`flow-group flow-group-${groupTone(group)}`} id={anchor} tabIndex={-1}>
      <h3 className="flow-group-title">{group.title}</h3>
      <ul className="flow-group-steps">
        {group.steps.map((s) => {
          const state = stepState(s);
          const line = stepLine(s);
          const link = resolveLink(id, s.link);
          return (
            <li key={s.name}>
              <span className={`flow-chip flow-chip-${state.tone}`}>{state.label}</span>{' '}
              {link ? <Link to={link}>{s.name}</Link> : s.name}
              {line && <span className="flow-step-line">{line}</span>}
            </li>
          );
        })}
      </ul>
    </li>
  );
}

function History({ flow }: { flow: Flow }) {
  const h = flow.history ?? [];
  if (h.length === 0) return null;
  return (
    <p className="flow-meta flow-history">
      <span className="muted">Past runs: </span>
      {h.map((r) => historyWords(r)).join(' · ')}
    </p>
  );
}

function RanOn({ s }: { s: FlowStep }) {
  const e = s.engineer;
  if (!e) return <>—</>;
  return <><span className="muted">{e.service}</span> <code>{e.resource}</code>{e.states.length > 0 && <> ({e.states.join(', ')})</>}</>;
}

function Wrote({ s }: { s: FlowStep }) {
  const paths = [...(s.engineer?.tables ?? []), ...(s.engineer?.output ? [s.engineer.output] : [])];
  if (paths.length === 0) return <>—</>;
  return <>{paths.map((t) => <code key={t} className="flow-path">{t}</code>)}</>;
}

function RecordLinks({ id, s, region }: { id: string; s: FlowStep; region?: string }) {
  const consoleUrl = consoleLink(region, s);
  const record = resolveLink(id, s.engineer?.record);
  if (!record && !consoleUrl) return <>—</>;
  return (
    <>
      {record && <Link to={record}>Run record</Link>}
      {record && consoleUrl && ' · '}
      {consoleUrl && <a href={consoleUrl} target="_blank" rel="noreferrer">Console</a>}
    </>
  );
}

function EngineerRow({ id, s, region, anchor }: { id: string; s: FlowStep; region?: string; anchor: string }) {
  return (
    <tr id={anchor} tabIndex={-1}>
      <th scope="row">{s.name}<span className="muted"> · {stepState(s).label}</span></th>
      <td><RanOn s={s} /></td>
      <td>{describeRows(s) ?? '—'}</td>
      <td>{describeStepTime(s) ?? '—'}</td>
      <td>{describeStepCost(s) ?? '—'}</td>
      <td><Wrote s={s} /></td>
      <td><RecordLinks id={id} s={s} region={region} /></td>
    </tr>
  );
}

function EngineerTable({ id, flow }: { id: string; flow: Flow }) {
  const region = useAppConfig().region;
  return (
    <div className="table-scroll">
      <table className="flow-engineer">
        <caption className="visually-hidden">{`What ran each step of ${flow.title}`}</caption>
        <thead><tr><th scope="col">Step</th><th scope="col">Ran on</th><th scope="col">Rows</th><th scope="col">Time</th><th scope="col">Cost</th><th scope="col">Wrote</th><th scope="col">Record</th></tr></thead>
        <tbody>{flow.steps.map((s, i) => <EngineerRow key={s.name} id={id} s={s} region={region} anchor={rowAnchor(flow.id, i)} />)}</tbody>
      </table>
    </div>
  );
}

function rowAnchor(flowId: string, step: number): string {
  return `${flowAnchor(flowId)}-row-${step}`;
}

/** RecipeFlowBody draws a recipe flow for its reader: the verdict and next step first, the model it runs on, the count
 * funnel of its newest run, its stages with honest ticks and its past runs; the engineer view adds what ran each step. */
export function RecipeFlowBody({ id, flow, engineer }: { id: string; flow: Flow; engineer: boolean }) {
  return (
    <>
      <Verdict flow={flow} />
      <ModelLine id={id} flow={flow} />
      {engineer && flow.diagram ? <ArchDiagram flow={flow} rowAnchor={(i) => rowAnchor(flow.id, i)} /> : <StageDiagram flow={flow} />}
      <Funnel flow={flow} />
      <ol className="flow-groups" aria-label={`Steps of ${flow.title}`}>
        {groupsOf(flow).map((g, i) => <GroupCard key={`${g.group}-${i}`} id={id} group={g} anchor={stageAnchor(flow.id, i)} />)}
      </ol>
      <History flow={flow} />
      {engineer && <EngineerTable id={id} flow={flow} />}
    </>
  );
}
