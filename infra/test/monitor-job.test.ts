import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { QUIET_SECONDS } from '../lib/monitor-job';
import { buildStacks } from './helpers';

let control: Template;
let data: Template;

beforeAll(() => {
  const stacks = buildStacks(new App());
  control = Template.fromStack(stacks.control);
  data = Template.fromStack(stacks.data);
});

function definitionOf(name: string): { States: Record<string, Record<string, unknown>>; StartAt: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: name } });
  const raw = Object.values(machines)[0].Properties.DefinitionString;
  const text = typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join('');
  return JSON.parse(text);
}

test('the ingest sends DatasetReady to the CEAP bus right after MarkReady', () => {
  const def = definitionOf('ceap-test-ingest');
  expect(def.States.MarkReady.Next).toBe('SendDatasetReady');
  const send = def.States.SendDatasetReady;
  expect(JSON.stringify(send)).toContain('DatasetReady');
  expect(send.Next).toBe('ProposeSchema');
  const ingestPolicy = Object.values(control.findResources('AWS::IAM::Policy')).find((p) => JSON.stringify(p.Properties.Roles).includes('IngestStateMachineRole'));
  expect(JSON.stringify(ingestPolicy?.Properties.PolicyDocument)).toContain('events:PutEvents');
});

test('the gate waits 15 minutes and then asks the API function to check the caps', () => {
  const def = definitionOf('ceap-test-monitor-gate');
  expect(def.StartAt).toBe('ReadEvent');
  expect(def.States.MarkReady.Next).toBe('QuietTime');
  expect(JSON.stringify(def.States.MarkReady)).toContain('mark');
  expect(def.States.QuietTime.Seconds).toBe(QUIET_SECONDS);
  expect(QUIET_SECONDS).toBe(900);
  expect(JSON.stringify(def.States.CheckCapsAndStart)).toContain('monitorGate');
  control.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-dataset-ready',
    EventPattern: { source: ['ceap'], 'detail-type': ['DatasetReady'] },
  });
});

test('the monitor Glue job exists and only the API may start it', () => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-monitor',
    DefaultArguments: Match.objectLike({ '--bus_name': 'ceap-test', '--artifacts_bucket': Match.anyValue() }),
  });
  const starts = Object.values(control.findResources('AWS::IAM::Policy'))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[])
    .filter((st) => [st.Action].flat().includes('glue:StartJobRun'));
  expect(JSON.stringify(starts)).toContain('job/ceap-test-monitor');
});

test('no role and no lake grant names a shadow table', () => {
  for (const t of [control, data]) {
    const text = JSON.stringify(t.toJSON());
    expect(text).not.toMatch(/shadow_/);
  }
});

test('each health record sends ModelChecked, and the API function runs the remedy check', () => {
  const rules = control.findResources('AWS::Events::Rule', { Properties: { Name: 'ceap-test-model-checked' } });
  const rule = Object.values(rules)[0];
  expect(rule.Properties.EventPattern).toEqual({ source: ['ceap'], 'detail-type': ['ModelChecked'] });
  const target = rule.Properties.Targets[0];
  expect(target.InputTransformer.InputTemplate).toContain('"remedyCheck"');
  expect(JSON.stringify(target.InputTransformer.InputPathsMap)).toContain('$.detail.dataVersion');
  control.hasResourceProperties('AWS::Lambda::Permission', { Principal: 'events.amazonaws.com', SourceArn: { 'Fn::GetAtt': [Match.stringLikeRegexp('CheckedRule'), 'Arn'] } });
});
