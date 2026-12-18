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
      line: engineer && c.engineer ? [c.line, c.engineer.names.join(', ')].join(' · ') : c.line,
    })),
  }));
}

/** UnderstoodPanel is the drawings app's understood panel: what CEAP understood, then the card's notes and links. */
export function UnderstoodPanel({ id, plain, children }: { id: string; plain: boolean; children?: ReactNode }) {
  const understood = useUnderstood(id);
  const [view, setView] = useState(readView);
  const data = understood.data;
  return (
    <Card title="What CEAP understood" label="What CEAP understood">
      {understood.isPending && <Skeleton label="Reading what CEAP understood" />}
      {data && <Picture id={id} data={data} plain={plain} view={view} onView={setView} />}
      {children}
    </Card>
  );
}

function Picture({ id, data, plain, view, onView }: { id: string; data: Understood; plain: boolean; view: 'customer' | 'engineer'; onView: (v: 'customer' | 'engineer') => void }) {
  const engineer = data.engineer && view === 'engineer';
  return (
    <>
      {data.engineer && <ViewToggle view={view} onChange={onView} />}
      <CardDiagram label={`What CEAP understood about ${data.name}`} lanes={toLanes(id, data.lanes, engineer)} plain={plain} />
      {!plain && <DiagramLegend />}
    </>
  );
}
