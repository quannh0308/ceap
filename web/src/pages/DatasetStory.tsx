import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { lazy, Suspense, type ReactNode } from 'react';
import { useNavigate } from 'react-router-dom';
import { useApi } from '../api/context';
import { readData } from '../api/result';
import type { components } from '../api/schema';
import { saveDraft } from '../lib/draft';
import { count, percent } from '../lib/format';
import { Button } from '../ui/Button';
import { Chip } from '../ui/Chip';
import { useSnackbar } from '../ui/Snackbar';
import { Card, Fold, Skeleton } from '../ui/Surfaces';
import { APPROVERS_ONLY, useCanReview } from './DatasetChecks';
import { ValueTiersCard } from './ValueTiers';

export type Insights = components['schemas']['DatasetInsights'];
export type Finding = components['schemas']['Finding'];

const SOURCES: Record<string, string> = { built_in: 'Built-in', proposed: 'Proposed', learned: 'Learned' };
const FOUND_BY: Record<string, string> = { built_in: 'found by a built-in check', proposed: 'found by a proposed check', learned: 'found by the learned scan' };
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

export function describeReversed(f: Finding): string | undefined {
  return f.reversed ? `${count(f.reversed)} reversals left out` : undefined;
}

export function describeShare(share: number): string {
  if (share > 0 && share < 0.001) return 'Under 0.1% of all rows';
  return `${percent(share)} of all rows`;
}

function MoreAbout({ title, children }: { title: string; children: ReactNode }) {
  return <details className="story-more"><summary>{title}</summary>{children}</details>;
}

function StoryNeeds({ needs }: { needs: string[] }) {
  if (needs.length === 0) return <p className="muted">No checks have found a problem yet.</p>;
  return <MoreAbout title={`What it needs (${needs.length})`}><ul className="story-needs">{needs.map((n) => <li key={n}>{n}</li>)}</ul></MoreAbout>;
}

export function AboutThisData({ story }: { story: Insights['story'] }) {
  const [lead, ...rest] = story.about;
  return (
    <Card title="About this data">
      <div className="story">
        {lead && <p className="story-lead">{lead}</p>}
        {rest.length > 0 && <MoreAbout title="More about this data">{rest.map((line) => <p key={line} className="story-lead">{line}</p>)}</MoreAbout>}
        {story.goodFor.length > 0 && (
          <div>
            <p><strong>Good for:</strong></p>
            <ul className="story-needs" aria-label="Good for">{story.goodFor.map((g) => <li key={g}>{g}</li>)}</ul>
          </div>
        )}
        <StoryNeeds needs={story.needs} />
      </div>
    </Card>
  );
}

export function FixButton({ datasetId, finding }: { datasetId: string; finding: Finding }) {
  const navigate = useNavigate();
  const fit = finding.fit;
  if (!fit || (!fit.template && !fit.goal)) return null;
  const open = () => {
    saveDraft(fit.template ? { step: 1, datasetId, template: fit.template } : { step: 1, datasetId, goal: fit.goal ?? '' });
    navigate('/programs/new');
  };
  return <Button variant="outlined" icon="add" onClick={open}>Fix it with a program</Button>;
}

export function FitChips({ finding }: { finding: Finding }) {
  return (
    <div className="chip-row">
      <Chip>{SOURCES[finding.source] ?? finding.source}</Chip>
      {finding.fit && <Chip tone={FIT_TONES[finding.fit.kind] ?? 'primary'}>{finding.fit.label}</Chip>}
      {finding.reversed ? <Chip>{describeReversed(finding)}</Chip> : null}
    </div>
  );
}

const NORMAL_FITS = new Set(['explain', 'expected']);

