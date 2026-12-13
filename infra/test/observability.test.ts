import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { synthAppTemplate, listLambdaApps } from '../lib/app-stack';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());

type Resource = { Type: string; Properties: Record<string, unknown> };

function listFunctions(template: Template): Record<string, Resource> {
  return template.findResources('AWS::Lambda::Function') as Record<string, Resource>;
}

test('every CEAP function in the control stack has X-Ray active tracing', () => {
  const fns = Object.values(listFunctions(Template.fromStack(stacks.control)))
    .filter((f) => String(f.Properties.FunctionName ?? '').startsWith('ceap-test-'));
  expect(fns.length).toBeGreaterThanOrEqual(8);
  for (const fn of fns) expect(fn.Properties.TracingConfig).toEqual({ Mode: 'Active' });
});

test('every state machine has tracing on', () => {
  for (const stack of [stacks.control, stacks.ml]) {
    const machines = Object.values(Template.fromStack(stack).findResources('AWS::StepFunctions::StateMachine'));
    expect(machines.length).toBeGreaterThan(0);
    for (const sm of machines) expect(sm.Properties.TracingConfiguration).toEqual({ Enabled: true });
  }
});

test('first-party app functions trace too', () => {
  const [first] = listLambdaApps();
  const fns = Object.values((synthAppTemplate('test', first) as { Resources: Record<string, Resource> }).Resources)
    .filter((r) => r.Type === 'AWS::Lambda::Function');
  expect(fns.length).toBe(1);
  expect(fns[0].Properties.TracingConfig).toEqual({ Mode: 'Active' });
});

test('the stage has one dashboard with services, API, queue and app call widgets', () => {
  const dashboards = Template.fromStack(stacks.control).findResources('AWS::CloudWatch::Dashboard');
  expect(Object.keys(dashboards)).toHaveLength(1);
  const [dash] = Object.values(dashboards);
  expect(dash.Properties.DashboardName).toBe('ceap-test');
  const body = JSON.stringify(dash.Properties.DashboardBody);
  for (const title of ['Errors per service', 'p95 latency per service', 'API requests and errors', 'Work queue depth and DLQ size', 'App call outcomes']) {
    expect(body).toContain(title);
  }
  expect(body).toContain('p95');
});
