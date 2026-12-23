import { readFileSync } from 'fs';
import { join } from 'path';
import { App, RemovalPolicy, Stack, Validations } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import jsonata from 'jsonata';
import { CUBE_CLAIM_PK, FINDERS, UNDERSTAND_STATES, UnderstandModels, buildUnderstandDefinition } from '../lib/understand-models';
import { env, expectNagClean, fakeApiAsset, newCheckedApp, testConfig } from './helpers';

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type State = Record<string, any>;

const fns = { api: 'api', gate: 'gate', heavyQuery: 'heavy', analyst: 'analyst', checker: 'checker', actions: 'actions', catchUp: 'catchup' };

function build(app = new App()): { template: Template; states: Record<string, State> } {
  const stack = new Stack(app, 'Understand', { env });
  const key = new kms.Key(stack, 'Key', { enableKeyRotation: true });
  const table = new dynamodb.TableV2(stack, 'Table', { partitionKey: { name: 'pk', type: dynamodb.AttributeType.STRING }, sortKey: { name: 'sk', type: dynamodb.AttributeType.STRING } });
  const artifacts = new s3.Bucket(stack, 'Artifacts', { enforceSSL: true });
  Validations.of(artifacts).acknowledge({ id: 'AwsSolutions-S1', reason: 'A test fixture bucket.' });
  const code = lambda.Code.fromAsset(fakeApiAsset());
  const gate = lambda.Function.fromFunctionArn(stack, 'Gate', 'arn:aws:lambda:us-east-1:123456789012:function:ceap-test-gate');
  const bus = new events.EventBus(stack, 'Bus', { eventBusName: 'ceap-test' });
  new UnderstandModels(stack, 'Models', {
    config: testConfig, key, table, artifacts, bus, gate, catchUpCode: code, removalPolicy: RemovalPolicy.DESTROY,
    apiFunctionArn: 'arn:aws:lambda:us-east-1:123456789012:function:ceap-test-api', heavyQueryArn: 'arn:aws:lambda:us-east-1:123456789012:function:ceap-test-heavy-query',
  });
  const definition = buildUnderstandDefinition(testConfig, { table, artifacts }, fns);
  return { template: Template.fromStack(stack), states: definition.States as Record<string, State> };
}

const { template, states } = build();
const expr = (s: string) => jsonata(s.replace(/^\{%\s*/, '').replace(/\s*%\}$/, ''));

function allStates(root: Record<string, State>): Record<string, State> {
  const out: Record<string, State> = {};
  for (const [name, s] of Object.entries(root)) {
    out[name] = s;
    for (const b of s.Branches ?? []) Object.assign(out, allStates(b.States));
    if (s.ItemProcessor) Object.assign(out, allStates(s.ItemProcessor.States));
  }
  return out;
}
const every = allStates(states);

