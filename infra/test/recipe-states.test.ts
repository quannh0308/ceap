import { Match, Template } from 'aws-cdk-lib/assertions';
import { RECIPE_RUNS_DAYS } from '../lib/foundation-stack';
import { REJECTS_COLUMNS, TARGET_LIST_COLUMNS, rejectsTable, targetListTable } from '../lib/lake-tables';
import jsonata from 'jsonata';
import { CANDIDATE_CONCURRENCY, CAPACITY_RETRY, SAGEMAKER_RETRY, SAGEMAKER_RETRYABLE_CODES, TRAIN_FIT } from '../lib/candidate-states';
import { FLOW_ENDS, RECIPE_FLOWS, RECIPE_RETRY } from '../lib/recipe-states';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const app = newCheckedApp();
const stacks = buildStacks(app);
expectNagClean(app);
const ml = Template.fromStack(stacks.ml);
const foundation = Template.fromStack(stacks.foundation);
const control = Template.fromStack(stacks.control);

function definition(flow: string): string {
  const machines = ml.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: `ceap-test-recipe-${flow}` } });
  return JSON.stringify(Object.values(machines)[0].Properties.DefinitionString);
}

test('each flow is one state machine built from the same block template', () => {
  for (const flow of RECIPE_FLOWS) {
    const d = definition(flow);
    for (const state of ['ReadInput', 'Start', 'OwnerUnit', 'NextBlock', 'Prepare', 'BlockKind', 'GateBlock', 'GateGlueBlock', 'RunKind', 'RunBlock', 'RunArm', 'RunGlue', 'Collect', 'Settle', 'Waiting', 'Park', 'Parked', 'Finish', 'FinishFailed']) {
      expect(d).toContain(`\\"${state}\\"`);
    }
    expect(d).toContain('BlockTransient');
    expect(d).toContain('SlotsBusy');
    expect(d).toContain(`\\"IntervalSeconds\\":${RECIPE_RETRY.interval}`);
    if (flow !== 'train') {
      expect(d.toLowerCase()).not.toContain('sagemaker');
    }
  }
});

test('every way a recipe flow ends sends the block runner a release, and the runner may read a holder execution', () => {
  expect(FLOW_ENDS).toEqual(['SUCCEEDED', 'FAILED', 'TIMED_OUT', 'ABORTED']);
  const rules = Object.values(ml.findResources('AWS::Events::Rule', { Properties: { Name: 'ceap-test-recipe-flow-ended' } }));
  expect(rules).toHaveLength(1);
  const rule = rules[0].Properties;
  expect(rule.EventPattern.detail.status).toEqual(FLOW_ENDS);
  expect(JSON.stringify(rule.EventPattern.detail.stateMachineArn)).toEqual(expect.stringContaining('ceap-test-recipe-train'));
  for (const flow of RECIPE_FLOWS) expect(JSON.stringify(rule.EventPattern.detail.stateMachineArn)).toContain(`ceap-test-recipe-${flow}`);
  const template = rule.Targets[0].InputTransformer.InputTemplate.replace('<detail-name>', '"x"').replace('<detail-executionArn>', '"arn"').replace('<detail-status>', '"ABORTED"');
  expect(JSON.parse(template)).toEqual({ op: 'release', execution: 'x', executionArn: 'arn', end: 'ABORTED' });
  expect(rule.Targets[0].InputTransformer.InputPathsMap).toEqual({ 'detail-name': '$.detail.name', 'detail-executionArn': '$.detail.executionArn', 'detail-status': '$.detail.status' });
  expect(JSON.stringify(rule.Targets[0].Arn)).toContain('BlockRun');
  ml.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({ Sid: 'ReadFlowExecutions', Action: 'states:DescribeExecution' })]) },
    Roles: [Match.objectLike({ Ref: Match.stringLikeRegexp('BlockRunRole') })],
  });
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-blockrun', Environment: { Variables: Match.objectLike({ CEAP_RECIPE_EXECUTION_PREFIX: Match.stringLikeRegexp(':execution:ceap-test-recipe-$') }) } });
});

