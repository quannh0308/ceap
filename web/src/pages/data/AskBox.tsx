import { useMutation, useQuery } from '@tanstack/react-query';
import { useState, type FormEvent } from 'react';
import { Link } from 'react-router-dom';
import { useApi } from '../../api/context';
import { readData } from '../../api/result';
import type { components } from '../../api/schema';
import { Button } from '../../ui/Button';
import { Chip } from '../../ui/Chip';
import { Fold } from '../../ui/Surfaces';
import './askBox.css';

export type FreeAskAnswer = components['schemas']['FreeAskAnswer'];
type AskBody = components['schemas']['FreeAskRequest'];

const POLL_MS = 2_000;

const STRENGTH: Record<string, string> = { observed: 'Observed', 'estimated from a change': 'Estimated from a change', 'proven by test': 'Proven by test' };

/** describeCost says what one answer cost, so a person sees that a question has a price. */
export function describeCost(usd: number): string {
  if (usd <= 0) return 'No new cost';
  if (usd < 0.01) return 'Cost under 0.01 USD';
  return `Cost ${usd.toFixed(2)} USD`;
}

export function describeData(a: FreeAskAnswer): string {
  const parts = [a.version ? `Data version ${a.version}` : '', a.dataDate ? `data to ${a.dataDate}` : ''].filter(Boolean);
  return parts.join(', ');
}

function useAsk(id: string) {
  const api = useApi();
  return useMutation({ mutationFn: async (body: AskBody) => readData(await api.POST('/families/{id}/asks', { params: { path: { id } }, body })) });
}

function useRunning(id: string, answer: FreeAskAnswer | undefined) {
  const api = useApi();
  const askId = answer?.state === 'running' ? answer.askId : '';
  return useQuery({
    queryKey: ['free-ask', id, askId],
    queryFn: async () => readData(await api.GET('/families/{id}/asks/{askId}', { params: { path: { id, askId } } })),
    enabled: askId !== '',
    refetchInterval: (q) => (q.state.data?.state === 'running' ? POLL_MS : false),
  });
}

function Readings({ answer, onPick }: { answer: FreeAskAnswer; onPick: (n: number) => void }) {
  return (
    <ol className="plain-list ask-readings">
      {(answer.readings ?? []).map((r, n) => (
        <li key={r.readAs}><Button variant="outlined" onClick={() => onPick(n)}>{`CEAP read this as: ${r.readAs}`}</Button></li>
      ))}
    </ol>
  );
}

/** describeNotes are the answer's notes in words: hidden groups, an earlier ask it reuses, and its limits. */
export function describeNotes(answer: FreeAskAnswer): string[] {
  const notes = answer.hiddenGroups > 0 ? [`${answer.hiddenGroups} small groups hidden.`] : [];
  if (answer.reusedFrom) notes.push(`Asked before on ${answer.reusedFrom.askedAt.slice(0, 10)}.`);
  return [...notes, ...(answer.limits ?? []).filter((l) => !l.endsWith('small groups hidden.'))];
}

type Source = NonNullable<FreeAskAnswer['sources']>[number];

/** pageLink says whether a source's link is a CEAP data page, the only place a quote may point. */
export function pageLink(link: string): boolean {
  return link.startsWith('/data/') && !link.includes('://');
}

/** Sources show the lines a descriptive answer quotes, each with a link to the CEAP page that holds it. */
function Sources({ sources }: { sources: Source[] }) {
  return (
    <ul className="plain-list ask-sources" aria-label="What this answer quotes">
      {sources.map((s) => (
        <li key={`${s.link}|${s.quote}`}>
          <blockquote className="ask-quote">{s.quote}</blockquote>
          {pageLink(s.link) && <Link to={s.link}>{s.kind === 'brief' ? "Open CEAP's brief" : 'Open the page that shows this'}</Link>}
        </li>
      ))}
    </ul>
  );
}

function Evidence({ answer, onAgain }: { answer: FreeAskAnswer; onAgain: () => void }) {
  return (
    <>
      <p className="ask-meta">
        {answer.strength && <Chip tone="primary">{STRENGTH[answer.strength] ?? answer.strength}</Chip>}
        <span className="muted"> {describeData(answer)}. {describeCost(answer.costUsd)}.</span>
      </p>
      {describeNotes(answer).map((l) => <p key={l} className="muted">{l}</p>)}
      {answer.sources && answer.sources.length > 0 && <Sources sources={answer.sources} />}
      {answer.offer && <p>{answer.offer}</p>}
      {answer.sql && <Fold title="The SQL CEAP ran"><pre className="ask-sql">{answer.sql}</pre></Fold>}
      {answer.plan && <Button variant="outlined" onClick={onAgain}>Run again</Button>}
    </>
  );
}

/** AnswerCard shows a free ask's answer in reading order: what CEAP read, the answer, then its evidence. */
export function AnswerCard({ answer, onAgain, onPick }: { answer: FreeAskAnswer; onAgain: () => void; onPick: (n: number) => void }) {
  return (
    <section className="ask-answer" aria-label="CEAP's answer" aria-live="polite">
      {answer.readAs && <p className="ask-readas"><strong>CEAP read this as:</strong> {answer.readAs}</p>}
      {answer.state === 'running' ? <p>CEAP is running the query. The answer shows here when it is ready.</p> : <p className="ask-text">{answer.text}</p>}
      {answer.state === 'clarify' && <Readings answer={answer} onPick={onPick} />}
      {answer.state === 'answered' && <Evidence answer={answer} onAgain={onAgain} />}
    </section>
  );
}

function AskForm({ id, compact, pending, onAsk }: { id: string; compact: boolean; pending: boolean; onAsk: (text: string) => void }) {
  const [text, setText] = useState('');
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (text.trim()) onAsk(text.trim());
  };
  return (
    <form onSubmit={submit} className="ask-form">
      <label htmlFor={`ask-${id}`} className={compact ? 'visually-hidden' : undefined}>Ask CEAP in your own words</label>
      <input id={`ask-${id}`} value={text} onChange={(e) => setText(e.target.value)} maxLength={1000} placeholder={compact ? 'Ask CEAP in your own words' : 'For example: how many rows in 2016?'} />
      <Button type="submit" disabled={pending || !text.trim()}>{pending ? 'Asking' : 'Ask'}</Button>
    </form>
  );
}

/** AskBox lets a person ask a question about the family in their own words. */
export function AskBox({ id, compact = false }: { id: string; compact?: boolean }) {
  const ask = useAsk(id);
  const running = useRunning(id, ask.data);
  const answer = running.data ?? ask.data;
  const again = () => answer?.plan && ask.mutate({ plan: answer.plan });
  const pick = (reading: number) => answer && ask.mutate({ reading, askId: answer.askId });
  return (
    <div className="ask-box">
      <AskForm id={id} compact={compact} pending={ask.isPending} onAsk={(text) => ask.mutate({ text })} />
      {ask.isError && <p role="alert">CEAP could not answer: {String(ask.error)}</p>}
      {answer && <AnswerCard answer={answer} onAgain={again} onPick={pick} />}
    </div>
  );
}
