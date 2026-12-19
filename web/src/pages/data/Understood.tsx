import { useState, type ReactNode } from 'react';
import { CardDiagram, DiagramLegend, type DiagramCardData, type DiagramLaneData } from '../../ui/CardDiagram';
import { Card, Skeleton } from '../../ui/Surfaces';
import { ViewToggle, readView } from '../work/Flows';
import { resolveLink } from '../work/flowWords';
import { useUnderstood, type Understood } from './homeQueries';

type Lane = Understood['lanes'][number];

export function toLanes(id: string, lanes: Lane[], engineer: boolean): DiagramLaneData[] {
  return lanes.map((l) => ({
    name: l.name,
    cards: l.cards.map((c): DiagramCardData => ({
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
