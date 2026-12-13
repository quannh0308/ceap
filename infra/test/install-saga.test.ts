import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { FORWARD, buildSagaDefinition } from '../lib/install-saga';
import { buildStacks } from './helpers';

type State = { Type: string; Next?: string; Default?: string; Arguments?: { Payload?: string }; Catch?: { Next: string }[]; Choices?: { Next: string }[] };
const states = (buildSagaDefinition('fn') as { States: Record<string, State> }).States;

function stepOf(name: string): string {
  const m = /'step': '([a-zA-Z]+)'/.exec(states[name].Arguments?.Payload ?? '');
  return m ? m[1] : '';
}

function nextOf(s: State): string | undefined {
  return s.Type === 'Choice' ? s.Choices?.[0].Next : s.Next;
}

function walkFailure(from: string): string[] {
  const steps: string[] = [];
  let at: string | undefined = from;
  for (let guard = 0; at && guard < 20; guard++) {
    const s: State = states[at];
    if (s.Type === 'Fail') return [...steps, 'Fail'];
    if (s.Type === 'Task') steps.push(stepOf(at));
    at = nextOf(s);
  }
  return steps;
}

test('a failure at each step runs the undo steps in reverse order, then marks the install failed', () => {
  const expected: Record<string, string[]> = {
    record: ['deleteRecord', 'markFailed', 'Fail'],
    createStack: ['deleteStack', 'checkStackGone', 'deleteRecord', 'markFailed', 'Fail'],
    putSecrets: ['deleteSecrets', 'deleteStack', 'checkStackGone', 'deleteRecord', 'markFailed', 'Fail'],
    markInstalled: ['deleteSecrets', 'deleteStack', 'checkStackGone', 'deleteRecord', 'markFailed', 'Fail'],
  };
  for (const f of FORWARD) {
    const target = states[f.state].Catch?.[0].Next ?? '';
    expect(walkFailure(target)).toEqual(expected[f.step]);
  }
});

test('a failed stack and a failed stack check also undo from the stack', () => {
  expect(states.StackReady.Default).toBe('StackFailed');
  expect(states.StackFailed.Next).toBe('DeleteStack');
  expect(states.CheckStack.Catch?.[0].Next).toBe('DeleteStack');
});

test('a failing undo step still goes on to the next undo step', () => {
  for (const name of ['DeleteSecrets', 'DeleteStack', 'DeleteRecord']) {
    expect(states[name].Catch?.[0].Next).toBe(states[name].Next);
  }
});

test('the happy path records, creates, waits, stores secrets and marks installed', () => {
  expect(['Record', 'CreateStack', 'CheckStack', 'PutSecrets', 'MarkInstalled'].map(stepOf)).toEqual(['record', 'createStack', 'checkStack', 'putSecrets', 'markInstalled']);
  expect(states.MarkInstalled.Next).toBe('Installed');
});

test('the control stack has the install machine with tracing, and the API may start it', () => {
  const template = Template.fromStack(buildStacks(new App()).control);
  template.hasResourceProperties('AWS::StepFunctions::StateMachine', { StateMachineName: 'ceap-test-install', TracingConfiguration: { Enabled: true } });
  template.hasResourceProperties('AWS::Lambda::Function', { FunctionName: 'ceap-test-installer', TracingConfig: { Mode: 'Active' } });
  const api = Object.values(template.findResources('AWS::Lambda::Function')).find((f) => f.Properties.FunctionName === 'ceap-test-api');
  expect(Object.keys(api?.Properties.Environment.Variables)).toContain('CEAP_INSTALL_MACHINE');
});
