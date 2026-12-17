import jsonata from 'jsonata';
import { skippedReason } from '../lib/checks-workflow';
import { tableMinutes, tableWorkers } from '../lib/glue-run';
import { testConfig } from './helpers';

const config = { ...testConfig, glue: { ...testConfig.glue, tableRowsPerWorkerSecond: 25_000, targetHours: 2, maxWorkers: 10 } };

async function evaluate(expression: string, bindings: Record<string, unknown>): Promise<unknown> {
  return jsonata(expression.replace(/^\{%/, '').replace(/%\}$/, '')).evaluate({}, bindings);
}

test.each([
  [0, 2, 30],
  [77_000_000, 2, 64],
  [1_000_000_000, 6, 235],
  [10_000_000_000, 10, 1346],
])('a job over %d rows runs on %d workers with a %d minute timeout, as the estimate sizes it', async (rows, workers, minutes) => {
  expect(await evaluate(tableWorkers(config, '$rows'), { rows })).toBe(workers);
  expect(await evaluate(tableMinutes(config, '$rows'), { rows })).toBe(minutes);
});

test('a run Glue stopped is skipped with its timeout, a refusal with the gate sentence, any other failure with its error', async () => {
  const reason = skippedReason('the checks', '$minutes');
  const timeout = { states: { input: { Error: 'States.TaskFailed', Cause: '{"JobRunState":"TIMEOUT"}' } }, minutes: 30 };
  expect(await evaluate(reason, timeout)).toBe('the checks did not run: timed out after 30 minutes');
  const refused = { states: { input: { Error: 'BudgetRefused', Cause: '{"errorMessage":"checks did not start: over"}' } }, parse: JSON.parse };
  expect(await evaluate(reason, refused)).toBe('checks did not start: over');
  const failed = { states: { input: { Error: 'States.TaskFailed', Cause: 'boom' } } };
  expect(await evaluate(reason, failed)).toBe('the checks did not run: States.TaskFailed: boom');
});
