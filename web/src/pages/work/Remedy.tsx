import { Link, useParams } from 'react-router-dom';
import { count, dateTime } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip, type Tone } from '../../ui/Chip';
import { Banner, Card, ErrorState, PageHeader, Skeleton } from '../../ui/Surfaces';
import { share, useModelGaps, useModelRemedy, useRemedyActions, type ModelGaps, type ModelRemedy, type RemedyRung } from './healthQueries';
import { SourceButton } from './SourcePanel';

const GATE_WORDS: Record<string, string> = { passed: 'Gate passed', failed: 'Gate failed', not_run: 'Gate not run', person: 'A person decides' };
const GATE_TONES: Record<string, Tone> = { passed: 'success', failed: 'error', not_run: 'neutral', person: 'neutral' };
const ACTION_WORDS: Record<string, string> = { proposed: 'Proposed', applied: 'Applied', accepted: 'Accepted', rolled_back: 'Rolled back', capped: 'Stopped by a cap', failed: 'Failed its gate', mode: 'Mode changed' };
const MODES: { id: string; label: string; text: string }[] = [
  { id: 'off', label: 'Off', text: 'CEAP runs no rung and the weekly relearn trains nothing.' },
  { id: 'propose', label: 'Propose', text: 'Rung 0 runs on its own; every other passed gate waits for you.' },
  { id: 'auto', label: 'Auto', text: 'Rungs 0 to 3 run on their own within their caps; rungs 4 and 5 always wait for you.' },
];

function Back({ name }: { name: string }) {
  return <p><Link to={`/models/${name}/health`}>Back to the model health</Link> · <Link to="/models">All models</Link></p>;
}

