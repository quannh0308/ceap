import { useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import type { components } from '../../api/schema';
import { relative } from '../../lib/format';
import { CardDiagram, DiagramLegend, type DiagramCardData, type DiagramLaneData } from '../../ui/CardDiagram';
import { Card, Skeleton } from '../../ui/Surfaces';
import { ViewToggle, readView } from '../work/Flows';
import { resolveLink } from '../work/flowWords';
import { useUnderstood, type Understood } from './homeQueries';

type Lane = Understood['lanes'][number];
type Run = components['schemas']['DiagramRun'];

/** describeRun says how a card's step runs in plain words: on its own or by a person, its trigger, last and next run. */
export function describeRun(run: Run, now: number = Date.now()): string {
  const who = run.auto ? 'Runs on its own' : 'A person starts it';
  const last = run.last ? `last ${relative(run.last, now)}` : 'not run yet';
  return `${who}: ${run.trigger.charAt(0).toLowerCase()}${run.trigger.slice(1)}. ${last.charAt(0).toUpperCase()}${last.slice(1)}; next: ${run.next.charAt(0).toLowerCase()}${run.next.slice(1)}.`;
}

/** RunLine says how a card's step runs; outside the engineer view it shows only when the card is hovered or focused. */
function RunLine({ id, run, always }: { id: string; run: Run; always: boolean }) {
  return <span className={always ? 'cd-run' : 'cd-run cd-run-hover'}>{describeRun(run)} <Link to={`/data/${id}/pipeline`}>Pipeline</Link></span>;
}

export function toLanes(id: string, lanes: Lane[], engineer: boolean): DiagramLaneData[] {
  return lanes.map((l) => ({
    name: l.name,
    unordered: l.unordered,
    cards: l.cards.map((c): DiagramCardData => ({
      extra: c.run ? <RunLine id={id} run={c.run} always={engineer} /> : undefined,
      id: c.id, title: c.title, badge: c.badge, dashed: c.dashed, link: resolveLink(id, c.link),
      icon: engineer && c.engineer ? c.engineer.icon : c.icon,
      line: engineer && c.engineer ? [c.line, c.engineer.names.join(', ')].filter(Boolean).join(' · ') : c.line,
    })),
  }));
}

export function describeJoins(data: Understood): string[] {
  const titles = new Map(data.lanes.flatMap((l) => l.cards.map((c) => [c.id, c.title] as const)));
  return data.arrows.filter((a) => a.label && titles.has(a.from) && titles.has(a.to)).map((a) => `${titles.get(a.from)} → ${titles.get(a.to)}, ${a.label}`);
}

function Joins({ data }: { data: Understood }) {
  const joins = describeJoins(data);
  if (joins.length === 0) return null;
  return (
    <section className="cd-joins" aria-label="How your tables link">
      <h3 className="cd-lane-name">How your tables link</h3>
      <ul className="plain-list">{joins.map((j) => <li key={j}>{j}</li>)}</ul>
    </section>
  );
}

/** UnderstoodPanel is the drawings app's understood panel: what CEAP understood, then the card's notes and links. */
export function UnderstoodPanel({ id, plain, children }: { id: string; plain: boolean; children?: ReactNode }) {
  const understood = useUnderstood(id);
  const [view, setView] = useState(readView);
  const data = understood.data;
  const title = <span className="understood-title">What CEAP understood {data?.engineer && <ViewToggle view={view} onChange={setView} />}</span>;
  return (
    <Card title={title} label="What CEAP understood">
      {understood.isPending && <Skeleton label="Reading what CEAP understood" />}
      {data && <Picture id={id} data={data} plain={plain} view={view} />}
      {children}
    </Card>
  );
}

function Picture({ id, data, plain, view }: { id: string; data: Understood; plain: boolean; view: 'customer' | 'engineer' }) {
  const engineer = data.engineer && view === 'engineer';
  return (
    <>
      <CardDiagram label={`What CEAP understood about ${data.name}`} lanes={toLanes(id, data.lanes, engineer)} plain={plain} />
      <Joins data={data} />
      {!plain && <DiagramLegend />}
    </>
  );
}
