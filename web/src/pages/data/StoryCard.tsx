import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Link } from 'react-router-dom';
import { Button } from '../../ui/Button';
import { firstSentence, firstSentences } from './summaryWords';
import { Card } from '../../ui/Surfaces';
import { plainWords } from '../../lib/plainWords';

export type FamilyStory = components['schemas']['FamilyStory'];
export type StoryStatement = components['schemas']['StoryStatement'];
type Point = components['schemas']['StoryPoint'];

const WIDTH = 240;
const HEIGHT = 48;
const BUILDING_POLL_MS = 30_000;
export const SHOWN = 2;

export function useStory(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: ['data-story', id],
    queryFn: async () => readData(await api.GET('/datasets/{id}/story', { params: { path: { id } } })),
    refetchInterval: (query) => (query.state.data?.status === 'building' ? BUILDING_POLL_MS : false),
    retry: false,
  });
}

export function useBuildAgain(id: string) {
  const api = useApi();
  const client = useQueryClient();
  return useMutation({
    mutationFn: async () => readData(await api.POST('/datasets/{id}/cube', { params: { path: { id } } })),
    onSuccess: () => client.invalidateQueries({ queryKey: ['data-story', id] }),
  });
}

/** sparkPath draws a line over the points, scaled to the box; the first point sits on the left edge. */
export function sparkPath(points: Point[]): string {
  if (points.length < 2) return '';
  const values = points.map((p) => p.value);
  const lo = Math.min(...values);
  const span = Math.max(...values) - lo || 1;
  return points
    .map((p, i) => `${i === 0 ? 'M' : 'L'}${((i / (points.length - 1)) * WIDTH).toFixed(1)},${(HEIGHT - ((p.value - lo) / span) * HEIGHT).toFixed(1)}`)
    .join(' ');
}

function MiniChart({ s }: { s: StoryStatement }) {
  const chart = s.chart;
  if (!chart || chart.points.length < 2) return null;
  const label = `${chart.kind === 'line' ? 'Line' : 'Bars'} over ${chart.points.length} values, from ${chart.points[0].label} to ${chart.points[chart.points.length - 1].label}`;
  if (chart.kind === 'line') {
    return (
      <svg className="story-chart" viewBox={`0 0 ${WIDTH} ${HEIGHT}`} role="img" aria-label={label} preserveAspectRatio="none">
        <path d={sparkPath(chart.points)} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
      </svg>
    );
  }
  const top = Math.max(...chart.points.map((p) => p.value)) || 1;
  const w = WIDTH / chart.points.length;
  return (
    <svg className="story-chart" viewBox={`0 0 ${WIDTH} ${HEIGHT}`} role="img" aria-label={label} preserveAspectRatio="none">
      {chart.points.map((p, i) => {
        const h = Math.max(1, (p.value / top) * HEIGHT);
        return <rect key={p.label} x={i * w + 0.5} y={HEIGHT - h} width={Math.max(1, w - 1)} height={h} fill="currentColor"><title>{`${p.label}: ${p.value}`}</title></rect>;
      })}
    </svg>
  );
}

/** Statement shows the statement's first sentence; its caveats sit in the fold with the SQL. */
function Statement({ s, n }: { s: StoryStatement; n: number }) {
  const text = plainWords(s.text);
  const first = firstSentences(text, 1);
  const rest = text.slice(first.length).trim();
  return (
    <li className="story-statement">
      <span className="story-number" aria-hidden="true">{n}</span>
      <div className="story-body">
        <p>{first}</p>
        <MiniChart s={s} />
        <details className="story-sql">
          <summary>{rest ? 'More' : 'SQL and cube rows'}</summary>
          {rest && <p>{rest}</p>}
          <p className="muted">Out of: {s.denominator}. Cube rows: <code>{s.cells}</code></p>
          <pre>{s.sql}</pre>
        </details>
      </div>
    </li>
  );
}

function NotBuilt({ id, story }: { id: string; story: FamilyStory }) {
  const build = useBuildAgain(id);
  const building = story.status === 'building';
  return (
    <div className="story-not-built">
      <p>{building ? 'The story is being built.' : `Story not built: ${story.reason ?? 'the cube step has not run'}.`}</p>
      {!building && story.shape && (
        <Button variant="outlined" onClick={() => build.mutate()} disabled={build.isPending}>Build again</Button>
      )}
      {build.isError && <p className="error">The build did not start.</p>}
    </div>
  );
}

function BuiltStory({ id, story }: { id: string; story: FamilyStory }) {
  const more = story.statements.length - SHOWN;
  return (
    <>
      {story.repeats && <p className="story-repeats"><strong>{story.repeats}</strong></p>}
      <ol className="story-list" title={story.shapeLine}>{story.statements.slice(0, SHOWN).map((s, i) => <Statement key={s.id} s={s} n={i + 1} />)}</ol>
      {more > 0 && (
        <details className="story-more">
          <summary>{more} more {more === 1 ? 'finding' : 'findings'}</summary>
          <ol className="story-list" start={SHOWN + 1}>{story.statements.slice(SHOWN).map((s, i) => <Statement key={s.id} s={s} n={SHOWN + i + 1} />)}</ol>
        </details>
      )}
      {story.cleanDrop && <p className="muted story-clean">{firstSentence(story.cleanDrop)} <Link to={`/data/${id}/quality`}>See quality</Link></p>}
    </>
  );
}

/** StoryCard tells the story; the statements in hide leave it because another Summary card already says them. */
export function StoryCard({ id, hide = [] }: { id: string; hide?: string[] }) {
  const data = useStory(id).data;
  if (!data) return null;
  const story = { ...data, statements: data.statements.filter((s) => !hide.includes(s.id)) };
  const built = story.status === 'built';
  return (
    <Card title="What the data says" label="Data story" variant="elevated">
      {story.shapeLine && !built && <p className="story-shape muted">{story.shapeLine}</p>}
      {built ? <BuiltStory id={id} story={story} /> : <NotBuilt id={id} story={story} />}
    </Card>
  );
}
