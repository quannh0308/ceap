import { App } from 'aws-cdk-lib';
import { buildApp } from '../lib/app';
import { fakeApiAsset } from './helpers';

test('the app builds web, foundation, data, control and ml in that order', () => {
  const app = new App({ context: { stage: 'example', apiAsset: fakeApiAsset(), mcpAsset: fakeApiAsset(), proposerAsset: fakeApiAsset(), arbiterAsset: fakeApiAsset(), executorAsset: fakeApiAsset(), scorerAsset: fakeApiAsset(), appsAsset: fakeApiAsset(), webDist: fakeApiAsset(), version: 'abc1234' } });
  const assembly = buildApp(app).synth();
  const names = assembly.stacks.map((s) => s.stackName);
  expect(names).toEqual(['ceap-example-web', 'ceap-example-foundation', 'ceap-example-data', 'ceap-example-control', 'ceap-example-ml']);
  expect(assembly.getStackByName('ceap-example-control').dependencies.map((d) => d.id)).toContain(
    'ceap-example-data',
  );
});
