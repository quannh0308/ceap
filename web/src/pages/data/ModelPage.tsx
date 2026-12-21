import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { dateTime, percent } from '../../lib/format';
import { Button } from '../../ui/Button';
import { Chip, type Tone } from '../../ui/Chip';
import { Card, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { ViewToggle, readView } from '../work/Flows';
import { useUnderstood } from './homeQueries';
import { NotReady } from './NotReady';
import { PeakReplayCard } from './PeakReplay';
import { plainWords } from '../../lib/plainWords';

type ModelPageData = components['schemas']['ModelPage'];
type ModelRun = components['schemas']['ModelRun'];
type Hypothesis = components['schemas']['Hypothesis'];
type Finder = components['schemas']['FinderName'];

export const FINDERS: Finder[] = ['forecast', 'segments', 'anomalies', 'changes', 'ideas'];
const FINDER_TITLES: Record<Finder, string> = { forecast: 'Forecast', segments: 'Groups', anomalies: 'Unusual days', changes: 'What changed', ideas: 'Ideas tested' };
const STATE_WORDS: Record<ModelRun['state'], { label: string; tone: Tone }> = {
  starting: { label: 'Starting', tone: 'primary' },
  running: { label: 'Running', tone: 'primary' },
  succeeded: { label: 'Ran', tone: 'success' },
  failed: { label: 'Failed', tone: 'error' },
  skipped: { label: 'Skipped', tone: 'neutral' },
};
const VERDICT_WORDS: Record<Hypothesis['verdict'], { label: string; tone: Tone }> = {
  held: { label: 'Held', tone: 'success' },
  did_not_hold: { label: 'Did not hold', tone: 'warning' },
  cannot_check: { label: 'Could not check', tone: 'neutral' },
  repeat: { label: 'Repeat', tone: 'neutral' },
};

function isFinder(v: string): v is Finder {
  return (FINDERS as string[]).includes(v);
}

export function useModelPage(id: string, finder: Finder) {
  const api = useApi();
  return useQuery({
    queryKey: ['model-page', id, finder],
    queryFn: async () => readData(await api.GET('/families/{id}/models/{finder}', { params: { path: { id, finder } } })),
  });
}

function useHypotheses(id: string, enabled: boolean) {
  const api = useApi();
  return useQuery({
    queryKey: ['hypotheses', id],
    queryFn: async () => readData(await api.GET('/families/{id}/hypotheses', { params: { path: { id } } })),
    enabled,
  });
}

/** describeResult is the page's verdict chip: shown, nothing found, not shown because its check failed, or no result. */
export function describeResult(page: ModelPageData): { tone: Tone; label: string } {
  const failed = page.judge?.passed === false;
  if (!page.hidden && (page.found ?? []).length === 0) return { tone: 'neutral', label: 'Nothing found' };
  if (!page.hidden) return { tone: 'success', label: 'Shown' };
  return failed ? { tone: 'warning', label: 'Not shown' } : { tone: 'neutral', label: 'No result' };
}

function Found({ page }: { page: ModelPageData }) {
  const r = describeResult(page);
  const lines = page.found ?? [];
  return (
    <Card title={<>What it found <Chip tone={r.tone}>{r.label}</Chip></>} label="What it found">
      {page.hidden && <p className={r.tone === 'warning' ? 'warning-text' : 'muted'} role="status">{page.hidden}</p>}
      {lines.length > 0 && <ul className="plain-list model-found">{lines.map((l) => <li key={l.text}>{plainWords(l.text)}</li>)}</ul>}
      {!page.hidden && lines.length === 0 && <p className="muted">The model ran on version {page.version} and found nothing worth showing.</p>}
    </Card>
  );
}

function LabelShare({ share }: { share?: ModelPageData['labelShare'] }) {
  return share ? <p>Label share: {percent(share.flagged)} among the flagged, against {percent(share.overall)} overall.</p> : null;
}

function Check({ page, engineer }: { page: ModelPageData; engineer: boolean }) {
  const query = engineer ? page.sql : undefined;
  if (!page.check && !page.labelShare && !query) return null;
  return (
    <Card title="How CEAP knows" label="How CEAP knows">
      {page.check && <p>{page.check}</p>}
      <LabelShare share={page.labelShare} />
      <p className="muted">Every number above comes from the stored model output of version {page.version}, never from model text.</p>
      {query && (
        <Fold title="The query that read it">
          <pre className="sql">{query}</pre>
        </Fold>
      )}
    </Card>
  );
}

function Ideas({ id }: { id: string }) {
  const q = useHypotheses(id, true);
  const items = q.data?.items ?? [];
  if (q.isPending) return <Skeleton label="Loading the ideas" />;
  if (items.length === 0) return null;
  return (
    <Card title="Every idea and its verdict" label="Every idea and its verdict">
      <p className="muted">The analyst proposes ideas; code checks each one on the data. Only a held, new idea can reach the Summary.</p>
      <ul className="plain-list ideas">
        {items.map((h) => (
          <li key={h.id}>
            <Chip tone={VERDICT_WORDS[h.verdict].tone}>{VERDICT_WORDS[h.verdict].label}</Chip> <span>{plainWords(h.text || h.claim)}</span>
            {h.reason && <span className="muted"> {plainWords(h.reason)}</span>}
          </li>
        ))}
      </ul>
    </Card>
  );
}

function useStartRun(id: string, finder: Finder) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (version: number) => readData(await api.POST('/families/{id}/models/{finder}/runs', { params: { path: { id, finder } }, body: { version } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['model-page', id, finder] }),
  });
}