function SliceRows({ g }: { g: ModelGaps }) {
  if (g.slices.length === 0) return <p>No slice holds more error than its base rate explains.</p>;
  return (
    <table className="stack">
      <caption>Confirmed slices, most excess first</caption>
      <thead><tr><th scope="col">Slice</th><th scope="col">Examples</th><th scope="col">Excess log loss on half B</th><th scope="col">AUC</th><th scope="col">Calibration gap</th><th scope="col">Error share</th><th scope="col">Row share</th></tr></thead>
      <tbody>
        {g.slices.map((s) => (
          <tr key={`${s.feature}=${s.value}`}>
            <th scope="row" data-l="Slice">{s.label} = {s.value}{s.also?.length ? <span className="muted"> (the same examples as {s.also.join(' and ')})</span> : null}</th>
            <td data-l="Examples">{count(s.examples)}, {count(s.positives)} positive</td>
            <td data-l="Excess">{s.excess.toFixed(3)} ({s.low.toFixed(3)} to {s.high.toFixed(3)}) <SourceButton pin={s.pin} label="Source" /></td>
            <td data-l="AUC">{s.auc === undefined ? 'not measured' : s.auc.toFixed(3)}</td>
            <td data-l="Calibration gap">{s.calibrationGap >= 0 ? '+' : ''}{s.calibrationGap.toFixed(3)}</td>
            <td data-l="Error share">{share(s.errorShare)}</td>
            <td data-l="Row share">{share(s.rowShare)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function Impacts({ g }: { g: ModelGaps }) {
  if (g.features.length === 0) return <p>No feature drifted beyond noise, so no feature carries drift impact.</p>;
  return (
    <ol className="drift-list" aria-label="Features by drift impact">
      {g.features.map((f) => (
        <li key={f.feature} className="drift-row">
          <div className="drift-name"><strong>{f.label}</strong> <span>{share(f.impact)} of the drift impact</span></div>
          <div className="drift-track" aria-hidden="true"><span className="drift-bar drift-watch" style={{ width: share(f.impact) }} /></div>
          <p className="drift-numbers muted">PSI {f.psi.toFixed(3)} (noise gives up to {f.nullPsi.toFixed(3)}) × weight in the model {share(f.importance)} <SourceButton pin={f.pin} label="Source" /></p>
        </li>
      ))}
    </ol>
  );
}

function heldText(g: ModelGaps): string {
  const shown = g.slices.reduce((n, s) => n + 1 + (s.also?.length ?? 0), 0);
  const held = g.held ?? shown;
  const rows = held > shown ? ` The page shows the top ${shown}.` : '';
  return `${held} of the top 10 held on half B: the lower bound of their excess stays above 0.${rows}`;
}

function SlicesCard({ g }: { g: ModelGaps }) {
  return (
    <Card title="Slices">
      <p className="muted">CEAP split the {count(g.examples)} {g.source} examples ({count(g.positives)} positive) into two random halves. It ranked {count(g.checked)} slices by excess log loss on half A and checked the top 10 on half B, at the 99.5% level from {count(g.draws ?? 0)} draws. {heldText(g)} Excess log loss is the log loss in the slice minus that of a constant at the slice&apos;s own base rate; above 0 means the chances do worse there than knowing only the base rate. {count(g.tooSmall)} slices had fewer than 200 examples or 20 positives and were skipped. {g.note}</p>
      <SliceRows g={g} />
    </Card>
  );
}

function ImpactCard({ g }: { g: ModelGaps }) {
  const weights = g.modelVersion ? ` Each weight is that of version ${g.modelVersion}, the version the slices score.` : '';
  return (
    <Card title="Features by drift impact">
      <p className="muted">Drift impact is the feature&apos;s weight in the model times its PSI, for features above their noise limit, as a share of all such features.{weights}</p>
      <Impacts g={g} />
    </Card>
  );
}

function ReplayBanner({ g }: { g: ModelGaps }) {
  if (!g.replay) return null;
  const planted = g.replay.startsWith('planted') ? ', and the shift is planted' : '';
  return <Banner tone="info" icon="info">Data version {g.dataVersion}: {g.replay}. The labels are real; only the arrival of versions is replayed{planted}.</Banner>;
}

function GapsBody({ g }: { g: ModelGaps }) {
  const ran = g.state !== 'not_run';
  return (
    <>
      <ReplayBanner g={g} />
      {g.scored && <p className="scored-note">{g.scored}</p>}
      {!ran && g.reason && <Banner tone="info" icon="info">{g.reason}</Banner>}
      {ran && <SlicesCard g={g} />}
      {(ran || g.features.length > 0) && <ImpactCard g={g} />}
    </>
  );
}

export function GapsPage() {
  const { name = '' } = useParams();
  const gaps = useModelGaps(name);
  if (gaps.isPending) return <Skeleton label="Reading where the error comes from" />;
  if (gaps.isError) return <ErrorState error={gaps.error} onRetry={() => void gaps.refetch()} />;
  const g = gaps.data;
  return (
    <div className="page health-page">
      <PageHeader title={`Where the error comes from: ${g.name}`} subtitle="Slice error analysis">
        <p className="verdict">{g.verdict}</p>
      </PageHeader>
      <GapsBody g={g} />
      <p><Link to={`/models/${name}/remedy`}>What CEAP does about it: the remedy ladder</Link></p>
      <Back name={name} />
    </div>
  );
}

type Actions = ReturnType<typeof useRemedyActions>;

function costText(r: RemedyRung): string {
  const run = r.costUsd !== undefined ? `about USD ${r.costUsd.toFixed(2)} a run` : 'none beyond the monitor run';
  const cap = r.capUsd > 0 ? `; cap USD ${r.capUsd.toFixed(2)} a month, USD ${r.usedUsd.toFixed(2)} used` : '';
  return `Runs it: ${r.who}. Cost ${run}${cap}.`;
}

function canAccept(r: RemedyRung, mode: string): boolean {
  if (!r.applies || mode === 'off' || r.accepted) return false;
  return Boolean(r.proposal) || (r.rung >= 4 && r.trigger);
}

function RungBody({ r, actions, mode }: { r: RemedyRung; actions: Actions; mode: string }) {
  if (!r.applies) return <p className="muted">{r.gateText}</p>;
  return (
    <>
      <p><strong>Trigger ({r.trigger ? 'holds' : 'does not hold'}):</strong> {r.triggerText}.</p>
      {r.accepted && <p><Chip tone="success">Accepted</Chip> A person accepted this rung.{r.rung === 4 ? ' The data owner changes how the feature is built; CEAP learns again at the next weekly relearn, and What ran shows it.' : ''}</p>}
      <p><strong>Gate:</strong> {r.gateText}</p>
      <p className="muted">{costText(r)}</p>
      {canAccept(r, mode) && <Button variant="tonal" disabled={actions.run.isPending} onClick={() => actions.run.mutate(r.rung)}>{r.rung >= 4 ? 'Accept the proposal' : `Run rung ${r.rung}`}</Button>}
    </>
  );
}

function RungRow({ r, current, actions, mode }: { r: RemedyRung; current?: number; actions: Actions; mode: string }) {
  const here = current === r.rung;
  const cls = ['rung-row', r.applies ? '' : 'rung-off', here ? 'rung-current' : ''].filter(Boolean).join(' ');
  return (
    <li className={cls} aria-current={here ? 'step' : undefined}>
      <div className="rung-head">
        <span className="step-number" aria-hidden="true">{r.rung}</span>
        <h3 className="step-name">{r.name}</h3>
        {here && <Chip tone="warning">Picked now</Chip>}
        {r.applies && <Chip tone={GATE_TONES[r.gate]}>{GATE_WORDS[r.gate]}</Chip>}
      </div>
      <RungBody r={r} actions={actions} mode={mode} />
    </li>
  );
}

function ModeSwitch({ v, actions }: { v: ModelRemedy; actions: Actions }) {
  return (
    <div>
      <div className="segmented" role="group" aria-label="Remedy mode">
        <span className="segmented-label muted">Mode</span>
        {MODES.map((m) => <button key={m.id} type="button" aria-pressed={v.mode === m.id} className="segmented-item" disabled={actions.mode.isPending} onClick={() => actions.mode.mutate(m.id)}>{m.label}</button>)}
      </div>
      <p className="muted">{MODES.find((m) => m.id === v.mode)?.text}{v.path === 'brain' && v.champion === undefined && v.mode !== 'off' ? ' With no champion yet, nothing waits for your Accept: the weekly relearn makes a version that passes the champion bar the champion.' : ''}</p>
    </div>
  );
}

function eventSubject(e: ModelRemedy['history'][number]): string {
  if (e.action === 'rolled_back') return 'roll back';
  if (e.action === 'mode') return 'mode';
  return `rung ${e.rung}`;
}

function History({ v }: { v: ModelRemedy }) {
  if (v.history.length === 0) return <p>No rung has run yet.</p>;
  return <ol className="series-list">{v.history.map((e) => <li key={`${e.at}-${e.rung}-${e.action}`}><Chip tone="neutral">{ACTION_WORDS[e.action] ?? e.action}</Chip> {dateTime(e.at)}, {eventSubject(e)}: {e.text}</li>)}</ol>;
}

function Failure({ actions }: { actions: Actions }) {
  const failed = actions.run.error ?? actions.rollBack.error ?? actions.mode.error;
  return failed ? <Banner tone="error" icon="info">{failed.message}</Banner> : null;
}

export function RemediesPage() {
  const { name = '' } = useParams();
  const remedy = useModelRemedy(name);
  const actions = useRemedyActions(name);
  if (remedy.isPending) return <Skeleton label="Reading the remedy ladder" />;
  if (remedy.isError) return <ErrorState error={remedy.error} onRetry={() => void remedy.refetch()} />;
  const v = remedy.data;
  return (
    <div className="page health-page">
      <PageHeader title={`Remedies: ${v.name}`} subtitle="The remedy ladder repairs a model in a fixed order, cheapest first.">
        <p className="verdict"><strong>Next:</strong> {v.next}</p>
      </PageHeader>
      <Failure actions={actions} />
      <Card title="Mode"><ModeSwitch v={v} actions={actions} /></Card>
      <Card title="The ladder">
        <p className="muted">{v.verdict} CEAP picks the lowest rung whose trigger holds and that applies on this path. Each rung has its own gate, judged on records the repair did not see. Rung 3&apos;s gate: the new version must pass the champion bar against the rule and beat the champion&apos;s AUC, with the whole 95% interval of the gain above 0.</p>
        <ol className="rung-list">{v.rungs.map((r) => <RungRow key={r.rung} r={r} current={v.rung} actions={actions} mode={v.mode} />)}</ol>
      </Card>
      <Card title="Roll back">
        <p>{v.rollBack}</p>
        {v.judged && <p className="muted">Automatic roll back: {v.judged}</p>}
        {v.canRollBack && <Button variant="outlined" disabled={actions.rollBack.isPending} onClick={() => actions.rollBack.mutate()}>Roll back</Button>}
      </Card>
      <Card title="What ran"><History v={v} /></Card>
      <p><Link to={`/models/${name}/gaps`}>Where the error comes from</Link></p>
      <Back name={name} />
    </div>
  );
}
