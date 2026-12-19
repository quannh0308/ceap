import type { ReactNode } from 'react';
import { Link } from 'react-router-dom';
import { AwsIcon } from './AwsIcon';

export const CARD_WIDTH = 226;
export const CARD_GAP = 56;
export const TITLE_WRAP = 18;
export const LINE_WRAP = 32;
export const THREE_A_LINE = 3 * CARD_WIDTH + 2 * CARD_GAP;
export const TWO_A_LINE = 2 * CARD_WIDTH + CARD_GAP;

export function cardsPerLine(containerWidth: number): number {
  if (containerWidth >= THREE_A_LINE) return 3;
  return containerWidth >= TWO_A_LINE ? 2 : 1;
}

export type Badge = 'AI' | 'PERSON' | 'GATE';

export interface DiagramState {
  label: string;
  tone: 'done' | 'running' | 'failed' | 'waiting' | 'idle' | 'skipped';
}

export interface DiagramCardData {
  id: string;
  icon: string;
  title: string;
  line: string;
  badge?: Badge;
  dashed?: boolean;
  link?: string;
  state?: DiagramState;
  extra?: ReactNode;
}

export interface DiagramLaneData {
  name: string;
  cards: DiagramCardData[];
  /** unordered draws the lane as a set: no arrows between its cards, since they hold no run order. */
  unordered?: boolean;
}

export const BADGE_WORDS: Record<Badge, string> = {
  AI: 'read with AI, not confirmed',
  PERSON: 'a person decides',
  GATE: 'passed a gate',
};

const STATE_SHAPES: Record<DiagramState['tone'], string> = { done: '✓', running: '◌', failed: '✕', waiting: '◷', idle: '–', skipped: '⊘' };

function CardBody({ card }: { card: DiagramCardData }) {
  return (
    <>
      <span className="cd-icon" aria-hidden="true"><AwsIcon name={card.icon} /></span>
      <span className="cd-text">
        <strong className="cd-title">{card.title}</strong>
        <span className="cd-line">{card.line}</span>
      </span>
    </>
  );
}

function DiagramCard({ card }: { card: DiagramCardData }) {
  const classes = ['cd-card', card.dashed ? 'cd-dashed' : '', card.state ? `cd-state-${card.state.tone}` : ''].filter(Boolean).join(' ');
  return (
    <li className={classes}>
      {card.badge && <span className={`cd-badge cd-badge-${card.badge.toLowerCase()}`} title={BADGE_WORDS[card.badge]}>{card.badge}</span>}
      {card.link ? <Link to={card.link} className="cd-link"><CardBody card={card} /></Link> : <div className="cd-link"><CardBody card={card} /></div>}
      {card.state && <span className="cd-chip"><span aria-hidden="true">{STATE_SHAPES[card.state.tone]}</span> {card.state.label}</span>}
      {card.extra}
    </li>
  );
}

export function DiagramLegend({ dashedWords = 'proposed, not running yet' }: { dashedWords?: string }) {
  return (
    <ul className="cd-legend" aria-label="Legend">
      {(Object.keys(BADGE_WORDS) as Badge[]).map((b) => <li key={b}><span className={`cd-badge cd-badge-${b.toLowerCase()}`}>{b}</span> {BADGE_WORDS[b]}</li>)}
      <li><span className="cd-swatch" aria-hidden="true" /> {dashedWords}</li>
    </ul>
  );
}

/** CardDiagram draws lanes of cards left to right in the README card style; with plain set it draws ordered lists only. */
export function CardDiagram({ lanes, label, plain = false, hideLaneNames = false }: { lanes: DiagramLaneData[]; label: string; plain?: boolean; hideLaneNames?: boolean }) {
  return (
    <div className={plain ? 'card-diagram cd-plain' : 'card-diagram'} aria-label={label} role="group">
      {lanes.map((lane) => (
        <section key={lane.name} className={lane.unordered ? 'cd-lane cd-set' : 'cd-lane'} aria-label={lane.name}>
          <h3 className={hideLaneNames ? 'cd-lane-name visually-hidden' : 'cd-lane-name'}>{lane.name}</h3>
          <ol className="cd-cards">{lane.cards.map((c) => <DiagramCard key={c.id} card={c} />)}</ol>
        </section>
      ))}
    </div>
  );
}
