import { Link } from 'react-router-dom';
import { Chip } from '../../ui/Chip';
import { Card } from '../../ui/Surfaces';
import { answerLink, ANSWER_STATES, capitalise, type DataAnswer } from './canAnswerWords';
import type { DataHome } from './homeQueries';

function AnswerRow({ answer }: { answer: DataAnswer }) {
  const state = ANSWER_STATES[answer.state] ?? ANSWER_STATES.missing;
  const link = answerLink(answer);
  return (
    <li className="answer-row">
      <span><strong>{answer.label}</strong> <Chip tone={state.tone}>{state.label}</Chip></span>
      <span className="muted">{capitalise(answer.reason)}.</span>
      {link ? <Link to={link}>{answer.next}</Link> : <span className="muted">{answer.next}.</span>}
    </li>
  );
}

export function CanAnswer({ home }: { home: DataHome }) {
  const answers = home.answers ?? [];
  if (answers.length === 0) return null;
  return (
    <Card title="What your data can answer" label="What your data can answer">
      <ul className="plain-list answer-list">{answers.map((a) => <AnswerRow key={`${a.pack}-${a.name}`} answer={a} />)}</ul>
    </Card>
  );
}

export function StandsOut({ home }: { home: DataHome }) {
  const facts = home.standsOut ?? [];
  if (facts.length === 0) return null;
  return (
    <Card title="What stands out" label="What stands out">
      <ul className="plain-list">{facts.map((f) => <li key={`${f.dataset}-${f.finding}`}>{f.finding}</li>)}</ul>
      <Link to={`/data/${home.id}/actions`}>All questions, under Actions</Link>
    </Card>
  );
}