test('only the arm block role reads the arm secrets, and the block runner is denied them', () => {
  ml.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({ Effect: 'Allow', Action: Match.arrayWith(['secretsmanager:GetSecretValue']), Resource: Match.stringLikeRegexp('recipe-arms') })]) },
    Roles: [Match.objectLike({ Ref: Match.stringLikeRegexp('ArmRunRole') })],
  });
  ml.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([Match.objectLike({ Effect: 'Deny', Sid: 'DenyArmSecrets', Resource: Match.stringLikeRegexp('recipe-arms') })]) },
    Roles: [Match.objectLike({ Ref: Match.stringLikeRegexp('BlockRunRole') })],
  });
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-recipe-arm', Environment: { Variables: Match.objectLike({ CEAP_BLOCKRUN_ROLE: 'arm' }) } });
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-blockrun', Environment: { Variables: Match.objectLike({ CEAP_BLOCKRUN_ROLE: 'general' }) } });
});

test('block outputs under executions/ expire after 90 days', () => {
  foundation.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: Match.stringLikeRegexp('artifacts'),
    LifecycleConfiguration: { Rules: Match.arrayWith([Match.objectLike({ Id: 'RecipeRunOutputs', Prefix: 'executions/', ExpirationInDays: RECIPE_RUNS_DAYS, Status: 'Enabled' }),
      Match.objectLike({ Id: 'AbortIncompleteUploads', AbortIncompleteMultipartUpload: { DaysAfterInitiation: 1 }, Status: 'Enabled' })]) },
  });
});

test('the API starts the recipe flows and cannot read the arm secrets', () => {
  const policies = JSON.stringify(control.findResources('AWS::IAM::Policy'));
  expect(policies).toContain('stateMachine:ceap-test-recipe-score');
  expect(policies).toContain('recipe-arms');
  control.hasResourceProperties('AWS::Lambda::Function', { Environment: { Variables: Match.objectLike({ CEAP_RECIPE_STATE_MACHINES: Match.stringLikeRegexp('ceap-test-recipe-train') }) } });
});

test('the target list has the columns of the design, and person lists go to the personal bucket by name', () => {
  expect(TARGET_LIST_COLUMNS.map((c) => c[0])).toEqual(['list_date', 'recipe_version', 'model_version', 'run_id', 'trigger', 'unit_kind', 'unit_key', 'arm', 'score', 'rank', 'reason', 'practice', 'sent_at', 'send_status', 'drop_reason']);
  expect(REJECTS_COLUMNS.find((c) => c[0] === 'reason')?.[2]).toBe(true);
  expect(targetListTable('nyc_yellow', 'nyc-yellow-busy-zone-hours')).toBe('ds_nyc_yellow__targets_nyc_yellow_busy_zone_hours');
  expect(rejectsTable('online_retail_full', 'retail-repeat-buyers')).toBe('ds_online_retail_full__rejects_retail_repeat_buyers');
});

test('the block runner reads and writes the lake through Athena, stays denied the arm secrets, and has its own time and memory', () => {
  const policies = Object.values(ml.findResources('AWS::IAM::Policy')).filter((p) => JSON.stringify(p.Properties.Roles).includes('BlockRunRole'));
  const statements = policies.flatMap((p) => p.Properties.PolicyDocument.Statement);
  const text = JSON.stringify(statements);
  expect(text).toContain('workgroup/ceap-test');
  expect(text).toContain('s3tables:PutTableData');
  expect(text).toContain('function:ceap-test-executor');
  expect(text).toContain('dynamodb:TransactWriteItems');
  expect(text).not.toContain('ceap/test/program/');
  const deny = statements.find((s: { Sid?: string }) => s.Sid === 'DenyArmSecrets');
  expect(deny).toMatchObject({ Effect: 'Deny', Action: 'secretsmanager:*' });
  expect(JSON.stringify(deny.Resource)).toContain('recipe-arms');
  const allows = statements.filter((s: { Effect: string; Action: string | string[] }) => s.Effect === 'Allow' && [s.Action].flat().some((a) => a.startsWith('secretsmanager')));
  expect(allows).toEqual([]);
  for (const bucket of ['ceap-test-tables', 'ceap-test-personal']) {
    ml.hasResourceProperties('AWS::LakeFormation::PrincipalPermissions', {
      Permissions: Match.arrayWith(['SELECT', 'INSERT']),
      Resource: { Table: Match.objectLike({ CatalogId: Match.stringLikeRegexp(bucket), DatabaseName: 'ceap' }) },
    });
  }
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-blockrun', Timeout: 300, MemorySize: 1024 });
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-recipe-arm', Timeout: 60, MemorySize: 256 });
});

