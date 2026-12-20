import { count } from '../../lib/format';
import { plainWords } from '../../lib/plainWords';
import { Button } from '../../ui/Button';
import { useSnackbar } from '../../ui/Snackbar';
import { describeProblem } from '../../ui/Surfaces';
import { DriverBars } from './Brain';
import { describeLabelDrivers } from './brainWords';
import { useBrain, useStartAction, type LearnedModel } from './homeQueries';
import { compareRows, describeCalibration, describeGate, describePredicts, describeScores, describeShare, describeShift, describeSpan, listEvidence, nameAccept, nameWindow, type OutcomeCard } from './outcomeWords';

function WindowTable({ card }: { card: OutcomeCard }) {
  const windows = card.windows ?? [];
  if (windows.length === 0) return null;
  return (
    <table className="window-table">
      <caption>Windows by time</caption>
      <thead><tr><th scope="col">Window</th><th scope="col">Dates</th><th scope="col">Positives</th><th scope="col">Negatives</th><th scope="col">Rate</th></tr></thead>
      <tbody>{windows.map((w) => <tr key={w.window}><td>{nameWindow(w)}</td><td>{describeSpan(w)}</td><td>{count(w.positives)}</td><td>{count(w.negatives)}</td><td>{describeShare(w)}</td></tr>)}</tbody>
    </table>
  );
}

function CompareTable({ card }: { card: OutcomeCard }) {
  const rows = compareRows(card);
  if (rows.length === 0) return null;
  return (
    <table className="compare-table">
      <caption>Model against the rule, on the full test window</caption>
      <thead><tr><th scope="col">Measure</th><th scope="col">Model</th><th scope="col">Rule</th><th scope="col">Gap, 95% bounds</th></tr></thead>
      <tbody>{rows.map(([k, m, r, g]) => <tr key={k}><td>{k}</td><td>{m}</td><td>{r}</td><td>{g}</td></tr>)}</tbody>
    </table>
  );
}

function Evidence({ card }: { card: OutcomeCard }) {
  return (
    <details className="evidence">
      <summary>Leakage, sample, cost and limits</summary>
      <ul className="value-list">{listEvidence(card).map(([k, v], i) => <li key={`${k}-${i}`}><span>{k}</span><span>{v}</span></li>)}</ul>
    </details>
  );
}

function Lines({ texts }: { texts: (string | undefined)[] }) {
  return <>{texts.filter((t): t is string => !!t).map((t) => <p key={t} className="muted">{plainWords(t)}</p>)}</>;
}

export function OutcomeCardView({ id, model, card }: { id: string; model: LearnedModel; card: OutcomeCard }) {
  const all = card.drivers ?? [];
  const drivers = all.filter((d) => !d.fromLabel);
  return (
    <section className="outcome-card" aria-label={`Model card: ${model.outcome}`}>
      <p>{plainWords(describePredicts(card))}</p>
      <p className={`gate ${card.passed ? 'passed' : ''}`}>{describeGate(card)}</p>
      <WindowTable card={card} />
      <CompareTable card={card} />
      <Lines texts={[card.rule && `Rule: ${card.rule}.`, describeCalibration(card), describeShift(card)]} />
      {drivers.length > 0 && <><span className="who">What moves it</span><DriverBars drivers={drivers} label={`What moves the model: ${model.outcome}`} /></>}
      <Lines texts={[describeLabelDrivers(all)]} />
      <Evidence card={card} />
      <Lines texts={[describeScores(card)]} />
      {model.state === 'suggested' && <AcceptButton id={id} model={model} card={card} />}
    </section>
  );
}

function AcceptButton({ id, model, card }: { id: string; model: LearnedModel; card: OutcomeCard }) {
  const start = useStartAction(id);
  const brain = useBrain(id);
  const notify = useSnackbar();
  const blocked = card.acceptBlocked ?? (card.state === 'running' ? 'The first model is still running.' : undefined);
  const accept = () => start.mutate({ actionId: model.name.replace(/^label-/, 'learn-'), body: {} }, {
    onSuccess: () => void brain.refetch(),
    onError: (e) => notify(`Could not accept: ${describeProblem(e)}`),
  });
  return (
    <p className="accept-line">
      <Button icon="check" disabled={!!blocked || start.isPending} onClick={accept}>{nameAccept(card)}</Button>
      {blocked && <span className="muted"> {blocked}</span>}
    </p>
  );
}
