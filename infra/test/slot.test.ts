import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { listStageApps } from '../lib/slot-role';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());
const data = Template.fromStack(stacks.data);

type Statement = { Effect: string; Action: string | string[]; Resource: unknown; Condition?: Record<string, Record<string, unknown>>; Sid?: string };

function slotStatements(): Statement[] {
  const roles = data.findResources('AWS::IAM::Role');
  const logical = Object.keys(roles).find((k) => String(roles[k].Properties.RoleName).startsWith('ceap-test-slot-'));
  expect(logical).toBeDefined();
  const policies = data.findResources('AWS::IAM::Policy');
  return Object.values(policies)
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(String(logical)))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const actions = (s: Statement) => (Array.isArray(s.Action) ? s.Action : [s.Action]);
const text = (v: unknown) => JSON.stringify(v);

test('the slot role allows no landing, models or CEAP lake read, and denies each one', () => {
  const statements = slotStatements();
  const allows = statements.filter((s) => s.Effect === 'Allow');
  for (const s of allows) {
    expect(text(s.Resource)).not.toMatch(/uploads\/|imports\/|"\/models\/\*"|\/models\/\*"/);
    expect(actions(s)).not.toContain('s3tables:*');
  }
  const tableAllows = allows.filter((s) => actions(s).some((a) => a.startsWith('s3tables:')));
  expect(tableAllows.length).toBeGreaterThan(0);
  for (const s of tableAllows) {
    expect(text(s.Resource)).toContain('bucket/ceap-test-slot');
    expect(text(s.Resource)).not.toContain('TableBucket');
  }
  const catalog = allows.find((s) => s.Sid === 'SlotCatalog');
  expect(text(catalog?.Resource)).toContain('s3tablescatalog/ceap-test-slot/ceap_slot');
  expect(text(catalog?.Resource)).not.toContain('ceap-test-tables');
  const denied = statements.filter((s) => s.Effect === 'Deny').map((s) => s.Sid);
  expect(denied).toEqual(expect.arrayContaining(['DenyLanding', 'DenyModels', 'DenyLakeTables', 'DenyLakeCatalog', 'DenyPersonal']));
  const lake = statements.find((s) => s.Sid === 'DenyLakeTables');
  expect(lake?.Condition).toBeUndefined();
  expect(actions(lake as Statement)).toEqual(['s3tables:*']);
  expect(text(statements.find((s) => s.Sid === 'SlotModels')?.Resource)).toContain('/slot-models/*');
});

test('the slot job runs one slot at a time in the slot connection, with no package install', () => {
  const jobs = data.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-slot' } });
  const job = Object.values(jobs)[0];
  expect(job.Properties.Connections).toEqual({ Connections: ['ceap-test-slot'] });
  expect(job.Properties.ExecutionProperty).toEqual({ MaxConcurrentRuns: 1 });
  expect(job.Properties.DefaultArguments['--additional-python-modules']).toBeUndefined();
  expect(text(job.Properties.Role)).toContain('SlotRole');
  data.hasResourceProperties('AWS::Glue::Connection', { ConnectionInput: { Name: 'ceap-test-slot', ConnectionType: 'NETWORK' } });
});

test('the slot subnet has no route out: no internet or NAT gateway, endpoints only', () => {
  for (const kind of ['AWS::EC2::InternetGateway', 'AWS::EC2::NatGateway', 'AWS::EC2::EgressOnlyInternetGateway']) {
    data.resourceCountIs(kind, 0);
  }
  for (const r of Object.values(data.findResources('AWS::EC2::Route'))) {
    expect(r.Properties.DestinationCidrBlock).not.toBe('0.0.0.0/0');
  }
  const subnets = Object.values(data.findResources('AWS::EC2::Subnet'));
  expect(subnets.every((s) => s.Properties.MapPublicIpOnLaunch === false)).toBe(true);
  const endpoints = Object.values(data.findResources('AWS::EC2::VPCEndpoint')).map((e) => text(e.Properties.ServiceName));
  for (const service of ['.s3"', '.glue"', '.logs"', '.s3tables"', '.lakeformation"', '.sts"']) {
    expect(endpoints.some((n) => n.includes(service))).toBe(true);
  }
  expect(endpoints).toHaveLength(6);
});

type SlotState = { Resource?: string; Arguments?: Record<string, unknown>; Catch?: { Next: string }[]; Next?: string };

function slotMachine(): { StartAt: string; States: Record<string, SlotState> } {
  const machines = Template.fromStack(stacks.data).findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-slotrun' } });
  const raw = Object.values(machines)[0].Properties.DefinitionString;
  return JSON.parse(typeof raw === 'string' ? raw : (raw['Fn::Join'][1] as unknown[]).map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

test('the slot workflow gates each Glue step, runs the app with the slot job, and drops the run tables on every path', () => {
  const states = slotMachine().States;
  const glue = Object.entries(states).filter(([, s]) => String(s.Resource).includes('glue:startJobRun'));
  expect(glue.map(([n]) => n).sort()).toEqual(['AppRun', 'InputRun', 'JudgeRun']);
  for (const [name, s] of glue) {
    const args = s.Arguments?.Arguments as Record<string, string>;
    expect([name, args['--unit']]).toEqual([name, '{% $unit %}']);
    expect(states[`Gate${name.replace('Run', '')}`]).toBeDefined();
    expect(s.Catch?.[0].Next).toBe('SlotFailed');
  }
  expect(states.AppRun.Arguments?.JobName).toBe('ceap-test-slot');
  expect(states.InputRun.Arguments?.JobName).toBe('ceap-test-brain');
  expect((states.InputRun.Arguments?.Arguments as Record<string, string>)['--step']).toBe('slot-input');
  expect(states.JudgeRun.Next).toBe('ListRunTables');
  expect(states.SlotFailed.Next).toBe('ListRunTables');
  expect(String(states.ListRunTables.Resource)).toContain('s3tables:listTables');
});

test('one slot run holds the stage at a time, and a second is refused before any spend', () => {
  const def = slotMachine();
  const states = def.States;
  expect(def.StartAt).toBe('ReadRun');
  expect(states.ReadRun.Next).toBe('ClaimSlot');
  expect(JSON.stringify(states.ClaimSlot)).toContain('attribute_not_exists(pk) OR expiresAt < :now');
  expect(states.ClaimSlot.Catch?.[0].Next).toBe('SlotBusy');
  expect(states.DropEach.Next).toBe('ReleaseSlot');
});

test('every stage app in the catalog ships its code to the slot job', () => {
  const apps = listStageApps();
  expect(apps.map((a) => a.id)).toEqual(['features-sql', 'fraud-check-features', 'logistic-model', 'slot-probe']);
  expect(apps.find((a) => a.id === 'logistic-model')?.entries).toEqual({ model: 'model/job.py' });
});
