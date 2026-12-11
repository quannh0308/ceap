import { useQuery } from '@tanstack/react-query';
import { lazy, Suspense } from 'react';
import { useNavigate } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { saveDraft } from '../lib/draft';
import { count, percent } from '../lib/format';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { Card, Skeleton } from '../ui/Surfaces';

export type Insights = components['schemas']['DatasetInsights'];
export type Finding = components['schemas']['Finding'];

const SOURCES: Record<string, string> = { built_in: 'Built-in', proposed: 'Proposed', learned: 'Learned' };
const FIT_TONES: Record<string, 'primary' | 'neutral' | 'warning'> = { expected: 'neutral', explain: 'neutral', fix: 'warning', hold: 'warning' };

export function useInsights(id: string, enabled: boolean) {
  const api = useApi();
  return useQuery({ queryKey: ['insights', id], queryFn: async () => readData(await api.GET('/datasets/{id}/insights', { params: { path: { id } } })), enabled });
}

export function describeTrend(f: Finding): string {
  if (f.previous == null) return '';
  if (f.failing > f.previous) return `up from ${count(f.previous)}`;
  if (f.failing < f.previous) return `down from ${count(f.previous)}`;
  return 'same as before';
}

export function describeShare(share: number): string {
  if (share > 0 && share < 0.001) return 'Under 0.1% of all rows';
  return `${percent(share)} of all rows`;
}

export function AboutThisData({ story }: { story: Insights['story'] }) {
  return (
    <Card title="About this data">
      <div className="story">
        {story.about.map((line) => <p key={line} className="story-lead">{line}</p>)}
        {story.goodFor.length > 0 && <p><strong>Good for:</strong> {story.goodFor.join('; ')}.</p>}
        {story.needs.length > 0 && (
          <div>
            <p><strong>What it needs:</strong></p>
            <ul className="story-needs">{story.needs.map((n) => <li key={n}>{n}</li>)}</ul>
          </div>
        )}
        {story.needs.length === 0 && <p className="muted">No checks have found a problem yet.</p>}
      </div>
    </Card>
  );
}

function FixButton({ datasetId, finding }: { datasetId: string; finding: Finding }) {
  const navigate = useNavigate();
  const fit = finding.fit;
  if (!fit || (!fit.template && !fit.goal)) return null;
  const open = () => {
    saveDraft(fit.template ? { step: 1, datasetId, template: fit.template } : { step: 1, datasetId, goal: fit.goal ?? '' });
    navigate('/programs/new');
  };
  return <Button variant="outlined" icon="add" onClick={open}>Fix it with a program</Button>;
}

function HealthRow({ datasetId, finding }: { datasetId: string; finding: Finding }) {
  const trend = describeTrend(finding);
  return (
    <li className="health-row">
      <p className="health-sentence">{finding.sentence ?? finding.explain}</p>
      <p className="muted">{describeShare(finding.share)}{trend && `, ${trend}`}</p>
      <div className="chip-row">
        <Chip>{SOURCES[finding.source] ?? finding.source}</Chip>
        {finding.fit && <Chip tone={FIT_TONES[finding.fit.kind] ?? 'primary'}>{finding.fit.label}</Chip>}
      </div>
      {finding.fit && <p className="muted">{finding.fit.reason}</p>}
      <FixButton datasetId={datasetId} finding={finding} />
    </li>
  );
}

const HealthChart = lazy(() => import('./HealthChart'));

export function DataHealth({ insights }: { insights: Insights }) {
  const { findings } = insights;
  if (insights.checksRun === 0) return <Card title="Data health"><p className="muted">The checks have not run on this version yet.</p></Card>;
  return (
    <Card title="Data health">
      <p className="muted">{findings.length === 0 ? `All ${insights.checksRun} checks pass.` : `${findings.length} of ${insights.checksRun} checks found rows to look at, most rows first.`}</p>
      {findings.length > 0 && <Suspense fallback={<Skeleton label="Loading chart" />}><HealthChart findings={findings} /></Suspense>}
      <ul className="plain-list health-list" aria-label="Findings">{findings.map((f) => <HealthRow key={f.checkId} datasetId={insights.id} finding={f} />)}</ul>
    </Card>
  );
}

export function DatasetStory({ id, enabled }: { id: string; enabled: boolean }) {
  const insights = useInsights(id, enabled);
  if (!insights.data) return null;
  if (insights.data.story.about.length === 0 && insights.data.checksRun === 0) return null;
  return (
    <>
      <AboutThisData story={insights.data.story} />
      <DataHealth insights={insights.data} />
    </>
  );
}