test('the block runner starts the train flow only, for the experiment promote', () => {
  const statements = Object.values(ml.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes('BlockRunRole'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Sid?: string; Action: string | string[]; Resource: unknown }[]);
  const starts = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('states:Start')));
  expect(starts).toHaveLength(1);
  expect(starts[0]).toMatchObject({ Sid: 'StartTrainFlow', Action: 'states:StartExecution', Resource: 'arn:aws:states:eu-west-1:123456789012:stateMachine:ceap-test-recipe-train' });
});

test('the block runner starts the lists job only, to write the lists of a run into the lake', () => {
  const statements = Object.values(ml.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes('BlockRunRole'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Sid?: string; Action: string | string[]; Resource: unknown }[]);
  const glue = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('glue:Start')));
  expect(glue).toHaveLength(1);
  expect(glue[0]).toMatchObject({ Sid: 'WriteListsToTheLake', Action: 'glue:StartJobRun', Resource: 'arn:aws:glue:eu-west-1:123456789012:job/ceap-test-recipe-lists' });
});

test('only the train flow has the candidate branch: a preflight, a Map that reserves, fits and settles, then the judge step', () => {
  const d = definition('train');
  for (const state of ['Preflight', 'EachCandidate', 'ReadCandidate', 'ReserveCandidate', 'CandidateKind', 'TrainJob', 'CandidateTask', 'SettleCandidate', 'CandidateFailed', 'SettleFailedCandidate', 'CandidateRefused', 'JudgeArgs',
    'ExportKind', 'GateExport', 'RunExport', 'SettleExport', 'SettleFailedExport', 'SlotPooled', 'TakeSlot', 'SlotWaitFailed', 'SlotHeld', 'ReleaseSlot',
    'FailedSlotHeld', 'ReleaseFailedSlot']) {
    expect(d).toContain(`\\"${state}\\"`);
  }
  expect(d).toContain('arn:aws:states:::sagemaker:createTrainingJob.sync');
  expect(d).toContain(`\\"MaxConcurrency\\":${CANDIDATE_CONCURRENCY}`);
  expect(d).toContain('SageMaker.ResourceLimitExceededException');
  expect(d).toContain(`\\"IntervalSeconds\\":${CAPACITY_RETRY.interval},\\"BackoffRate\\":${CAPACITY_RETRY.backoff},\\"MaxAttempts\\":${CAPACITY_RETRY.attempts}`);
  expect(d).toContain("$prep.kind = 'candidates'");
  expect(d).toContain("'--candidates': $string($candidates)");
  for (const flow of ['score', 'experiment']) {
    expect(definition(flow)).not.toContain('EachCandidate');
  }
});

