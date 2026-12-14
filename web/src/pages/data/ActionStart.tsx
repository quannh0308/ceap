import { Link } from 'react-router-dom';
import { Button } from '../../ui/Button';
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
  return <Chip tone={state.tone}>{state.label}</Chip>;
}

function StartedState({ action }: { action: SuggestedAction }) {
  return (
    <div className="action-start">
      <StateChip action={action} />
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

export function buildStartBody(action: SuggestedAction, body?: StartAction): StartAction {
  if (action.kind !== 'campaign') return body ?? {};
  return { ...body, cadence: body?.cadence ?? action.cadence ?? 'daily' };
}

export function ActionStart({ datasetId, action, primary, body }: ActionStartProps) {
  const request = buildStartBody(action, body);
  const { run, pending } = useRunAction(datasetId, action, request);
  if (action.state === 'running' || action.state === 'done') return <StartedState action={action} />;
  const blocked = action.state === 'blocked';
  return (
    <div className="action-start">
      <Button variant={primary ? 'filled' : 'tonal'} icon="play" disabled={blocked || pending} onClick={run}>
        {startLabel(action, request.cadence)}
      </Button>
      {blocked && <span className="action-blocked">Blocked: {action.blocked ?? 'not possible yet'}</span>}
    </div>
  );
}
