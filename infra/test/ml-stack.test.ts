import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { listRankedPrograms, readBlock } from '../lib/ml-programs';
import { RECIPE_FILER, RECIPE_TICK, SCORE_CRON, TRAIN_CRON } from '../lib/ml-schedules';
import { HYPERPARAMETERS } from '../lib/train-states';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

function synthMl(): Template {
  const app = newCheckedApp();
  const { ml } = buildStacks(app);
  expectNagClean(app);
  return Template.fromStack(ml);
}

const template = synthMl();

function readDefinition(): string {
  const machine = Object.values(template.findResources('AWS::StepFunctions::StateMachine'))[0];
  return JSON.stringify(machine.Properties.DefinitionString);
}

test('the train state machine trains XGBoost in the Glue train job, with no SageMaker step', () => {
  template.hasResourceProperties('AWS::StepFunctions::StateMachine', { StateMachineName: 'ceap-test-train', TracingConfiguration: { Enabled: true } });
  const definition = readDefinition();
  for (const part of ['glue:startJobRun.sync', 'transactWriteItems', 'ModelPromoted', 'CHAMPION', 'CANDIDATE#', 'CHAMPION#model', 'gain_at_budget']) {
    expect(definition).toContain(part);
  }
  expect(definition.toLowerCase()).not.toContain('sagemaker');
  const types = Object.values(template.toJSON().Resources as Record<string, { Type: string }>).map((r) => r.Type);
  expect(types.filter((t) => t.startsWith('AWS::SageMaker::'))).toEqual([]);
});

test('the workflow reads the champion, runs the features and train jobs and writes the decision', () => {
  const definition = readDefinition();
  for (const state of ['ReadChampion', 'NextVersion', 'Features', 'Train', 'ReadMetrics', 'ReadScores', 'Promote', 'Reject', 'EmitPromoted']) {
    expect(definition).toContain(`\\"${state}\\"`);
  }
  for (const gone of ['ScoreValidation', 'Evaluate', 'CreateModel']) expect(definition).not.toContain(`\\"${gone}\\"`);
  expect(definition).toContain('/booster.json');
  expect(definition).toContain('/trees.json');
});

test('the features job is sized from the newest dataset version and the train job from the feature rows', () => {
  const definition = readDefinition();
  expect(definition).toContain('\\"ReadDatasetRows\\"');
  expect(definition).toContain('$ceil(($exists($datasetRows) ? $datasetRows : 0) /');
  expect(definition).toContain('$ceil(($exists($manifest.rows) ? $manifest.rows : 0) /');
});

test('a training can run as of a given day, and defaults to the day it starts', () => {
  const definition = readDefinition();
  expect(definition).toContain('$exists($states.input.run_day) ? $states.input.run_day : $substring($states.context.Execution.StartTime, 0, 10)');
  expect(definition).toContain('\\"--run_day\\":\\"{% $day %}\\"');
});

test('a training reads the program and dataset it is started for, and the template fills the rest', () => {
  const definition = readDefinition();
  expect(definition).toContain("$exists($states.input.dataset) ? {'dataset': $states.input.dataset}");
  expect(definition).toContain("$exists($states.input.program) ? {'program': $states.input.program}");
  expect(definition).toContain("'features/' & ($exists($states.input.program) ? $states.input.program");
  expect(definition).not.toContain(': undefined');
});

test('training runs weekly per ranked program and scoring runs daily', () => {
  template.hasResourceProperties('AWS::Scheduler::Schedule', { Name: 'ceap-test-train-review-request', ScheduleExpression: TRAIN_CRON });
  template.hasResourceProperties('AWS::Scheduler::Schedule', { Name: 'ceap-test-score-daily', ScheduleExpression: SCORE_CRON });
  template.hasResourceProperties('AWS::Scheduler::Schedule', {
    Name: 'ceap-test-recipe-tick', ScheduleExpression: RECIPE_TICK, Target: Match.objectLike({ Input: JSON.stringify({ recipeTick: 'tick' }) }),
  });
  template.hasResourceProperties('AWS::Scheduler::Schedule', {
    Name: 'ceap-test-recipe-filer', ScheduleExpression: RECIPE_FILER,
    Target: Match.objectLike({ Input: JSON.stringify({ fileRecipes: 'hourly' }), RetryPolicy: { MaximumRetryAttempts: 3 } }),
  });
  expect(TRAIN_CRON).toBe('cron(0 3 ? * MON *)');
  const score = Object.values(template.findResources('AWS::Scheduler::Schedule')).find((r) => r.Properties.Name === 'ceap-test-score-daily');
  expect(JSON.stringify(score?.Properties.Target.Input)).toMatch(/scoreDaily.*response-propensity/);
  expect(JSON.stringify(score?.Properties.Target.Arn)).toContain('function:ceap-test-api');
  expect(JSON.stringify(template.findResources('AWS::IAM::Policy'))).not.toContain('job/ceap-test-score');
});

