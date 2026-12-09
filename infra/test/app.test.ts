import { App } from 'aws-cdk-lib';
import { buildApp } from '../lib/app';

test('the app builds the stage stacks from the stage config', () => {
  const assembly = buildApp(new App({ context: { stage: 'example' } })).synth();
  expect(assembly.stacks.map((s) => s.stackName)).toEqual(['ceap-example-foundation']);
});