test('the bound states carry the names flows.go binds', () => {
  const flows = readFileSync(join(__dirname, '../../services/internal/models/pipeline/flows.go'), 'utf8');
  const line = /var UnderstandStates = \[\]string\{([^}]*)\}/.exec(flows);
  expect(line?.[1].split(',').map((s) => s.trim().replace(/"/g, ''))).toEqual(UNDERSTAND_STATES);
  for (const name of UNDERSTAND_STATES) expect(states[name]).toBeDefined();
});

test('every state names a next state that exists', () => {
  for (const [name, s] of Object.entries(every)) {
    for (const next of [s.Next, s.Default, ...(s.Choices ?? []).map((c: State) => c.Next), ...(s.Catch ?? []).map((c: State) => c.Next)].filter(Boolean)) {
      expect({ name, next, found: next in every }).toEqual({ name, next, found: true });
    }
    expect(Boolean(s.Next) || Boolean(s.End) || ['Choice', 'Succeed', 'Fail'].includes(s.Type)).toBe(true);
  }
});

test('the gate reserves one run per Glue job and each run spends its own reservation', async () => {
  const items = await expr(states.GateFinders.Items).evaluate({}, { pick: { profiles: true, rows: 9, cells: 3, run: ['forecast'] } });
  expect(items).toEqual([{ name: 'profiles', rows: 9 }, { name: 'find-forecast', rows: 3 }]);
  const four = await expr(states.GateFinders.Items).evaluate({}, { pick: { profiles: false, cells: 3, run: FINDERS } });
  expect(four.map((x: State) => x.name)).toEqual(FINDERS.map((f) => `find-${f}`));
  const reserve = states.GateFinders.ItemProcessor.States.ReserveFinder;
  expect(reserve.Arguments.FunctionName).toBe('gate');
  expect(reserve.Arguments.Payload.step).toBe('{% $states.input.name %}');
  const reservations = [{ name: 'profiles', reservation: 'r1' }, { name: 'find-anomalies', reservation: 'r2' }];
  for (const [state, want] of [['BuildProfiles', 'r1'], ['RunAnomalies', 'r2']]) {
    const args = every[state].Arguments.Arguments;
    expect(await expr(args['--reservation']).evaluate({}, { reservations })).toBe(want);
    expect(args['--dataset_id']).toBe('{% $dataset %}');
  }
  expect(states.GateFinders.Catch[0]).toEqual({ ErrorEquals: ['BudgetRefused'], Next: 'Refused' });
});

test('a family whose customers are not its story table gets their profiles under their own reservation', async () => {
  const familyProfile = { dataset: 'telco_subscribers', version: 1, rows: 5000, plan: { kind: 'customer', key: 'subscriber_id' } };
  const items = await expr(states.GateFinders.Items).evaluate({}, { pick: { profiles: false, cells: 3, run: ['forecast'], familyProfile } });
  expect(items).toEqual([{ name: 'family-profiles', job: 'profiles', rows: 5000 }, { name: 'find-forecast', rows: 3 }]);
  const job = states.GateFinders.ItemProcessor.States.ReserveFinder.Arguments.Payload.job;
  expect(await expr(job).evaluate({}, { states: { input: items[0] } })).toBe('ceap-test-profiles');
  expect(await expr(job).evaluate({}, { states: { input: items[1] } })).toBe('ceap-test-find-forecast');
  expect(states.NeedsProfiles.Default).toBe('NeedsFamilyProfiles');
  expect(states.BuildProfiles.Next).toBe('NeedsFamilyProfiles');
  const build = states.BuildFamilyProfiles;
  expect(build.Arguments.JobName).toBe('ceap-test-profiles');
  const args = build.Arguments.Arguments;
  const input = { pick: { familyProfile }, reservations: [{ name: 'family-profiles', reservation: 'r9' }] };
  expect(await expr(args['--dataset_id']).evaluate({}, input)).toBe('telco_subscribers');
  expect(await expr(args['--dataset_version']).evaluate({}, input)).toBe('1');
  expect(await expr(args['--reservation']).evaluate({}, input)).toBe('r9');
  expect(JSON.parse(await expr(args['--plan']).evaluate({}, input)).key).toBe('subscriber_id');
  expect(args['--personal_key']).toBe('true');
  expect(build.Next).toBe('RunFinders');
  expect(states.RecordFamilyProfilesFailed.Next).toBe('RunFinders');
});

test('a failed finder is recorded and the other finders still run', () => {
  expect(states.RunFinders.Type).toBe('Parallel');
  expect(states.RunFinders.Branches).toHaveLength(4);
  for (const f of FINDERS) {
    const cap = f.charAt(0).toUpperCase() + f.slice(1);
    const run = every[`Run${cap}`];
    expect(run.Arguments.JobName).toBe(`ceap-test-find-${f}`);
    expect(run.Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: `Record${cap}Failed` })]);
    expect(every[`Record${cap}Failed`].Catch[0].Next).toBe(`${cap}Failed`);
    expect(every[`Record${cap}Failed`].Arguments.Item).toContain("'failed'");
  }
});

