import { Link, useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Chip, type Tone } from '../../ui/Chip';
import { Card, ErrorState, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { CapabilityTable } from './Capabilities';
import { LineageStrip } from './Lineage';
import { PinnedValue } from './SourcePanel';
import { STATE_WORDS, usePipeline, type StepCard } from './queries';

const STATE_TONES: Record<string, Tone> = { done: 'success', attention: 'warning', failed: 'error', blocked: 'error', not_run: 'neutral', routed: 'primary' };

const LINK_WORDS: Record<string, string> = {
  brief: 'Brief', 'details/tables': 'Tables and links', quality: 'Quality', '': 'Summary', brain: 'What CEAP learned', actions: 'Actions', '/models': 'Models',
};

function linkWords(link: string): string {
  if (link.endsWith('/gaps')) return `Where the error comes from: ${link.split('/')[2]?.split('@')[0]}`;
  if (link.endsWith('/remedy')) return `Remedies: ${link.split('/')[2]?.split('@')[0]}`;
  return LINK_WORDS[link] ?? 'detail';
}

export function tallyStates(cards: StepCard[]): { state: string; n: number }[] {
  const order = ['done', 'attention', 'failed', 'blocked', 'routed', 'not_run'];
  return order.map((state) => ({ state, n: cards.filter((c) => c.state === state).length })).filter((t) => t.n > 0);
}

function describeTally(state: string, n: number): string {
  const word = STATE_WORDS[state].toLowerCase();
  return `${count(n)} ${n === 1 ? 'step' : 'steps'} ${state === 'attention' ? 'need attention' : word}`;
}

function linkOf(id: string, link: string): string {
  if (link.startsWith('/')) return link;
  return link ? `/data/${id}/${link}` : `/data/${id}`;
}

function StepCardView({ id, card }: { id: string; card: StepCard }) {
  const link = card.link ?? '';
  return (
    <li className={`step-card step-${card.state}`}>
      <div className="step-head">
        <span className="step-number" aria-hidden="true">{card.number}</span>
        <h3 className="step-name" aria-label={`Step ${card.number}: ${card.name}`}>{card.name}</h3>
      </div>
      <p className="step-does muted">{card.does}</p>
      {(card.state !== 'done' || card.counts.length === 0) && <p className="step-text">{card.text}</p>}
      {card.counts.length > 0 && (
        <ul className="step-counts">
          {card.counts.slice(0, 3).map((c) => <li key={c.pin || c.label}><PinnedValue value={c.value} unit={c.unit} pin={c.pin} label={c.label} /> {c.label}</li>)}
        </ul>
      )}
      {card.next && <p className="step-next"><strong>Next:</strong> {card.next}</p>}
      <div className="step-foot">
        <Chip tone={STATE_TONES[card.state]}>{STATE_WORDS[card.state]}</Chip>
        <Link to={linkOf(id, link)} className="step-link">Open {linkWords(link)}</Link>
      </div>
    </li>
  );
}

function Loop({ id, title, note, cards, five }: { id: string; title: string; note?: string; cards: StepCard[]; five?: boolean }) {
  return (
    <section aria-label={title} className="loop">
      <h2 className="loop-title">{title}{note && <span className="muted loop-note"> · {note}</span>}</h2>
      <ol className={five ? 'step-grid step-grid-five' : 'step-grid'}>{cards.map((c) => <StepCardView key={`${c.loop}-${c.number}`} id={id} card={c} />)}</ol>
    </section>
  );
}

export function PipelinePage() {
  const { id = '' } = useParams();
  const pipeline = usePipeline(id);
  if (pipeline.isPending) return <Skeleton label="Reading what CEAP did" />;
  if (pipeline.isError) return <ErrorState error={pipeline.error} onRetry={() => void pipeline.refetch()} />;
  const p = pipeline.data;
  return (
    <div className="page pipeline-page">
      <PageHeader title="How CEAP read your data"
        subtitle={`The steps from a problem to a decision policy. Each card shows what CEAP did with ${p.name}, with live counts. Its left edge and label show the run state. Click a number to see its source.`} />
      <div className="chip-row" role="status">
        {tallyStates(p.coldStart).map((t) => <Chip key={t.state} tone={STATE_TONES[t.state]}>{describeTally(t.state, t.n)}</Chip>)}
      </div>
      <Loop id={id} title="How CEAP read your data" note={p.span} cards={p.coldStart} />
      <p className="muted">These steps run again when you change the brief, add a table or press Learn again.</p>
      <Loop id={id} title="Model health" cards={p.production} five />
      <Fold title="What CEAP can do"><CapabilityTable /></Fold>
      {(p.lineages ?? (p.lineage ? [p.lineage] : [])).map((l) => <Card key={l.model} title={`Where ${l.model.split('@')[0]} comes from`}><LineageStrip lineage={l} /></Card>)}
    </div>
  );
}
