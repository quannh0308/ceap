import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const template = Template.fromStack(buildStacks(new App()).control);

type Statement = { Action: string | string[]; Resource: unknown; Condition?: Record<string, Record<string, unknown>> };

function findAgentStatements(): Statement[] {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: Match.stringLikeRegexp('^ceap-test-agent-') } });
  const [roleId] = Object.keys(roles);
  return Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement);
}

test('the agent runs from its own queue with a dead-letter queue', () => {
  template.hasResourceProperties('AWS::SQS::Queue', { QueueName: 'ceap-test-agent', VisibilityTimeout: 360, RedrivePolicy: { maxReceiveCount: 2, deadLetterTargetArn: Match.anyValue() } });
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-agent', Timeout: 180,
    Environment: { Variables: Match.objectLike({ CEAP_ROLE: 'agent', AGENT_BUDGET_USD: '0.25' }) },
  });
});

test('failed runs and attention events reach the agent queue', () => {
  template.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-agent-run-failed',
    EventPattern: { source: ['aws.states'], detail: { status: ['FAILED', 'TIMED_OUT', 'ABORTED'], stateMachineArn: Match.anyValue() } },
  });
  template.hasResourceProperties('AWS::Events::Rule', {
    Name: 'ceap-test-agent-attention', EventPattern: { source: ['ceap'], 'detail-type': Match.arrayWith(['ConnectionDisabled', 'InstallFailed']) },
  });
});

test('the agent writes only its own items and cannot start runs', () => {
  const statements = findAgentStatements();
  const writes = statements.filter((s) => [s.Action].flat().some((a) => a === 'dynamodb:PutItem' || a === 'dynamodb:UpdateItem'));
  expect(writes).toHaveLength(2);
  expect(writes[0].Condition?.['ForAllValues:StringEquals']['dynamodb:LeadingKeys']).toEqual(['PROPOSAL#test', 'AGENTBUDGET#test', 'AUDIT#test']);
  expect(writes[1].Action).toBe('dynamodb:PutItem');
  expect(writes[1].Condition?.['ForAllValues:StringLike']['dynamodb:LeadingKeys']).toEqual(['AUDITIDX#*']);
  const actions = statements.flatMap((s) => [s.Action].flat());
  for (const banned of ['states:StartExecution', 'events:PutEvents', 'dynamodb:DeleteItem', 'secretsmanager:GetSecretValue', 'lambda:InvokeFunction']) {
    expect(actions).not.toContain(banned);
  }
  expect(actions).toContain('bedrock:InvokeModel');
});
