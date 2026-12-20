import { Link } from 'react-router-dom';
import { Chip } from '../../ui/Chip';
import { AskBox } from './AskBox';
import { Card } from '../../ui/Surfaces';
import { answerLink, ANSWER_STATES, capitalise, type DataAnswer } from './canAnswerWords';
import type { DataHome } from './homeQueries';
import { useAsked } from './AskedQuestions';
import { pickFindings } from './summaryWords';
import { plainWords } from '../../lib/plainWords';

function AnswerRow({ answer }: { answer: DataAnswer }) {
  const state = ANSWER_STATES[answer.state] ?? ANSWER_STATES.missing;
  const link = answerLink(answer);
  return (
    <li className="answer-row">
      <span><strong>{plainWords(answer.label)}</strong> <Chip tone={state.tone}>{state.label}</Chip></span>
      <span className="muted">{capitalise(answer.reason)}.</span>
      {link ? <Link to={link}>{answer.next}</Link> : <span className="muted">{answer.next}.</span>}
    </li>
  );
}

function AnswerList({ answers }: { answers: DataAnswer[] }) {
  return <ul className="plain-list answer-list">{answers.map((a) => <AnswerRow key={`${a.pack}-${a.name}`} answer={a} />)}</ul>;
}

export function describeOthers(n: number): string {
  return `${n} more ${n === 1 ? 'question does' : 'questions do'} not apply to this data yet: ${n === 1 ? 'it needs' : 'they need'} more data or cannot be tested fairly.`;
}

export function CanAnswer({ home }: { home: DataHome }) {
  const answers = home.answers ?? [];
  const apply = answers.filter((a) => a.state === 'can_learn');
  const others = answers.length - apply.length;
  const more = others > 0 && <p className="muted">{describeOthers(others)} <Link to={`/data/${home.id}/actions#can-answer`}>See them under Actions</Link></p>;
  if (apply.length === 0) return <section aria-label="What your data can answer">{more}<AskBox id={home.id} compact /></section>;
  return (
    <Card title="What your data can answer" label="What your data can answer">
      <AnswerList answers={apply} />
      {more}
      <AskBox id={home.id} />
    </Card>
  );
}

export function AllAnswers({ home }: { home: DataHome }) {
  const answers = home.answers ?? [];
  if (answers.length === 0) return <p className="muted">CEAP found no question this data can answer yet.</p>;
  return <AnswerList answers={answers} />;
}

/** StandsOut shows the top answered questions; max is lower when the models card already holds findings above it. */
export function StandsOut({ home, max, hide = [] }: { home: DataHome; max?: number; hide?: string[] }) {
  const asked = useAsked(home.id).data?.asked;
  const findings = pickFindings(asked, home.standsOut).filter((f) => !hide.includes(f.key)).slice(0, max);
  if (findings.length === 0) return null;
  return (
    <Card title="What stands out" label="What stands out">
      <ul className="plain-list findings">
        {findings.map((f) => <li key={f.key}>{f.title && <strong>{f.title}</strong>}{f.title && ' '}{plainWords(f.text)}</li>)}
      </ul>
      <Link to={`/data/${home.id}/actions`}>All questions, under Actions</Link>
    </Card>
  );
}