test('the ranked programs come from the program folders', () => {
  const ranked = listRankedPrograms();
  expect(ranked.map((p) => [p.program, p.model, p.budgetPerDay, p.minGainAtBudget])).toEqual([
    ['fraud-check', 'fraud-risk', 20, 0.02],
    ['review-request', 'response-propensity', 20, 0.02],
  ]);
  expect(ranked[0].dataset).toBe('paysim');
  expect(ranked[1].featuresSql).toContain('order_id AS subject');
  expect(ranked.map((p) => p.serving)).toEqual(['batch', 'online']);
});

test('a program without a rank block is not ranked', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ceap-ml-'));
  fs.mkdirSync(path.join(dir, 'plain', 'template'), { recursive: true });
  fs.writeFileSync(path.join(dir, 'plain', 'template', 'program.yaml'), 'program: plain\ndataset: d\n');
  expect(listRankedPrograms(dir)).toEqual([]);
  expect(readBlock(['rank:', '  model: m', 'next: x'], 'rank')).toEqual({ model: 'm' });
});

test('nothing in the ml stack may create KMS grants or write under the features prefix', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')) as { Properties: { PolicyDocument: { Statement: Record<string, unknown>[] } } }[];
  const statements = policies.flatMap((p) => p.Properties.PolicyDocument.Statement);
  expect(statements.filter((st) => JSON.stringify(st.Action).includes('kms:CreateGrant'))).toEqual([]);
  expect(statements.filter((st) => st.Action === 's3:PutObject' && JSON.stringify(st.Resource).includes('features/'))).toEqual([]);
});

test('the train workflow may put the promoted event on the stage bus', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')) as { Properties: { PolicyDocument: { Statement: Record<string, unknown>[] } } }[];
  const actions = policies.flatMap((p) => p.Properties.PolicyDocument.Statement).flatMap((st) => [st.Action].flat());
  expect(actions).toContain('events:PutEvents');
  expect(actions).not.toContain('eventbridge:putEvents');
});

test('the train workflow may put and update the items its decision transaction writes', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')) as { Properties: { PolicyDocument: { Statement: Record<string, unknown>[] } } }[];
  const statements = policies.flatMap((p) => p.Properties.PolicyDocument.Statement);
  const writes = statements.filter((st) => [st.Action].flat().includes('dynamodb:PutItem'));
  expect(writes.length).toBeGreaterThan(0);
  expect(writes.every((st) => /table\/ceap-[a-z0-9]+-state"/.test(JSON.stringify(st.Resource)))).toBe(true);
  expect(statements.flatMap((st) => [st.Action].flat())).toContain('dynamodb:UpdateItem');
});

test('every version row carries the evaluation metrics the registry reads', () => {
  const definition = readDefinition();
  for (const name of ['valueAtBudget', 'championValue', 'precisionAtK', 'auc', 'gainAtBudget']) expect(definition).toContain(`'${name}'`);
  expect(definition).toContain('metrics.json');
  expect(definition).toContain("'metrics': {'M'");
});

test('a failed label check writes the version and stops before training', () => {
  const definition = readDefinition();
  for (const state of ['ReadManifest', 'Checks', 'RecordChecks', 'FailedChecks']) {
    expect(definition).toContain(`\\"${state}\\"`);
  }
  expect(definition).toContain("$manifest.checks.state = 'passed'");
  expect(definition).toContain("'recipe': {'S': $decision.recipe}, 'trust': {'S': $decision.trust}");
  expect(definition).toContain('scale_pos_weight');
});

test('program models train with the exact tree method and a base score of 0.5, the settings that match the old SageMaker XGBoost 1.7', () => {
  expect(HYPERPARAMETERS).toMatchObject({ tree_method: 'exact', base_score: '0.5', seed: '7', num_round: '200', max_depth: '4', eta: '0.1' });
  expect(readDefinition()).toMatch(/tree_method[\\"]+:[\\"]+exact[\\"]+,[\\"]+base_score[\\"]+:[\\"]+0\.5/);
});
