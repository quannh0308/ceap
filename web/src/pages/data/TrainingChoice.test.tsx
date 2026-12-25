import { render, screen, within } from '@testing-library/react';
import { expectNoSeriousIssues } from '../../test/a11y';
import { candidateLine, TrainingChoice } from './RecipePage';

const backend = {
  rule: 'candidates' as const, why: 'The recipe reads a text column, so CEAP tried three learners.', split: 'time, the newest fifth held out',
  candidates: [
    { id: 'c1', learner: 'xgboost', backend: 'glue' as const, status: 'lost', verdict: { state: 'beats' as const, text: 'It beats the simple rule by 4 points.' }, costUsd: 0.12 },
    { id: 'c2', learner: 'finetune', backend: 'sagemaker' as const, status: 'won', verdict: { state: 'beats' as const, text: 'It beats the simple rule by 9 points.' }, costUsd: 1.4 },
    { id: 'c3', learner: 'embed_xgboost', backend: 'sagemaker' as const, status: 'failed', reason: 'waited for a training slot' },
  ],
  winner: 'c2',
};

test('the recipe page says which learners ran, on which trainer and split, how each did and which won, with no service names', async () => {
  const { container } = render(<TrainingChoice backend={backend} />);
  const card = screen.getByRole('region', { name: 'How it learns' });
  expect(card).toHaveTextContent('It splits the rows by time, the newest fifth held out.');
  expect(within(card).getAllByRole('listitem').map((li) => li.textContent)).toEqual([
    "boosted trees on CEAP's built-in trainer: passed but lost to the winner; It beats the simple rule by 4 points; cost $0.12",
    'a fine-tuned network on a managed training job: won; It beats the simple rule by 9 points; cost $1.40',
    'boosted trees fed a reading of the text, images or video on a managed training job: failed; waited for a training slot',
  ]);
  expect(card).toHaveTextContent('The winner is a fine-tuned network on a managed training job.');
  expect(card.textContent).not.toMatch(/SageMaker|Glue|xgboost|embed_/);
  await expectNoSeriousIssues(container);
});

test('a refused run says why, no run says nothing, and a verdict with no text reads its state', () => {
  render(<TrainingChoice backend={{ rule: 'refused', why: 'an xgboost pin cannot read an image column.', candidates: [] }} />);
  expect(screen.getByText('CEAP refused to train it: an xgboost pin cannot read an image column.')).toBeInTheDocument();
  expect(render(<TrainingChoice />).container).toBeEmptyDOMElement();
  expect(candidateLine({ id: 'x', learner: 'kmeans', backend: 'glue', status: 'passed', verdict: { state: 'loses' } })).toBe("groups of like rows on CEAP's built-in trainer: passed its checks; loses to its baseline");
});
