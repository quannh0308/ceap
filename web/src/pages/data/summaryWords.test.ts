import type { components } from '../../api/schema';
import { describeEffect, describeMeasure, firstSentence, firstSentences, pickFindings } from './summaryWords';
import { describeRun } from './Understood';

type BusinessAction = components['schemas']['BusinessAction'];
type AskedQuestion = components['schemas']['AskedQuestion'];

const guidance = {
  id: 'move', goal: 'more rides per hour', rank: 1, lever: 'move', kind: 'guidance', title: 'Send "busy here now" guidance by zone and hour', where: '15 zones',
  effect: 'Effect unknown, needs a test.', who: 'you, the operator', next: 'holdout test with matched zone pairs', questionId: 'q', evidence: [], saw: [], score: 0.3,
} as BusinessAction;

test('the top business action says its expected effect and how CEAP measures it', () => {
  expect(describeEffect(guidance)).toBe('Unknown until the test reads it.');
  expect(describeMeasure(guidance)).toBe('Holdout test with matched zone pairs.');
  const powered = { ...guidance, guidance: { power: { passed: true, pairs: 15, mdePct: 4.2, duration: 4 } } } as unknown as BusinessAction;
  expect(describeMeasure(powered)).toBe('A holdout test on 15 matched zone pairs; it can see a 4.2% change in 4 weeks.');
  const priced = { ...guidance, strength: 'estimated_from_change', effect: 'Fare per mile went from 3.50 USD to 4.13 USD (+18.1%). Rides held.' };
  expect(describeEffect(priced)).toBe('Fare per mile went from 3.50 USD to 4.13 USD (+18.1%).');
});

test('what stands out holds answered questions, never value counts', () => {
  const q = (id: string, rank: number, readiness: string) => ({ id, rank, readiness, text: `Q ${id}?`, answer: `A ${id}.` }) as AskedQuestion;
  const facts = [{ kind: 'concentration', dataset: 'nyc_yellow', question: '', finding: '51.0% of rows have extra "0.0".' }];
  const found = pickFindings([q('b', 2, 'ready'), q('t', 1, 'needs_test'), q('a', 1, 'ready'), q('c', 3, 'ready'), q('d', 4, 'ready')], facts);
  expect(found.map((f) => f.key)).toEqual(['a', 'b', 'c']);
  expect(found[0]).toEqual({ key: 'a', title: 'Q a?', text: 'A a.' });
  expect(pickFindings([], facts)).toEqual([]);
  expect(pickFindings(undefined, [{ ...facts[0], kind: 'skew', finding: 'The top 1% of zones hold 40% of rides.' }])[0].text).toBe('The top 1% of zones hold 40% of rides.');
  expect(firstSentence('The rules leave out 1.2%. Of them, 9 are wrong.')).toBe('The rules leave out 1.2%.');
  expect(firstSentence('The rules leave out 9 of 90 rows (1.2%): 4 in 2011, 5 in 2012. Of them, 1 is wrong.')).toBe('The rules leave out 9 of 90 rows (1.2%).');
  expect(firstSentences('Fares rose 18.1% in 2012. Rides fell 3.7%. No change larger than 10.2% was found.', 2)).toBe('Fares rose 18.1% in 2012. Rides fell 3.7%.');
});

test('a picture card says in words whether its step runs on its own, its trigger, last and next run', () => {
  const now = Date.parse('2026-12-19T12:00:00Z');
  expect(describeRun({ auto: true, trigger: 'When you load a new version', last: '2026-12-17T12:00:00Z', next: 'Your next load' }, now))
    .toBe('Runs on its own: when you load a new version. Last 2 days ago; next: your next load.');
  expect(describeRun({ auto: false, trigger: 'Loaded once, when a person accepts it', next: 'Only when a person loads it again' }, now))
    .toBe('A person starts it: loaded once, when a person accepts it. Not run yet; next: only when a person loads it again.');
});
