import { useQuery } from '@tanstack/react-query';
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

/** AT_MOST are the checks that pass at or under their bar, as the API's findings words say. */
const AT_MOST = new Set(['move']);

export function describeJudge(page: ModelPageData): string {
  const j = page.judge;
  if (page.skip || !j) return page.skip ?? page.runs[0]?.reason ?? '';
  return `score ${j.value.toFixed(2)}, ${AT_MOST.has(j.name) ? 'at most' : 'bar'} ${j.bar.toFixed(2)}`;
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

type FinderStateData = components['schemas']['FinderState'];
type FinderStateRow = components['schemas']['FinderStateRow'];

/** tallyRows counts the finders that ran and passed in their last run, and every run that did not skip. */
export function tallyRows(rows: FinderStateRow[]): FinderTally {
  const cells = rows.flatMap((r) => r.finders);
  return {
    ran: cells.filter((c) => c.state === 'passed' || c.state === 'failed_check' || c.state === 'stopped').length,
    passed: cells.filter((c) => c.state === 'passed').length,
    runs: rows.reduce((n, r) => n + r.runs, 0),
  };
}

const SCORE = /^score (-?[\d.]+), (bar|at most) (-?[\d.]+)$/;

/** noteWords says a finder's check next to its state: a score only when the check ran, and the bar as what it needs. */
export function noteWords(cell: FinderStateData): string | undefined {
  const m = cell.note ? SCORE.exec(cell.note) : null;
  if (!m) return cell.note;
  if (cell.state !== 'passed' && cell.state !== 'failed_check') return undefined;
  return `scored ${m[1]}; it needs ${m[3]} or ${m[2] === 'bar' ? 'more' : 'less'}`;
}

function Cell({ id, finder, cell, broke }: { id: string; finder: Finder; cell?: FinderStateData; broke: boolean }) {
  if (broke) return <span className="muted">Could not load</span>;
  if (!cell) return <span className="muted">Loading</span>;
  const words = STATE_WORDS[cell.state];
  return (
    <>
      <Link to={`/data/${id}/models/${finder}`} aria-label={`${words.label}: open ${finder} on ${id}`}><Chip tone={words.tone}>{words.label}</Chip></Link>
      {noteWords(cell) && <><br /><span className="muted wrap-any">{noteWords(cell)}</span></>}
    </>
  );
}

/** FinderRuns lists the models that find things on each dataset (forecast, groups, unusual days, what changed) with
 * the state of their last run, so the portfolio shows every model CEAP learned, not only the outcome models. */
export function FinderRuns() {
  const api = useApi();
  const { loading, places } = usePlaces();
  const ids = places.map((p) => p.id);
  const states = useQuery({
    queryKey: ['finder-states', ids],
    enabled: ids.length > 0,
    queryFn: async () => readData(await api.GET('/models/finders', { params: { query: { ids } }, querySerializer: { array: { style: 'form', explode: false } } })),
  });
  if (loading) return <Skeleton label="Listing the models that find things" />;
  if (places.length === 0) return null;
  const rows = new Map((states.data?.rows ?? []).map((r) => [r.id, r]));
  const { ran, passed, runs } = tallyRows([...rows.values()]);
  return (
    <Card title="Models that find things" label="Models that find things">
      <p>
        {states.isPending ? 'Counting... ' : ''}
        {`${count(runs)} runs on ${count(places.length)} datasets. In their last run, ${count(passed)} of ${count(ran)} models passed their check; only those show their results on the Summary.`}
      </p>
      <table className="stack">
        <thead><tr><th>Data</th>{FINDER_COLUMNS.map((c) => <th key={c.finder}>{c.title}</th>)}</tr></thead>
        <tbody>
          {places.map((p) => (
            <tr key={p.id}>
              <td data-l="Data"><Link to={`/data/${p.id}`}><strong>{p.label}</strong></Link></td>
              {FINDER_COLUMNS.map((c) => (
                <td key={c.finder} data-l={c.title}>
                  <Cell id={p.id} finder={c.finder} cell={rows.get(p.id)?.finders.find((f) => f.finder === c.finder)} broke={states.isError || (states.isSuccess && !rows.has(p.id))} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      <p className="muted">A model that did not pass its check, or was skipped, shows nothing on the Summary. Open a state for the check in plain words and the past runs.</p>
    </Card>
  );
}