function HealthRow({ datasetId, finding }: { datasetId: string; finding: Finding }) {
  const trend = describeTrend(finding);
  const note = NORMAL_FITS.has(finding.fit?.kind ?? '') ? finding.fit?.reason : undefined;
  return (
    <li className="health-row">
      <p className="health-sentence">{finding.sentence ?? finding.explain}</p>
      <p className="muted">{[describeShare(finding.share), trend, FOUND_BY[finding.source], describeReversed(finding)].filter(Boolean).join(', ')}</p>
      {note && <p className="muted">{note}</p>}
      <MarkExpectedButton datasetId={datasetId} finding={finding} />
    </li>
  );
}

function useMarkExpected(datasetId: string) {
  const api = useApi();
  const queries = useQueryClient();
  const snack = useSnackbar();
  return useMutation({
    mutationFn: async (checkId: string) => readData(await api.POST('/datasets/{id}/findings/{checkId}/expected', { params: { path: { id: datasetId, checkId } } })),
    onSuccess: () => {
      snack('Marked as normal. It shows as normal from now on.');
      void queries.invalidateQueries({ queryKey: ['insights', datasetId] });
      void queries.invalidateQueries({ queryKey: ['checks', datasetId] });
    },
    onError: (e) => snack(`Not marked: ${e.message}`),
  });
}

function MarkExpectedButton({ datasetId, finding }: { datasetId: string; finding: Finding }) {
  const mark = useMarkExpected(datasetId);
  const canReview = useCanReview();
  if (finding.fit?.kind !== 'explain') return null;
  return (
    <div>
      <Button variant="text" icon="check" disabled={!canReview || mark.isPending} onClick={() => mark.mutate(finding.checkId)}>This is normal</Button>
      {!canReview && <p className="muted">{APPROVERS_ONLY}</p>}
    </div>
  );
}

export const TOP_FINDINGS = 3;

const HealthChart = lazy(() => import('./HealthChart'));

function describeFindings(found: number, run: number): string {
  if (found === 0) return `All ${run} checks pass.`;
  const top = found > TOP_FINDINGS ? ` The ${TOP_FINDINGS} with the most rows; Quality lists all ${found}.` : '';
  return `${found} of ${run} checks found rows to look at, most rows first.${top}`;
}

function capitalize(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1);
}

export function listHealthFindings(findings: Finding[]): Finding[] {
  return findings.filter((f) => f.fit?.kind !== 'expected');
}

export function DataHealth({ insights }: { insights: Insights }) {
  const findings = listHealthFindings(insights.findings);
  const skipped = insights.skipped?.length ? insights.skipped.map((s) => s.reason) : insights.checksSkipped ? [insights.checksSkipped] : [];
  if (skipped.length > 0) {
    return (
      <Card title="Data health">
        <ul className="plain-list" aria-label="Steps that did not run">{skipped.map((r) => <li key={r} className="muted">{`${capitalize(r)}.`}</li>)}</ul>
        <p className="muted">Nothing here says this version is healthy.</p>
      </Card>
    );
  }
  if (insights.checksRun === 0) return <Card title="Data health"><p className="muted">The checks have not run on this version yet.</p></Card>;
  return (
    <Card title="Data health">
      <p className="muted">{describeFindings(findings.length, insights.checksRun)}</p>
      <ul className="plain-list health-list" aria-label="Top issues">{findings.slice(0, TOP_FINDINGS).map((f) => <HealthRow key={f.checkId} datasetId={insights.id} finding={f} />)}</ul>
      {findings.length > 0 && <Fold title="Rows per issue, as a chart"><Suspense fallback={<Skeleton label="Loading chart" />}><HealthChart findings={findings} /></Suspense></Fold>}
    </Card>
  );
}

export function DatasetStory({ id, enabled }: { id: string; enabled: boolean }) {
  const insights = useInsights(id, enabled);
  if (!insights.data) return null;
  if (insights.data.story.about.length === 0 && insights.data.checksRun === 0 && !insights.data.checksSkipped && !insights.data.skipped?.length) return null;
  return (
    <>
      <AboutThisData story={insights.data.story} />
      <DataHealth insights={insights.data} />
      {insights.data.valueTiers && <ValueTiersCard tiers={insights.data.valueTiers} />}
    </>
  );
}
