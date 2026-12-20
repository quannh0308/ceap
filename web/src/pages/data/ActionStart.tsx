import { Link } from 'react-router-dom';
import { dateTime } from '../../lib/format';
import { Button, LinkButton } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { useSnackbar } from '../../ui/Snackbar';
import { describeProblem } from '../../ui/Surfaces';
import { useStartAction, type StartAction, type SuggestedAction } from './homeQueries';
import { startLabel, STATES } from './homeWords';

interface ActionStartProps {
  datasetId: string;
  action: SuggestedAction;
  primary?: boolean;
  body?: StartAction;
}

export function StateChip({ action }: { action: SuggestedAction }) {
  const state = STATES[action.state] ?? STATES.suggested;
  const on = action.kind === 'status_columns' && action.state === 'running';
  if (action.blocked?.startsWith('Stopped')) return <Chip tone="error">Stopped</Chip>;
  return <Chip tone={state.tone}>{on ? 'On' : state.label}</Chip>;
}

export function describeSince(action: SuggestedAction): string | undefined {
  if (action.note && action.state === 'running') return action.note;
  if (!action.since || action.state !== 'running') return undefined;
  const when = dateTime(action.since);
  return action.kind === 'status_columns' ? `On, last written ${when}` : `Running since ${when}`;
}

function StartedState({ action }: { action: SuggestedAction }) {
  const since = describeSince(action);
  return (
    <div className="action-start">
      {since ? <span className="action-since">{since}</span> : <StateChip action={action} />}
      {action.link && <Link to={action.link} className="action-open">Open</Link>}
    </div>
  );
}

function useRunAction(datasetId: string, action: SuggestedAction, body: StartAction) {
  const start = useStartAction(datasetId);
  const notify = useSnackbar();
  const run = () => start.mutate(
    { actionId: action.id, body },
    { onSuccess: (a) => notify(`${a.title}: ${(STATES[a.state] ?? STATES.suggested).label.toLowerCase()}`), onError: (e) => notify(`Could not start: ${describeProblem(e)}`) },
  );
  return { run, pending: start.isPending };
}

export function describeOutput(action: SuggestedAction): string | undefined {
  if (action.kind === 'program' && action.by === 'customers') {
    return `Makes a ${action.cadence ?? 'weekly'} list of these people for your campaign tool. CEAP sends nothing; your tool contacts them.`;
  }
  if (action.kind === 'campaign') return 'Sends each person one ask, and keeps a control group to measure what it changed.';
  return undefined;
}

export function buildStartBody(action: SuggestedAction, body?: StartAction): StartAction {
  if (action.kind !== 'campaign') return body ?? {};
  return { ...body, cadence: body?.cadence ?? action.cadence ?? 'daily' };
}

function BlockedStart({ action, label }: { action: SuggestedAction; label: string }) {
  return (
    <div className="action-start">
      <Button variant="outlined" icon="info" disabled aria-describedby={`blocked-${action.id}`}>{label}</Button>
      <span id={`blocked-${action.id}`} className="action-blocked">Can't start yet: {action.blocked ?? 'not possible yet'}</span>
    </div>
  );
}

function linkStart(datasetId: string, action: SuggestedAction, primary: boolean | undefined, cadence: string | undefined) {
  const variant = primary ? 'filled' : 'tonal';
  if (action.kind === 'outcome') {
    return <div className="action-start"><LinkButton to={action.link ?? `/data/${datasetId}/brain`} variant={variant} icon="info">See the outcome</LinkButton></div>;
  }
  if (action.kind === 'program' && action.link) {
    return <div className="action-start"><LinkButton to={action.link} variant={variant} icon="add">{startLabel(action, cadence)}</LinkButton></div>;
  }
  return undefined;
}

export function ActionStart({ datasetId, action, primary, body }: ActionStartProps) {
  const request = buildStartBody(action, body);
  const { run, pending } = useRunAction(datasetId, action, request);
  if (action.state === 'running' || action.state === 'done') return <StartedState action={action} />;
  if (action.state === 'blocked') return <BlockedStart action={action} label={startLabel(action, request.cadence)} />;
  const link = linkStart(datasetId, action, primary, request.cadence);
  if (link) return link;
  return (
    <div className="action-start">
      <Button variant={primary ? 'filled' : 'tonal'} icon="play" disabled={pending} onClick={run}>
        {startLabel(action, request.cadence)}
      </Button>
    </div>
  );
}
