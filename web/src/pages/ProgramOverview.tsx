import { PinToReport } from './work/PinToReport';
import { SourceButton } from './work/SourcePanel';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { isReplay, latestRealRun, realRunWindow, today, useDataset, useReadout, useRun, type ProgramSpec, type Readout, type RunSummary } from '../api/queries';
import { describeAction } from '../lib/goal';
import { count, day, percent } from '../lib/format';
import { goalTitle, actedHeading, buildActedSegments, deliverySentence, valueSentence, buildEligibleSegments, eligibleHeading, describeFunnel, resultSentence, waitingSentence } from '../lib/sentences';
import { label, readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Funnel, ResultBars } from '../ui/Charts';
import { Chip } from '../ui/Chip';
import { Icon } from '../ui/Icon';
import { Banner, Card, ErrorState, Skeleton } from '../ui/Surfaces';
import { RelativeTime } from '../ui/Text';

export type WindowChoice = 'real' | '7' | '28' | '90';

const CHOICES: [WindowChoice, string][] = [['real', 'All real runs'], ['7', 'Last 7 days'], ['28', 'Last 28 days'], ['90', 'Last 90 days']];

export function computeWindow(choice: WindowChoice, runs: RunSummary[], now: string): { from: string; to: string } | null {
  if (choice === 'real') return realRunWindow(runs, now);
  const from = new Date(Date.parse(`${now}T00:00:00Z`) - Number(choice) * 24 * 3600 * 1000).toISOString().slice(0, 10);
  return { from, to: now };
}

function KindChips({ readout }: { readout: Readout }) {
  if (readout.kinds.length === 0) return null;
  return (
    <ul className="chip-row" aria-label="What CEAP did">
      {readout.kinds.map((k) => <li key={k.kind}><Chip tone="primary">{label(k.kind)}: {count(k.executed)} done, {percent(k.successRate)} worked</Chip></li>)}
    </ul>
  );
}

const LIVE_WORDS: Record<string, string> = {
  running: 'is still on trial',
  promoted: 'beat the current method and is now the default',
  retired: 'did not beat the current method and was stopped',
};

function liveSentence(live: NonNullable<Readout['live']>): string {
  return `The new method ${live.challenger} ${LIVE_WORDS[live.decision]}: ${live.reason}.`;
}

function ValueLine({ readout }: { readout: Readout }) {
  return readout.value ? <p className="result-sentence">{valueSentence(readout.value)}</p> : null;
}

function DeliveryLine({ readout }: { readout: Readout }) {
  return readout.delivery ? <p className="muted">{deliverySentence(readout.delivery)}</p> : null;
}

function ReadoutSources({ readout }: { readout: Readout }) {
  const pins = readout.pins;
  if (!pins) return null;
  return (
    <p className="question-source">
      <SourceButton pin={pins.uplift} label="Source of the difference from the control group" /> <SourceButton pin={pins.treated} label="Source of the treated count" /> <SourceButton pin={pins.holdout} label="Source of the control count" />
      {pins.uplift && <PinToReport block={{ kind: 'number', pin: pins.uplift, label: readout.replayed ? 'uplift against the control group, on simulated answers' : 'uplift against the control group' }} />}
    </p>
  );
}

function ResultView({ readout }: { readout: Readout }) {
  const sentence = resultSentence(readout);
  const { treated, holdout, challenger } = readout.arms;
  const trial = challenger ? { label: 'New method on trial', ...challenger } : undefined;
  const waiting = <Banner tone="info" icon="schedule"><p>{waitingSentence(readout)}</p></Banner>;
  if (!sentence) return <>{readout.value ? <ValueLine readout={readout} /> : waiting}<DeliveryLine readout={readout} /></>;
  return (
    <>
      <ValueLine readout={readout} />
      <p className="result-sentence">{sentence}</p>
      <DeliveryLine readout={readout} />
      <ResultBars treated={{ label: challenger ? 'Current method' : 'Acted on', ...treated }} trial={trial} control={{ label: 'Control group', ...holdout }} ci={readout.uplift ? [readout.uplift.ci95[0], readout.uplift.ci95[1]] : undefined} />
      {readout.live && <p className="muted">{liveSentence(readout.live)}</p>}
      <ReadoutSources readout={readout} />
      <KindChips readout={readout} />
    </>
  );
}