test('the run starts from a CubeReady event or the catch-up and falls back to the dataset as family', async () => {
  const on = (input: State) => ({ states: { input } });
  const family = expr(states.ReadInput.Assign.family);
  expect(await family.evaluate({}, on({ detail: { dataset: 'tlc_yellow', family: '' } }))).toBe('tlc_yellow');
  expect(await family.evaluate({}, on({ detail: { dataset: 'nyc_yellow', family: 'nyc' } }))).toBe('nyc');
  const catchUp = expr(states.ReadInput.Assign.catchUp);
  expect(await catchUp.evaluate({}, on({ detail: {}, catchUp: true }))).toBe(true);
  expect(await catchUp.evaluate({}, on({ 'detail-type': 'CubeReady', detail: {} }))).toBe(false);
});

test('a replayed CubeReady claims the same family, version and cube run and stops at AlreadyRun', async () => {
  const on = (input: State) => ({ states: { input } });
  expect(await expr(states.ReadInput.Assign.cubeRunId).evaluate({}, on({ detail: { cubeRunId: 'jr_1' } }))).toBe('jr_1');
  expect(await expr(states.ReadInput.Assign.cubeRunId).evaluate({}, on({ detail: {}, catchUp: true }))).toBe('');
  expect(states.ReadInput.Next).toBe('FromCube');
  expect(await expr(states.FromCube.Choices[0].Condition).evaluate({}, { cubeRunId: '' })).toBe(false);
  expect(states.FromCube.Default).toBe('ReadOwnerUnit');
  const claim = states.ClaimCube;
  expect(claim.Arguments.ConditionExpression).toBe('attribute_not_exists(pk)');
  const item = await expr(claim.Arguments.Item).evaluate({}, { family: 'nyc', dataset: 'nyc_yellow', version: 2, cubeRunId: 'jr_1', runId: 'x', states: { context: { State: { EnteredTime: 't' } } } });
  expect(item.pk.S).toBe(CUBE_CLAIM_PK);
  expect(item.sk.S).toBe('nyc#nyc_yellow#000002#jr_1');
  expect(claim.Catch[0]).toEqual({ ErrorEquals: ['DynamoDB.ConditionalCheckFailedException'], Next: 'AlreadyRun' });
  expect(states.AlreadyRun.Type).toBe('Succeed');
});

test('a run the catch-up started starts the next version as it ends', () => {
  expect(states.PickNext.Choices[0].Next).toBe('StartNext');
  expect(states.StartNext.Arguments).toEqual(expect.objectContaining({ FunctionName: 'catchup', InvocationType: 'Event' }));
  expect(states.StartNextAfterFailure.Arguments.InvocationType).toBe('Event');
  expect(states.RecordFailure.Arguments.Item).toContain("'machine'");
});

test('ideas are checked four at a time and their verdicts loaded through the hypotheses job', () => {
  expect(states.CheckHypotheses.MaxConcurrency).toBe(4);
  expect(states.CheckHypotheses.ItemProcessor.States.RunCheck.Arguments.FunctionName).toBe('heavy');
  expect(states.CheckHypotheses.Next).toBe('ReviewHypotheses');
  expect(states.ReviewHypotheses.Next).toBe('WriteHypotheses');
  expect(states.ReviewHypotheses.Catch[0].Next).toBe('WriteHypotheses');
  expect(states.ReviewHypotheses.Arguments.Payload).toContain('reviewHypotheses');
  expect(states.WriteHypotheses.Next).toBe('GateHypotheses');
  expect(states.GateHypotheses.Next).toBe('LoadHypotheses');
  expect(states.WriteHypotheses.Arguments.Key).toContain("'hypotheses/' & $dataset");
  expect(states.LoadHypotheses.Arguments.JobName).toBe('ceap-test-hypotheses');
  expect(states.LoadHypotheses.Next).toBe('ProposeActions');
});