test('the train machine starts only stage training jobs and passes only family and app roles to SageMaker', () => {
  ml.hasResourceProperties('AWS::IAM::Policy', {
    PolicyDocument: { Statement: Match.arrayWith([
      Match.objectLike({ Action: Match.arrayWith(['sagemaker:CreateTrainingJob']), Resource: 'arn:aws:sagemaker:eu-west-1:123456789012:training-job/ceap-test-*' }),
      Match.objectLike({ Action: 'iam:PassRole', Resource: ['arn:aws:iam::123456789012:role/ceap/test/sm/*', 'arn:aws:iam::123456789012:role/ceap/test/app/*'],
        Condition: { StringEquals: { 'iam:PassedToService': 'sagemaker.amazonaws.com' } } }),
    ]) },
    Roles: [Match.objectLike({ Ref: Match.stringLikeRegexp('trainMachineRole') })],
  });
  const passes = JSON.stringify(ml.findResources('AWS::IAM::Policy'));
  expect(passes).not.toMatch(/"iam:PassRole","Resource":"\*"/);
});

test('a pooled candidate waits up to 30 minutes for a SageMaker slot and an export runs the recipe job before the Map', () => {
  const d = definition('train');
  expect(d).toMatch(/\\"ErrorEquals\\":\[\\"SlotsBusy\\"\],\\"IntervalSeconds\\":60,\\"MaxAttempts\\":30,\\"BackoffRate\\":1/);
  expect(d).toMatch(/RunExport[^{}]{1,12}\{[^{}]*glue:startJobRun\.sync/);
  expect(d).toContain('$exists($prep.export)');
  expect(d).toContain('$exists($item.pool)');
});

test('a gated Glue block settles from the finished run it records, not from its estimate', () => {
  const d = definition('train');
  expect(d).toContain('$exists($glueRun.ExecutionTime) ? $glueRun : null');
  expect(d).toContain("'DPUSeconds': DPUSeconds, 'ExecutionTime': ExecutionTime, 'MaxCapacity': MaxCapacity");
});

test('a finished training job whose billable time is null or absent is still a fit, timed from its start and end', async () => {
  const expr = jsonata(TRAIN_FIT.slice(2, -2));
  const item = { id: 'xgboost-sagemaker', learner: 'xgboost', backend: 'sagemaker', usd: 0.46, minutes: 120 };
  const run = async (result: Record<string, unknown>) => expr.evaluate({}, { states: { result }, item });
  const billed = await run({ BillableTimeInSeconds: 600, TrainingStartTime: 1766640000, TrainingEndTime: 1766640523, TrainingJobArn: 'arn' });
  expect([billed.billableS, billed.billableSource]).toEqual([600, 'billable']);
  const timed = [
    { BillableTimeInSeconds: null, TrainingStartTime: 1766640000, TrainingEndTime: 1766640523 },
    { TrainingStartTime: '2026-12-25T07:00:00Z', TrainingEndTime: '2026-12-25T07:08:43Z' },
  ];
  for (const result of timed) {
    const fit = await run(result);
    expect([fit.status, fit.billableS, fit.billableSource]).toEqual(['fit', 523, 'start_end']);
    expect(fit.costUsd).toBeCloseTo((0.46 * 523) / 7200, 9);
  }
  const bare = await run({});
  expect([bare.status, bare.billableS, bare.billableSource, bare.costUsd]).toEqual(['fit', 0, 'none', 0]);
});

test('an app candidate copies its scores where the judge reads them before it settles', () => {
  const d = definition('train');
  expect(d).toContain("$item.task = 'app_sagemaker'");
  expect(d).toMatch(/AppScores[^{}]{1,12}\{[^]*app_scores/);
  expect(d).toContain('$merge([$fit, $states.result.Payload.result])');
});

function trainStates(): Record<string, { Type: string; Retry?: unknown[]; Catch?: { ErrorEquals: string[]; Next: string }[]; Condition?: string; Choices?: { Condition: string; Next: string }[]; Default?: string; Seconds?: string; Next?: string }> {
  const machines = ml.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-recipe-train' } });
  const raw = Object.values(machines)[0].Properties.DefinitionString;
  const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
  const out: Record<string, never> = {};
  const walk = (states: Record<string, { ItemProcessor?: { States: Record<string, never> } }>) => {
    for (const [name, st] of Object.entries(states)) {
      (out as Record<string, unknown>)[name] = st;
      if (st.ItemProcessor) walk(st.ItemProcessor.States);
    }
  };
  walk(JSON.parse(text).States);
  return out;
}

test('every SageMaker training call retries throttles and service faults with capped jittered backoff, a bounded number of times', async () => {
  const states = trainStates();
  const job = states.TrainJob;
  expect(job.Retry).toContainEqual(expect.objectContaining({ ErrorEquals: expect.arrayContaining(['SageMaker.ThrottlingException']), JitterStrategy: 'FULL', MaxDelaySeconds: SAGEMAKER_RETRY.cap, MaxAttempts: SAGEMAKER_RETRY.attempts }));
  expect(job.Catch?.[0]).toEqual(expect.objectContaining({ ErrorEquals: ['SageMaker.AmazonSageMakerException'], Next: 'SageMakerRetryable' }));
  expect(states.SageMakerWait.Next).toBe('TrainJob');
  const retryable = states.SageMakerRetryable.Choices?.[0];
  expect(retryable?.Next).toBe('SageMakerAgain');
  expect(states.SageMakerRetryable.Default).toBe('CandidateFailed');
  const condition = jsonata((retryable?.Condition ?? '').slice(2, -2));
  const decide = async (cause: string, tries: number) => condition.evaluate({}, { states: { input: { Error: 'SageMaker.AmazonSageMakerException', Cause: cause } }, smTries: tries });
  const throttle = 'Rate exceeded (Service: AmazonSageMaker; Status Code: 400; Error Code: ThrottlingException; Request ID: x)';
  expect(await decide(throttle, 0)).toBe(true);
  expect(await decide(throttle, SAGEMAKER_RETRY.attempts)).toBe(false);
  expect(await decide('Error Code: ValidationException; the role cannot be assumed', 0)).toBe(false);
  const propagating = 'Could not assume role arn:aws:iam::1:role/ceap/dev/app/own-fit-1. Please ensure that the role exists (Error Code: ValidationException)';
  expect(await decide(propagating, 0)).toBe(true);
  expect(await decide(propagating, SAGEMAKER_RETRY.attempts)).toBe(false);
  expect(await decide('Error Code: ValidationException; 1 validation error detected: Value at instanceType failed', 0)).toBe(false);
  expect(SAGEMAKER_RETRYABLE_CODES).toContain('ThrottlingException');
  const wait = jsonata((states.SageMakerWait.Seconds ?? '').slice(2, -2));
  for (const tries of [0, 3, 10]) {
    const seconds = await wait.evaluate({}, { smTries: tries });
    expect(seconds).toBeGreaterThanOrEqual(1);
    expect(seconds).toBeLessThanOrEqual(SAGEMAKER_RETRY.cap + 1);
  }
});

test('the export Glue run takes the size the runner computed, and runs as today when there is none', async () => {
  const args = (trainStates().RunExport as unknown as { Arguments: string }).Arguments;
  const expr = jsonata(args.slice(2, -2));
  const prep = { job: 'ceap-test-recipe', export: { args: { '--block': 'export' } } };
  expect(await expr.evaluate({}, { prep })).toEqual({ JobName: 'ceap-test-recipe', Arguments: { '--block': 'export' } });
  const sized = { ...prep, export: { ...prep.export, size: { workerType: 'G.2X', workers: 12, timeoutMinutes: 90 } } };
  expect(await expr.evaluate({}, { prep: sized })).toEqual({ JobName: 'ceap-test-recipe', Arguments: { '--block': 'export' }, WorkerType: 'G.2X', NumberOfWorkers: 12, Timeout: 90 });
});

test('the block runner knows the recipe Glue job error log group, so a failed Glue step can link its run stream', () => {
  ml.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-blockrun',
    Environment: { Variables: Match.objectLike({ CEAP_GLUE_LOG_GROUP: '/aws-glue/jobs/ceap-test-glue-role/ceap-test-glue-eu-west-1/error' }) } });
});