function Results({ id, runs }: { id: string; runs: RunSummary[] }) {
  const [choice, setChoice] = useState<WindowChoice>('real');
  const window = computeWindow(choice, runs, today());
  const readout = useReadout(id, window);
  if (!window) return <Card title="Results"><p>No real run yet. The result shows after the first real run and its wait time.</p></Card>;
  const picker = (
    <label className="field">Window
      <select value={choice} onChange={(e) => setChoice(e.target.value as WindowChoice)}>
        {CHOICES.map(([value, text]) => <option key={value} value={value}>{text}</option>)}
      </select>
    </label>
  );
  return (
    <Card title="Results" actions={picker}>
      <p className="muted">Runs from {day(window.from)} to {day(window.to)}.</p>
      {readout.isPending && <Skeleton label="Results are being calculated" />}
      {readout.isError && <ErrorState error={readout.error} onRetry={() => void readout.refetch()} />}
      {readout.data && <ResultView readout={readout.data} />}
    </Card>
  );
}

function LatestRun({ runId }: { runId: string }) {
  const run = useRun(runId);
  if (!run.data?.preview) return <Skeleton lines={2} />;
  const { preview, counts } = run.data;
  return (
    <Card title={<>Latest real run, <RelativeTime iso={run.data.startedAt} /></>} label="Latest real run">
      <p>{describeFunnel(preview)}</p>
      <Funnel label="Records CEAP could act on" heading={eligibleHeading(preview)} segments={buildEligibleSegments(preview)} />
      {counts && <Funnel label="What happened to them" heading={actedHeading(preview)} segments={buildActedSegments(preview, counts)} />}
      <LinkButton to={`/runs/${runId}`} variant="text" icon="chevron">Open the run</LinkButton>
    </Card>
  );
}

export function SetupChecklist({ id, datasetId, runs }: { id: string; datasetId: string; runs: RunSummary[] }) {
  const dataset = useDataset(datasetId);
  const steps: [string, boolean, string][] = [
    ['Confirm what the columns mean', dataset.data?.schema.status === 'CONFIRMED', `/data/${datasetId}?tab=columns`],
    ['Try a practice run', runs.some((r) => r.mode === 'dry_run' && r.status === 'succeeded'), `/programs/${id}?tab=runs`],
    ['Connect the actions', false, `/programs/${id}?tab=setup`],
    ['Start the first real run', false, `/programs/${id}?tab=runs`],
  ];
  return (
    <Card title="Before the first real run">
      <ol className="plain-list">
        {steps.map(([text, done, to]) => <li key={text}>{done ? <><Icon name="check" size={16} /> {text}, done</> : <Link to={to}>{text}</Link>}</li>)}
      </ol>
    </Card>
  );
}

function describeDoing(actions: string, channels: string[], replay: boolean): string {
  const by = channels.length > 0 ? ` by ${channels.map((c) => label(c).toLowerCase()).join(' or ')}` : '';
  if (!replay) return `For each gap it finds, CEAP will ${actions}${by}.`;
  return `For each gap it finds, CEAP would ${actions}${by}. The data has no contact column, so its runs send nothing: they replay the answers the data already holds.`;
}

export function describeProgram(spec: ProgramSpec, datasetId: string, replay = false): string[] {
  const channels = [...new Set((spec.actions ?? []).map((a) => a.channel).filter((c): c is string => Boolean(c)))];
  const actions = (spec.actions ?? []).map(describeAction).join(', else ');
  const lines = [`${goalTitle(spec)}.`, `It reads ${readableName(datasetId)}.`];
  if (actions) lines.push(describeDoing(actions, channels, replay));
  if (spec.holdout) lines.push(`It keeps ${percent(spec.holdout)} as the control group.`);
  if (spec.rank?.model) lines.push(`The model ${readableName(spec.rank.model)} picks which records come first.`);
  return lines;
}

function WhatItDoes({ spec, datasetId, replay }: { spec: ProgramSpec; datasetId: string; replay: boolean }) {
  const [goal, ...rest] = describeProgram(spec, datasetId, replay);
  return (
    <Card title="What this program does">
      <p className="result-sentence">{goal}</p>
      <p className="muted">{rest.join(' ')}</p>
    </Card>
  );
}

export function ProgramOverview({ id, datasetId, runs, spec }: { id: string; datasetId: string; runs: RunSummary[]; spec: ProgramSpec }) {
  const latest = latestRealRun(runs);
  return (
    <>
      <WhatItDoes spec={spec} datasetId={datasetId} replay={runs.some(isReplay)} />
      {!latest && <SetupChecklist id={id} datasetId={datasetId} runs={runs} />}
      <Results id={id} runs={runs} />
      {latest && <LatestRun runId={latest.runId} />}
    </>
  );
}
