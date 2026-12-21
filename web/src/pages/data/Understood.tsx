import { useState, type ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { useDatasets } from '../../api/queries';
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
/** lowerFirst lowers the first letter of a phrase, but keeps a day or month name such as "Mon 21 Dec" as written. */
export function lowerFirst(text: string): string {
  if (/^(Mon|Tue|Wed|Thu|Fri|Sat|Sun|Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec)\b/.test(text)) return text;
  return `${text.charAt(0).toLowerCase()}${text.slice(1)}`;
}

export function describeRun(run: Run, now: number = Date.now()): string {
  const who = run.auto ? 'Runs on its own' : 'A person starts it';
  const last = run.last ? `last ${relative(run.last, now)}` : 'not run yet';
  return `${who}: ${lowerFirst(run.trigger)}. ${last.charAt(0).toUpperCase()}${last.slice(1)}; next: ${lowerFirst(run.next)}.`;
}

/** RunLine says how a card's step runs, with its last and next run, and links to the Pipeline tab. */
function RunLine({ id, run }: { id: string; run: Run }) {
  return <span className="cd-run">{describeRun(run)} <Link to={`/data/${id}/pipeline`}>Pipeline</Link></span>;
}

/** SET_KINDS are the card kinds that sit side by side with no run order: outside data, what CEAP read, what the models found. */
const SET_KINDS = ['s:', 'c:', 'f:'];

function isSet(l: Lane): boolean {
  return l.unordered === true || (l.cards.length > 0 && l.cards.every((c) => SET_KINDS.some((k) => c.id.startsWith(k))));
}

/** linkCard sends an outside-data card to that dataset's page when CEAP holds it, else to the family's tables. */
export function linkCard(id: string, card: { id: string; link?: string }, held: Set<string>): string | undefined {
  if (!card.id.startsWith('s:')) return resolveLink(id, card.link);
  const source = card.id.slice(2);
  return held.has(source) ? `/data/${source}` : `/data/${id}/details/tables`;
}

const RUN_ID = /\s*\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f-]{4,}[0-9a-f_-]*\b/gi;

export function dropRunIds(text: string): string {
  return text.replace(RUN_ID, '').trim();
}

export function toLanes(id: string, lanes: Lane[], engineer: boolean, held: Set<string> = new Set()): DiagramLaneData[] {
  return lanes.map((l) => ({
    name: l.name,
    unordered: isSet(l),
    cards: l.cards.map((c): DiagramCardData => ({
      extra: c.run ? <RunLine id={id} run={c.run} /> : undefined,
      id: c.id, title: c.title, badge: c.badge, dashed: c.dashed, link: linkCard(id, c, held),
      icon: engineer && c.engineer ? c.engineer.icon : c.icon,
      line: engineer && c.engineer ? [dropRunIds(c.line), c.engineer.names.map(dropRunIds).join(', ')].filter(Boolean).join(' · ') : dropRunIds(c.line),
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

/** UnderstoodPanel is the drawings app's understood panel: what CEAP understood, then the card's notes and links; the
 * fold around it carries the title. */
export function UnderstoodPanel({ id, plain, children }: { id: string; plain: boolean; children?: ReactNode }) {
  const understood = useUnderstood(id);
  const [view, setView] = useState(readView);
  const data = understood.data;
  return (
    <Card label="What CEAP understood">
      {data?.engineer && <span className="understood-title"><ViewToggle view={view} onChange={setView} /></span>}
      {understood.isPending && <Skeleton label="Reading what CEAP understood" />}
      {data && <Picture id={id} data={data} plain={plain} view={view} />}
      {children}
    </Card>
  );
}

function Picture({ id, data, plain, view }: { id: string; data: Understood; plain: boolean; view: 'customer' | 'engineer' }) {
  const engineer = data.engineer && view === 'engineer';
  const held = new Set((useDatasets().data?.items ?? []).map((d) => d.id));
  return (
    <>
      <CardDiagram label={`What CEAP understood about ${data.name}`} lanes={toLanes(id, data.lanes, engineer, held)} plain={plain} />
      <Joins data={data} />
      {!plain && <DiagramLegend />}
    </>
  );
}
