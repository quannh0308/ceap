import { useState } from 'react';
import { Link } from 'react-router-dom';
import { programStatus, ranForReal, readSpec, realRunWindow, sortRuns, today, useProgram, useProgramIds, useProgramRuns, useReadout, useRuns, useDatasets, type RunSummary } from '../api/queries';
import { count } from '../lib/format';
import { useUnit } from '../lib/unit';
import { resultSentence } from '../lib/sentences';
import { useProgramTitle } from './programTitle';
import { readableName } from '../lib/words';
import { LinkButton } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Icon } from '../ui/Icon';
import { Card, ErrorState, PageHeader, Skeleton } from '../ui/Surfaces';
import { Attention } from './Attention';
import { NotRunCard } from './NotRunCard';
import { LeaderHome, readView, saveView, useStepItems, ViewAs, type View } from './work/HomeViews';
import { isTestWork } from '../lib/testWork';

const WEEK_MS = 7 * 24 * 3600 * 1000;

export function greet(hour: number): string {
  if (hour < 12) return 'Good morning';
  return hour < 18 ? 'Good afternoon' : 'Good evening';
}

export function hoursToNextUpdate(now: Date, hourUtc = 2): number {
  const next = new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate(), hourUtc));
  if (next.getTime() <= now.getTime()) next.setUTCDate(next.getUTCDate() + 1);
  return Math.ceil((next.getTime() - now.getTime()) / 3600_000);
}

const STATUS_CHIPS = {
  live: <Chip tone="primary">Live</Chip>,
  replay: <Chip>Practice, no contact column</Chip>,
  practice: <Chip tone="warning">Practice runs only</Chip>,
};

function recentRealRuns(runs: RunSummary[], now: number): string[] {
  return runs.filter((r) => ranForReal(r) && now - Date.parse(r.startedAt) < WEEK_MS).map((r) => r.runId);
}

function FixedThisWeek({ runIds }: { runIds: string[] }) {
  const runs = useRuns(runIds);
  if (runs.some((r) => r.isPending)) return <Skeleton lines={1} label="Counting this week" />;
  const done = runs.reduce((n, r) => n + (r.data?.counts?.executed ?? 0), 0);
  return <p><strong>{count(done)}</strong> records acted on in the last 7 days</p>;
}

function LatestResult({ id, runs }: { id: string; runs: RunSummary[] }) {
  const readout = useReadout(id, realRunWindow(runs, today()));
  if (!readout.data) return null;
  const sentence = resultSentence(readout.data);
  return <p className="muted">{sentence ?? 'Waiting for outcomes before the first result.'}</p>;
}

/** ShownProgramCard is a program's card unless the one test predicate folds the program away from Home. */
function ShownProgramCard({ id }: { id: string }) {
  const program = useProgram(id);
  const title = useProgramTitle(id, readSpec(program.data?.specYaml));
  return isTestWork(id, title) ? null : <ProgramCard id={id} />;
}

function ProgramCard({ id }: { id: string }) {
  const program = useProgram(id);
  const runs = useProgramRuns(id);
  const title = useProgramTitle(id, readSpec(program.data?.specYaml));
  if (program.isPending || runs.isPending) return <li><Card><Skeleton /></Card></li>;
  if (program.isError) return <li><Card><ErrorState error={program.error} /></Card></li>;
  const items = sortRuns(runs.data?.items ?? []);
  const status = programStatus(items);
  if (status === 'new') return <NotRunCard id={id} title={title} elevated />;
  return (
    <li>
      <Link to={`/programs/${id}`} className="card-link">
        <Card variant="elevated">
          <h3>{title}</h3>
          <p className="muted">{readableName(id)}</p>
          <div className="chip-row">{STATUS_CHIPS[status]}</div>
          <FixedThisWeek runIds={recentRealRuns(items, Date.now())} />
          <LatestResult id={id} runs={items} />
        </Card>
      </Link>
    </li>
  );
}

function FirstTime({ hasData }: { hasData: boolean }) {
  return (
    <Card variant="filled" title={hasData ? 'Your first program' : 'Start here'}>
      <ol className="plain-list">
        {!hasData && <li>Add your data: upload a CSV or Parquet file.</li>}
        <li>Describe a goal in one sentence, for example &ldquo;every product should have a description&rdquo;.</li>
        <li>Try a practice run. It shows what CEAP would do and changes nothing.</li>
      </ol>
      <LinkButton to="/programs/new" icon="add">Set up your first program</LinkButton>
    </Card>
  );
}

function ScientistHome() {
  const unit = useUnit();
  const { loading, ids } = useProgramIds(unit);
  const steps = useStepItems(unit);
  const datasets = useDatasets(unit);
  const now = new Date();
  if (loading || datasets.isPending) return <Skeleton />;
  return (
    <>
      <Attention programIds={ids} more={steps} />
      {ids.length === 0 && <FirstTime hasData={(datasets.data?.items.length ?? 0) > 0} />}
      {ids.length > 0 && (
        <>
          <section aria-labelledby="your-programs">
            <div className="section-header">
              <h2 id="your-programs">Your programs</h2>
              <LinkButton to="/programs/new" icon="add">New program</LinkButton>
            </div>
            <ul className="card-grid">{ids.filter((id) => !isTestWork(id)).map((id) => <ShownProgramCard key={id} id={id} />)}</ul>
          </section>
          <p className="muted"><Icon name="schedule" size={18} /> Results update every day at 02:00 UTC, next in {hoursToNextUpdate(now)} h.</p>
        </>
      )}
    </>
  );
}

export function HomePage() {
  const [view, setView] = useState<View>(readView);
  const choose = (v: View) => {
    saveView(v);
    setView(v);
  };
  return (
    <div className="page">
      <PageHeader title={greet(new Date().getHours())} subtitle="Understand your data, act on what is wrong, and prove it worked against a control group."
        actions={<ViewAs view={view} onChange={choose} />} />
      {view === 'leader' ? <LeaderHome /> : <ScientistHome />}
    </div>
  );
}
