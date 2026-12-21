import { useQueries } from '@tanstack/react-query';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { useDatasets, useProgramList } from '../../api/queries';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { isLeftover } from '../../lib/testData';
import { useUnit } from '../../lib/unit';
import { count } from '../../lib/format';
import { Chip, type Tone } from '../../ui/Chip';
import { Card, Skeleton } from '../../ui/Surfaces';
import { groupFamilies, listPlaces } from '../data/families';

type Finder = components['schemas']['FinderName'];
type ModelPageData = components['schemas']['ModelPage'];

export const FINDER_COLUMNS: { finder: Finder; title: string }[] = [
  { finder: 'forecast', title: 'Forecast' },
  { finder: 'segments', title: 'Groups' },
  { finder: 'anomalies', title: 'Unusual days' },
  { finder: 'changes', title: 'What changed' },
];

export type FinderState = 'passed' | 'failed_check' | 'stopped' | 'running' | 'skipped' | 'not_run';

const STATE_WORDS: Record<FinderState, { label: string; tone: Tone }> = {
  passed: { label: 'Passed its check', tone: 'success' },
  failed_check: { label: 'Did not pass', tone: 'warning' },
  stopped: { label: 'Stopped on an error', tone: 'error' },
  running: { label: 'Running', tone: 'primary' },
  skipped: { label: 'Skipped', tone: 'neutral' },
  not_run: { label: 'Not run yet', tone: 'neutral' },
};

const RUN_STATES: Partial<Record<string, FinderState>> = { skipped: 'skipped', failed: 'stopped', starting: 'running', running: 'running' };

/** readState is a finder's last state in words: its last run, then its check. */
export function readState(page: ModelPageData): FinderState {
  if (page.skip) return 'skipped';
  const last = page.runs[0];
  if (!last) return 'not_run';
  const state = RUN_STATES[last.state];
  if (state) return state;
  if (!page.judge) return 'not_run';
  return page.judge.passed ? 'passed' : 'failed_check';
}

function describeJudge(page: ModelPageData): string {
  const j = page.judge;
  if (!j) return page.skip ?? page.runs[0]?.reason ?? '';
  return `score ${j.value.toFixed(2)}, bar ${j.bar.toFixed(2)}`;
}

export interface FinderTally {
  ran: number;
  passed: number;
  runs: number;
}

export function tallyFinders(pages: ModelPageData[]): FinderTally {
  const states = pages.map(readState);
  return {
    ran: states.filter((s) => s === 'passed' || s === 'failed_check' || s === 'stopped').length,
    passed: states.filter((s) => s === 'passed').length,
    runs: pages.reduce((n, p) => n + p.runs.filter((r) => r.state !== 'skipped').length, 0),
  };
}

function usePlaces() {
  const datasets = useDatasets(useUnit());
  const programs = useProgramList();
  const items = (datasets.data?.items ?? []).filter((d) => !isLeftover(d));
  return { loading: datasets.isPending || programs.isPending, places: listPlaces(groupFamilies(items, programs.data?.items ?? [])) };
}

function Cell({ id, finder, page, broke }: { id: string; finder: Finder; page?: ModelPageData; broke: boolean }) {
  if (broke) return <span className="muted">Could not load</span>;
  if (!page) return <span className="muted">Loading</span>;
  const words = STATE_WORDS[readState(page)];
  const note = describeJudge(page);
  return (
    <>
      <Link to={`/data/${id}/models/${finder}`} aria-label={`${words.label}: open ${finder} on ${id}`}><Chip tone={words.tone}>{words.label}</Chip></Link>
      {note && <><br /><span className="muted">{note}</span></>}
    </>
  );
}

/** FinderRuns lists the models that find things on each dataset (forecast, groups, unusual days, what changed) with
 * the state of their last run, so the portfolio shows every model CEAP learned, not only the outcome models. */
export function FinderRuns() {
  const api = useApi();
  const { loading, places } = usePlaces();
  const cells = places.flatMap((p) => FINDER_COLUMNS.map((c) => ({ id: p.id, finder: c.finder })));
  const pages = useQueries({
    queries: cells.map((c) => ({
      queryKey: ['model-page', c.id, c.finder],
      queryFn: async () => readData(await api.GET('/families/{id}/models/{finder}', { params: { path: { id: c.id, finder: c.finder } } })),
    })),
  });
  if (loading) return <Skeleton label="Listing the models that find things" />;
  if (places.length === 0) return null;
  const byKey = new Map(cells.map((c, i) => [`${c.id}/${c.finder}`, pages[i]]));
  const done = pages.flatMap((q) => (q.data ? [q.data] : []));
  const tally = tallyFinders(done);
  const waiting = pages.some((q) => q.isPending);
  return (
    <Card title="Models that find things" label="Models that find things">
      <p>
        {waiting ? 'Counting... ' : ''}
        {`${count(tally.runs)} runs on ${count(places.length)} datasets. In their last run, ${count(tally.passed)} of ${count(tally.ran)} models passed their check; only those show their results on the Summary.`}
      </p>
      <table className="stack">
        <thead><tr><th>Data</th>{FINDER_COLUMNS.map((c) => <th key={c.finder}>{c.title}</th>)}</tr></thead>
        <tbody>
          {places.map((p) => (
            <tr key={p.id}>
              <td data-l="Data"><Link to={`/data/${p.id}`}><strong>{p.label}</strong></Link></td>
              {FINDER_COLUMNS.map((c) => {
                const q = byKey.get(`${p.id}/${c.finder}`);
                return <td key={c.finder} data-l={c.title}><Cell id={p.id} finder={c.finder} page={q?.data} broke={q?.isError ?? false} /></td>;
              })}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="muted">A model that did not pass its check, or was skipped, shows nothing on the Summary. Open a state for the check in plain words and the past runs.</p>
    </Card>
  );
}
