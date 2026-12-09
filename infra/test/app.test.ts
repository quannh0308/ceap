import { App } from 'aws-cdk-lib';
import { buildApp } from '../lib/app';

test('the app synthesizes', () => {
  const assembly = buildApp(new App()).synth();
  expect(assembly.stacks).toEqual([]);
});
