import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

interface State {
  Type: string;
  Next?: string;
  Catch?: { ErrorEquals: string[]; Next: string }[];
  Arguments?: Record<string, unknown>;
  Retry?: { ErrorEquals: string[]; MaxAttempts?: number; MaxDelaySeconds?: number }[];
}

function readDefinition(): { States: Record<string, State>; StartAt: string } {
  const machines = control.findResources('AWS::StepFunctions::StateMachine', { Properties: { StateMachineName: 'ceap-test-checks' } });
  const parts = Object.values(machines)[0].Properties.DefinitionString['Fn::Join'][1] as unknown[];
  return JSON.parse(parts.map((p) => (typeof p === 'string' ? p : 'REF')).join(''));
}

const definition = readDefinition();

test('the checks workflow clears the old note, runs checks and anomaly, then refreshes the home', () => {
  expect(definition.StartAt).toBe('ReadInput');
  expect(definition.States.ReadOwnerUnit.Next).toBe('ReadRows');
  expect(definition.States.ReadRows.Next).toBe('ClearSkipped');
  expect(definition.States.ClearSkipped.Next).toBe('GateChecks');
  expect(definition.States.RunChecks.Next).toBe('GateAnomaly');
  expect(definition.States.RunAnomaly.Next).toBe('RefreshHome');
  expect(definition.States.RefreshHome.Arguments?.Payload).toContain('refreshHome');
  expect(definition.States.RefreshHome.Next).toBe('Done');
  expect(definition.States.RunChecks.Arguments?.JobName).toBe('ceap-test-checks');
  expect(definition.States.RunAnomaly.Arguments?.JobName).toBe('ceap-test-anomaly');
});

test.each(['RunChecks', 'RunAnomaly'])('%s waits up to about 2 hours while Glue has no free run', (name) => {
  const retry = definition.States[name].Retry?.find((r) => r.ErrorEquals.includes('Glue.ConcurrentRunsExceededException'));
  expect(retry).toEqual(expect.objectContaining({ MaxAttempts: 20, MaxDelaySeconds: 600 }));
});

test.each([
  ['RunChecks', 'RecordChecksSkipped', 'GateAnomaly'],
  ['RunAnomaly', 'RecordAnomalySkipped', 'RefreshHome'],
])('when %s fails for good, %s writes why and goes on', (name, record, next) => {
  expect(definition.States[name].Catch).toEqual([expect.objectContaining({ ErrorEquals: ['States.ALL'], Next: record })]);
  expect(JSON.stringify(definition.States[record].Arguments)).toContain('SET checksSkipped = :r');
  expect(definition.States[record].Next).toBe(next);
});

test('the API may start the checks workflow and knows its ARN', () => {
  control.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-api',
    Environment: { Variables: Match.objectLike({ CEAP_CHECKS_STATE_MACHINE: Match.stringLikeRegexp('stateMachine:ceap-test-checks$') }) },
  });
  control.hasResourceProperties('AWS::IAM::ManagedPolicy', {
    ManagedPolicyName: 'ceap-test-api-imports',
    PolicyDocument: {
      Statement: Match.arrayWith([
        Match.objectLike({ Action: 'states:StartExecution', Resource: Match.arrayWith([Match.stringLikeRegexp('stateMachine:ceap-test-checks$')]) }),
      ]),
    },
  });
});