test('an unset entity or label reaches the anomaly finder as a dash, because Glue drops empty arguments', async () => {
  const args = every.RunAnomalies.Arguments.Arguments;
  expect(await expr(args['--label_column']).evaluate({}, { pick: { entity: 'zone', label: '' } })).toBe('-');
  expect(await expr(args['--label_value']).evaluate({}, { pick: {} })).toBe('-');
  expect(await expr(args['--entity_column']).evaluate({}, { pick: { entity: 'card' } })).toBe('card');
});

test('the hypotheses judge counts novel held ideas against a bar of 3', async () => {
  const verdicts = [{ verdict: 'held', novel: true }, { verdict: 'held', novel: false }, { verdict: 'did_not_hold', novel: true }, { verdict: 'held', novel: true }];
  const body = await expr(states.WriteHypotheses.Arguments.Body).evaluate({}, { verdicts, analyst: { costUsd: 0.05 } });
  expect(body.judge).toEqual({ name: 'novel_held', value: 2, bar: 3, passed: false });
  expect(body.items).toHaveLength(4);
});

test('a skipped finder gets one run record with its reason', async () => {
  const item = states.RecordSkips.ItemProcessor.States.RecordSkip;
  expect(states.RecordSkips.Items).toBe('{% $pick.notRun %}');
  expect(item.End).toBe(true);
  const run = { input: { finder: 'forecast', reason: 'No forecast: this data has no time column.' }, context: { State: { EnteredTime: '2026-12-19T04:00:00Z' } } };
  const put = await expr(item.Arguments.Item).evaluate({}, { dataset: 'ibm_telco_churn', version: 1, runId: 'r1', states: run });
  expect(put.pk.S).toBe('MODELRUN#ibm_telco_churn');
  expect(put.sk.S).toBe('VERSION#000001#forecast#r1');
  expect(JSON.parse(put.body.S)).toEqual(expect.objectContaining({ finder: 'forecast', state: 'skipped', skip: 'No forecast: this data has no time column.', version: 1 }));
});

test('CubeReady on the stage bus starts the machine, and the catch-up runs daily at 04:00 UTC and at deploy', () => {
  template.hasResourceProperties('AWS::Events::Rule', { Name: 'ceap-test-cube-ready', EventPattern: { source: ['ceap'], 'detail-type': ['CubeReady'] } });
  template.hasResourceProperties('AWS::Events::Rule', { Name: 'ceap-test-catch-up-daily', ScheduleExpression: 'cron(0 4 * * ? *)' });
  template.hasResourceProperties('AWS::StepFunctions::StateMachine', { StateMachineName: 'ceap-test-understand-with-models' });
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-catch-up',
    Environment: { Variables: Match.objectLike({ CEAP_UNDERSTAND_MACHINE: Match.stringLikeRegexp('understand-with-models$'), CEAP_INGEST_MACHINE: Match.stringLikeRegexp('ceap-test-ingest$') }) },
  });
  expect(Object.keys(template.findResources('Custom::Trigger'))).toHaveLength(1);
});

test('the machine may start only the six finder jobs and write only run records and hypotheses', () => {
  const policies = JSON.stringify(template.findResources('AWS::IAM::Policy'));
  for (const job of ['profiles', 'find-forecast', 'find-segments', 'find-anomalies', 'find-changes', 'hypotheses']) expect(policies).toContain(`job/ceap-test-${job}`);
  expect(policies).toContain('MODELRUN#*');
  expect(policies).toContain('/hypotheses/*');
  expect(policies).not.toContain('"dynamodb:*"');
});

test('the machine, the catch-up and its deploy trigger pass the AwsSolutions checks', () => {
  const app = newCheckedApp();
  build(app);
  expectNagClean(app);
});
