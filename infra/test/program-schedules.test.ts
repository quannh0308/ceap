import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

function findRoleStatements(prefix: string): { Action: string | string[]; Resource: unknown; Condition?: unknown }[] {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: Match.stringLikeRegexp(prefix) } });
  const [roleId] = Object.keys(roles);
  return [...Object.values(template.findResources('AWS::IAM::Policy')), ...Object.values(template.findResources('AWS::IAM::ManagedPolicy'))]
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test('the program schedule role may only invoke the api Lambda', () => {
  template.hasResourceProperties('AWS::IAM::Role', {
    RoleName: Match.stringLikeRegexp('^ceap-test-program-scheduler-'),
    AssumeRolePolicyDocument: { Statement: [Match.objectLike({ Principal: { Service: 'scheduler.amazonaws.com' } })] },
  });
  const statements = findRoleStatements('^ceap-test-program-scheduler-');
  expect(statements.map((s) => s.Action)).toEqual(['lambda:InvokeFunction']);
  expect(JSON.stringify(statements[0].Resource)).toMatch(/function:ceap-test-api"/);
});

test('the api Lambda manages only program schedules and passes the program role only to Scheduler', () => {
  const statements = findRoleStatements('^ceap-test-api-');
  const schedule = statements.find((s) => JSON.stringify(s.Resource).includes('ceap-test-program-'));
  expect([schedule?.Action].flat().sort()).toEqual(['scheduler:CreateSchedule', 'scheduler:DeleteSchedule', 'scheduler:UpdateSchedule']);
  const pass = statements.find((s) => s.Action === 'iam:PassRole' && JSON.stringify(s.Resource).includes('ProgramSchedules'));
  expect(pass?.Condition).toEqual({ StringEquals: { 'iam:PassedToService': 'scheduler.amazonaws.com' } });
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_PROGRAM_SCHEDULE_ROLE_ARN: Match.anyValue(), CEAP_API_FUNCTION_ARN: Match.anyValue() }) },
  });
});
