import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());

function machine(name: string): Record<string, Record<string, unknown>> {
  const all = Template.fromStack(stacks.ml).findResources('AWS::StepFunctions::StateMachine');
  const m = Object.values(all).find((r) => r.Properties.StateMachineName === name);
  const raw = m?.Properties.DefinitionString;
  const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
  return JSON.parse(text).States;
}

test('brain learn routes the shop plan, a capped first model and the gated outcome run, each sized from the run', () => {
  const states = machine('ceap-test-brainlearn');
  const glue = Object.entries(states).filter(([, s]) => String(s.Resource).includes('glue:startJobRun'));
  expect(glue.map(([n]) => n).sort()).toEqual(['FeaturesRun', 'FirstRun', 'LearnRun', 'ShopRun']);
  for (const [, s] of glue) {
    const args = s.Arguments as Record<string, unknown>;
    expect(String(args.NumberOfWorkers)).toMatch(/\$run\.steps\.\w+\.workers/);
    expect(String(args.Timeout)).toMatch(/\$run\.steps\.\w+\.minutes/);
    expect(String(args.WorkerType)).toMatch(/\$run\.steps\.\w+\.workerType/);
  }
  const firstGate = states.GateFirst.Arguments as { Payload: Record<string, unknown> };
  expect(firstGate.Payload.capUsd).toBe('{% $run.capUsd %}');
  expect(JSON.stringify(states.GateLearn)).not.toContain('capUsd');
  expect(JSON.stringify(states.FirstFailed)).toContain("'refused'");
});

test('the outcome score workflow builds features then scores, both gated', () => {
  const states = machine('ceap-test-outcomescore');
  expect(Object.keys(states)).toEqual(expect.arrayContaining(['GateScoreFeatures', 'ScoreFeaturesRun', 'GateScore', 'ScoreRun']));
  expect(JSON.stringify(states.ScoreRun)).toContain("'--step': 'score'".replace(/'/g, '"').replace(': ', ':'));
});

test('the brain job has no 40-minute timeout of its own', () => {
  const jobs = Template.fromStack(stacks.data).findResources('AWS::Glue::Job');
  const brain = Object.values(jobs).find((j) => j.Properties.Name === 'ceap-test-brain');
  expect(brain?.Properties.Timeout).not.toBe(40);
});

test('a failed step keeps the Glue error message, and a refusal the gate sentence', async () => {
  const { default: jsonata } = await import('jsonata');
  const states = machine('ceap-test-brainlearn');
  const update = (states.FirstFailed.Arguments as { ExpressionAttributeValues: Record<string, { S: string }> }).ExpressionAttributeValues[':b'].S;
  const expr = update.slice(3, -3);
  const run = { mode: 'first', capUsd: 0.5, steps: { all: { workers: 3, workerType: 'G.1X', minutes: 28, class: 'FLEX' } } };
  const failed = JSON.parse(await jsonata(expr).evaluate({}, { states: { input: { Error: 'States.TaskFailed', Cause: JSON.stringify({ ErrorMessage: 'boom in the job' }) } }, run, parse: (t: string) => JSON.parse(t) }));
  expect(failed).toMatchObject({ state: 'error', reason: 'the brain all step failed: boom in the job' });
  expect(failed.estimateUsd).toBeCloseTo(0.41, 2);
  const refused = JSON.parse(await jsonata(expr).evaluate({}, { states: { input: { Error: 'BudgetRefused', Cause: JSON.stringify({ errorMessage: 'brain all did not start: over the 0.50 USD cap' }) } }, run, parse: (t: string) => JSON.parse(t) }));
  expect(refused).toMatchObject({ state: 'refused', reason: 'brain all did not start: over the 0.50 USD cap' });
});

test('an outcome step lets the 5,000,000-row sample reach the driver', () => {
  const args = (machine('ceap-test-brainlearn').LearnRun.Arguments as { Arguments: Record<string, string> }).Arguments;
  expect(args['--conf']).toBe('spark.driver.maxResultSize=8g');
});
