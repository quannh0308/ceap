import { nameCase } from '../../lib/words';
import { Link, useParams } from 'react-router-dom';
import { count } from '../../lib/format';
import { Chip, type Tone } from '../../ui/Chip';
import { Card, ErrorState, Fold, PageHeader, Skeleton } from '../../ui/Surfaces';
import { useDrawingsOn } from '../data/drawings';
import { FlowsPanel } from './Flows';
import { LineageStrip } from './Lineage';
import { TimelineCard } from './Timeline';
import { PinnedValue } from './SourcePanel';
import { STATE_WORDS, needsPerson, useFlows, usePipeline, type StepCard } from './queries';

const STATE_TONES: Record<string, Tone> = { done: 'success', attention: 'warning', failed: 'error', blocked: 'error', not_run: 'neutral', routed: 'primary' };

const LINK_WORDS: Record<string, string> = {
  brief: 'Your notes', 'details/tables': 'Tables and links', quality: 'Quality', '': 'Summary', brain: 'What CEAP learned', actions: 'Actions', '/models': 'Models',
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
      {card.runs && <p className="step-runs">{card.runs.words}</p>}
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

function ColdStart({ id, cards, span }: { id: string; cards: StepCard[]; span: string }) {
  const waiting = cards.filter(needsPerson).length;
  const title = `How CEAP read your data (${count(cards.length)} steps${waiting > 0 ? `, ${count(waiting)} ${waiting === 1 ? 'needs' : 'need'} you` : ''})`;
  return (
    <Fold title={title} open={waiting > 0}>
      <p className="muted">{span}. These steps run again when you change the brief, add a table or press Learn again.</p>
      <div className="chip-row" role="status">
        {tallyStates(cards).map((t) => <Chip key={t.state} tone={STATE_TONES[t.state]}>{describeTally(t.state, t.n)}</Chip>)}
      </div>
      <section aria-label="How CEAP read your data" className="loop">
        <ol className="step-grid">{cards.map((c) => <StepCardView key={`${c.loop}-${c.number}`} id={id} card={c} />)}</ol>
      </section>
    </Fold>
  );
}

export function PipelinePage() {
  const { id = '' } = useParams();
  const pipeline = usePipeline(id);
  const flows = useFlows(id);
  const drawings = useDrawingsOn();
  if (pipeline.isPending) return <Skeleton label="Reading what CEAP did" />;
  if (pipeline.isError) return <ErrorState error={pipeline.error} onRetry={() => void pipeline.refetch()} />;
  const p = pipeline.data;
  return (
    <div className="page pipeline-page">
      <PageHeader title="Pipeline" subtitle={`What CEAP runs for ${nameCase(p.name)}, what it proposes, and how it read the data.`} />
      {flows.data ? <FlowsPanel id={id} data={flows.data} plain={!drawings} /> : flows.isError ? <ErrorState error={flows.error} onRetry={() => void flows.refetch()} /> : <Skeleton label="Reading the flows" />}
      <TimelineCard id={id} />
      <ColdStart id={id} cards={p.coldStart} span={p.span} />
      {(p.lineages ?? (p.lineage ? [p.lineage] : [])).map((l) => <Card key={l.model} title={`Where ${l.model.split('@')[0]} comes from`}><LineageStrip lineage={l} /></Card>)}
    </div>
  );
}
