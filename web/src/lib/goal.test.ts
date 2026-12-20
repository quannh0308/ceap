import { parse } from 'yaml';
import catalogSpec from '../../../apps/catalog-fill/template/program.yaml?raw';
import dataFixSpec from '../../../apps/data-fix/template/program.yaml?raw';
import fraudSpec from '../../../apps/fraud-check/template/program.yaml?raw';
import reviewSpec from '../../../apps/review-request/template/program.yaml?raw';
import { describeGoal, readActionKinds, type GoalSpec } from './goal';

test.each([
  [catalogSpec, 'Every stock code should have a description; fill it from matching rows when confident, else ask the catalog owner, at most 20 asks a day, 10% kept as a control group.'],
  [reviewSpec, 'Every order id should get an answer; ask the customer, at most 1 ask per person a day, 10% kept as a control group.'],
  [fraudSpec, 'Every transaction id should be checked for fraud; hold it, else ask the account holder, at most 3 asks per person a day, at most 500 holds a day, 5% kept as a control group.'],
  [dataFixSpec, 'Every partition day should load in full; rerun the job ceap-{{stage}}-taxi-load, else send it to github as create issue, 2 reruns at a time, at most 10 reruns a day, 5% kept as a control group.'],
])('describes each template goal in one sentence', (yaml, sentence) => {
  expect(describeGoal(parse(yaml) as GoalSpec)).toBe(sentence);
});

test('an unknown goal falls back to the raw names', () => {
  const spec = { subject: 'sku', success: 'custom', actions: [{ kind: 'notify' }], arbitration: { budget: { pings: 4 } } };
  expect(describeGoal(spec)).toBe('Every sku should meet custom; notify, pings 4.');
  expect(describeGoal({})).toBe('Every row should meet the goal.');
});

test('auto_fill without a confidence and a route without a server', () => {
  expect(describeGoal({ subject: 'a', success: 'answered', actions: [{ kind: 'auto_fill' }, { kind: 'route', mode: 'webhook' }] })).toBe(
    'Every a should get an answer; fill it from matching rows, else send it to your webhook.',
  );
});

test('a guidance action is said in words', () => {
  expect(describeGoal({ subject: 'pu_location_id', success: 'outcome_query', actions: [{ kind: 'guidance', mode: 'webhook' }] })).toBe(
    'Every pu location id should meet outcome_query; send a timed guidance message to your webhook.',
  );
});

test('readActionKinds lists each kind once in spec order', () => {
  expect(readActionKinds(parse(fraudSpec) as GoalSpec)).toEqual(['hold', 'ask']);
  expect(readActionKinds({ actions: [{ kind: 'ask' }, { kind: 'ask' }] })).toEqual(['ask']);
  expect(readActionKinds({})).toEqual([]);
});