function OlderRun({ id, finder, older }: { id: string; finder: Finder; older: number[] }) {
  const [version, setVersion] = useState(older[0]);
  const start = useStartRun(id, finder);
  if (older.length === 0) return <p className="muted">There is no older version to run.</p>;
  return (
    <div className="older-run">
      <label>
        Version{' '}
        <select value={version} onChange={(e) => setVersion(Number(e.target.value))} aria-label="Older version">
          {older.map((v) => <option key={v} value={v}>{v}</option>)}
        </select>
      </label>{' '}
      <Button variant="tonal" disabled={start.isPending} onClick={() => start.mutate(version)}>Run for an older version</Button>
      {start.data && <p role="status">{start.data.reason ?? `Version ${start.data.version} is starting.`}</p>}
      {start.isError && <p role="alert">The run did not start: {String(start.error)}</p>}
    </div>
  );
}

function Runs({ id, finder, page }: { id: string; finder: Finder; page: ModelPageData }) {
  return (
    <Card title="Runs" label="Runs">
      {page.runs.length === 0 ? <p className="muted">No run yet. The models run on their own after each load.</p> : (
        <table className="model-runs">
          <thead><tr><th scope="col">Version</th><th scope="col">Run</th><th scope="col">When</th><th scope="col">Check</th></tr></thead>
          <tbody>
            {page.runs.slice(0, 12).map((r) => (
              <tr key={`${r.version}-${r.runId ?? ''}-${r.endedAt ?? ''}`}>
                <td>{r.version}</td>
                <td><Chip tone={STATE_WORDS[r.state].tone}>{STATE_WORDS[r.state].label}</Chip></td>
                <td>{r.endedAt ? dateTime(r.endedAt) : ''}</td>
                <td>{r.judge ? `${r.judge.passed ? 'passed' : 'not passed'}` : r.state === 'skipped' ? r.reason ?? '' : ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <OlderRun id={id} finder={finder} older={page.older ?? []} />
    </Card>
  );
}

function OtherModels({ id, finder }: { id: string; finder: Finder }) {
  return (
    <nav className="model-tabs" aria-label="Models">
      {FINDERS.map((f) => (f === finder ? <strong key={f}>{FINDER_TITLES[f]}</strong> : <Link key={f} to={`/data/${id}/models/${f}`}>{FINDER_TITLES[f]}</Link>))}
    </nav>
  );
}

function subtitle(name: Finder, version?: number): string {
  return `What CEAP found with this model${version ? ` in version ${version}` : ''}.`;
}

/** FinderExtras are the cards one finder adds: every idea for the ideas, the peak push replay for the forecast. */
function FinderExtras({ id, name, engineer }: { id: string; name: Finder; engineer: boolean }) {
  if (name === 'ideas') return <Ideas id={id} />;
  return name === 'forecast' ? <PeakReplayCard id={id} engineer={engineer} /> : null;
}

function ModelBody({ id, name, page }: { id: string; name: Finder; page: ModelPageData }) {
  const engineerAllowed = useUnderstood(id).data?.engineer ?? false;
  const [view, setView] = useState(readView);
  return (
    <div className="data-page model-page">
      <PageHeader title={page.title || FINDER_TITLES[name]} subtitle={subtitle(name, page.version)}
        actions={engineerAllowed ? <ViewToggle view={view} onChange={setView} /> : undefined} />
      <OtherModels id={id} finder={name} />
      <Found page={page} />
      <FinderExtras id={id} name={name} engineer={engineerAllowed && view === 'engineer'} />
      <Check page={page} engineer={engineerAllowed && view === 'engineer'} />
      <Runs id={id} finder={name} page={page} />
    </div>
  );
}

/** ModelPage shows one finder: what it found in plain words, its check, why a result is hidden, and its runs. */
export function ModelPage() {
  const { id = '', finder = '' } = useParams();
  const name: Finder = isFinder(finder) ? finder : 'forecast';
  const q = useModelPage(id, name);
  if (q.isPending) return <Skeleton label="Loading the model" />;
  if (q.isError) return <NotReady what="The model page" error={q.error} onRetry={() => void q.refetch()} action={<Link to={`/data/${id}`}>Back to the summary</Link>} />;
  return <ModelBody id={id} name={name} page={q.data} />;
}
