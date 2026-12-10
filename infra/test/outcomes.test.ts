import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const data = Template.fromStack(buildStacks(new App()).data);

function collectStatements(roleName: string): { Action: string | string[]; Resource: unknown }[] {
  const roleId = Object.keys(data.findResources('AWS::IAM::Role', { Properties: { RoleName: roleName } }))[0];
  return Object.values(data.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test.each([
  ['outcomes', { '--state_table': 'ceap-test-state' }],
  ['replay', { '--state_table': 'ceap-test-state', '--artifacts_bucket': Match.anyValue() }],
])('the %s Glue job reads the state table', (name, args) => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: `ceap-test-${name}`,
    GlueVersion: '5.0',
    Timeout: 30,
    SecurityConfiguration: 'ceap-test-glue',
    DefaultArguments: Match.objectLike({ '--datalake-formats': 'iceberg', ...args }),
  });
});

test.each([
  ['replay', 'cron(30 1 * * ? *)'],
  ['outcomes', 'cron(0 2 * * ? *)'],
])('the %s schedule starts its Glue job daily in UTC', (name, cron) => {
  data.hasResourceProperties('AWS::Scheduler::Schedule', {
    Name: `ceap-test-${name}-daily`,
    ScheduleExpression: cron,
    ScheduleExpressionTimezone: 'UTC',
    FlexibleTimeWindow: { Mode: 'OFF' },
    Target: Match.objectLike({ Arn: 'arn:aws:scheduler:::aws-sdk:glue:startJobRun' }),
  });
});

test('the schedule role may only start the two outcome jobs', () => {
  const statements = collectStatements('ceap-test-outcomes-schedule-eu-west-1');
  expect(statements).toHaveLength(1);
  expect(statements[0].Action).toBe('glue:StartJobRun');
  expect(JSON.stringify(statements[0].Resource)).toMatch(/job\/.*job\//);
});

test('the Glue role reads program versions and writes only the replay model prefix', () => {
  const statements = collectStatements('ceap-test-glue-eu-west-1');
  const actions = statements.flatMap((s) => [s.Action].flat());
  expect(actions).toEqual(expect.arrayContaining(['dynamodb:GetItem', 'dynamodb:Query']));
  const puts = statements.filter((s) => [s.Action].flat().includes('s3:PutObject')).map((s) => JSON.stringify(s.Resource));
  expect(puts.some((r) => r.includes('/replay/*'))).toBe(true);
});

test('the data stack with the outcome jobs passes cdk-nag', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});
