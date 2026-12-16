import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

test('the API and MCP logs count shadow refusals per operation', () => {
  const filters = Object.values(control.findResources('AWS::Logs::MetricFilter'));
  const shadow = filters.filter((f) => f.Properties.FilterPattern === '{ $.msg = "access_denied_shadow" }');
  expect(shadow).toHaveLength(2);
  for (const f of shadow) {
    expect(f.Properties.MetricTransformations).toEqual([
      { MetricNamespace: 'ceap-test/access', MetricName: 'ShadowRefusals', MetricValue: '1', Dimensions: [{ Key: 'operation', Value: '$.operation' }] },
    ]);
  }
});

test('the API role reads metric data, which takes no resource', () => {
  const policies = [...Object.values(control.findResources('AWS::IAM::Policy')), ...Object.values(control.findResources('AWS::IAM::ManagedPolicy'))];
  const reads = policies.flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[])
    .filter((s) => [s.Action].flat().includes('cloudwatch:GetMetricData'));
  expect(reads).toHaveLength(1);
  expect(reads[0].Action).toEqual('cloudwatch:GetMetricData');
  expect(reads[0].Resource).toEqual('*');
});
