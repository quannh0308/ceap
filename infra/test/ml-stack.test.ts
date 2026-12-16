import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { listRankedPrograms, readBlock } from '../lib/ml-programs';
import { SCORE_CRON, TRAIN_CRON } from '../lib/ml-schedules';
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

test('the train state machine trains XGBoost on one ml.m5.large for at most an hour', () => {
  template.hasResourceProperties('AWS::StepFunctions::StateMachine', { StateMachineName: 'ceap-test-train', TracingConfiguration: { Enabled: true } });
  const definition = readDefinition();
  for (const part of ['createTrainingJob.sync', 'createTransformJob.sync', 'sagemaker-xgboost:1.7-1', 'ml.m5.large', '3600', 'transactWriteItems', 'ModelPromoted', 'CHAMPION', 'CANDIDATE#', 'CHAMPION#model', 'lift_at_budget']) {
    expect(definition).toContain(part);
  }
});

test('the workflow reads the champion, runs the features and evaluate jobs and writes the decision', () => {
  const definition = readDefinition();
  for (const state of ['ReadChampion', 'NextVersion', 'Features', 'Train', 'ScoreValidation', 'Evaluate', 'ReadMetrics', 'ReadScores', 'Promote', 'Reject', 'EmitPromoted']) {
    expect(definition).toContain(`\\"${state}\\"`);
  }
  expect(definition).toContain('--model_artifact');
  expect(definition).toContain('/trees.json');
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

test('the SageMaker role reads features and writes models only in the artifacts bucket', () => {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { AssumeRolePolicyDocument: { Statement: [Match.objectLike({ Principal: { Service: 'sagemaker.amazonaws.com' } })] } } });
  expect(Object.keys(roles)).toHaveLength(1);
  const policies = JSON.stringify(template.findResources('AWS::IAM::Policy'));
  expect(policies).toContain('/features/*');
  expect(policies).toContain('/models/*');
  expect(policies).not.toMatch(/"s3:\*"/);
});

test('training runs weekly per ranked program and scoring runs daily', () => {
  template.hasResourceProperties('AWS::Scheduler::Schedule', { Name: 'ceap-test-train-review-request', ScheduleExpression: TRAIN_CRON });
  template.hasResourceProperties('AWS::Scheduler::Schedule', { Name: 'ceap-test-score-daily', ScheduleExpression: SCORE_CRON });
  expect(TRAIN_CRON).toBe('cron(0 3 ? * MON *)');
  const score = Object.values(template.findResources('AWS::Scheduler::Schedule')).find((r) => r.Properties.Name === 'ceap-test-score-daily');
  expect(JSON.stringify(score?.Properties.Target.Input)).toMatch(/scoreDaily.*response-propensity/);
  expect(JSON.stringify(score?.Properties.Target.Arn)).toContain('function:ceap-test-api');
  expect(JSON.stringify(template.findResources('AWS::IAM::Policy'))).not.toContain('job/ceap-test-score');
});

test('the ranked programs come from the program folders', () => {
  const ranked = listRankedPrograms();
  expect(ranked.map((p) => [p.program, p.model, p.budgetPerDay, p.minLift])).toEqual([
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

test('SageMaker and the train workflow may create KMS grants only for AWS resources', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')) as { Properties: { PolicyDocument: { Statement: Record<string, unknown>[] } } }[];
  const grants = policies.flatMap((p) => p.Properties.PolicyDocument.Statement).filter((st) => JSON.stringify(st.Action).includes('kms:CreateGrant'));
  expect(grants.length).toBe(2);
  for (const st of grants) expect(st.Condition).toEqual({ Bool: { 'kms:GrantIsForAWSResource': 'true' } });
});

test('SageMaker may write validation predictions under the features prefix and nothing else there', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')) as { Properties: { PolicyDocument: { Statement: Record<string, unknown>[] } } }[];
  const writes = policies.flatMap((p) => p.Properties.PolicyDocument.Statement)
    .filter((st) => st.Action === 's3:PutObject' && JSON.stringify(st.Resource).includes('features/'));
  expect(writes.length).toBe(1);
  expect(JSON.stringify(writes[0].Resource)).toContain('features/*/predictions/*');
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
  for (const name of ['valueAtBudget', 'championValue', 'precisionAtK', 'auc', 'lift']) expect(definition).toContain(`'${name}'`);
  expect(definition).toContain('metrics.json');
  expect(definition).toContain("'metrics': {'M'");
});

test('a failed label check writes the version and stops before SageMaker', () => {
  const definition = readDefinition();
  for (const state of ['ReadManifest', 'Checks', 'RecordChecks', 'FailedChecks']) {
    expect(definition).toContain(`\\"${state}\\"`);
  }
  expect(definition).toContain("$manifest.checks.state = 'passed'");
  expect(definition).toContain("'recipe': {'S': $decision.recipe}, 'trust': {'S': $decision.trust}");
  expect(definition).toContain('scale_pos_weight');
  expect(definition).toContain("/score/'");
});
