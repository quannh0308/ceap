import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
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

test('every stack tags its resources with the stage, for the monthly cost check', () => {
  const app = new App({ context: { stage: 'example', apiAsset: fakeApiAsset(), mcpAsset: fakeApiAsset(), proposerAsset: fakeApiAsset(), arbiterAsset: fakeApiAsset(), executorAsset: fakeApiAsset(), scorerAsset: fakeApiAsset(), appsAsset: fakeApiAsset(), webDist: fakeApiAsset(), version: 'abc1234' } });
  const assembly = buildApp(app).synth();
  const data = Template.fromJSON(assembly.getStackByName('ceap-example-data').template);
  const foundation = Template.fromJSON(assembly.getStackByName('ceap-example-foundation').template);
  const buckets = foundation.findResources('AWS::S3::Bucket');
  expect(Object.keys(buckets).length).toBeGreaterThan(0);
  for (const b of Object.values(buckets)) {
    expect(b.Properties.Tags).toEqual(expect.arrayContaining([{ Key: 'ceap:stage', Value: 'example' }]));
  }
  const tableBuckets = Object.values(data.findResources('AWS::S3Tables::TableBucket'));
  expect(tableBuckets.length).toBeGreaterThan(0);
  for (const b of tableBuckets) {
    expect(b.Properties.Tags).toEqual(expect.arrayContaining([{ Key: 'ceap:stage', Value: 'example' }]));
  }
});

test('no function reserves concurrency, so the stages deploy on a new account whose Lambda limit is 10', () => {
  const app = new App({ context: { stage: 'example', apiAsset: fakeApiAsset(), mcpAsset: fakeApiAsset(), proposerAsset: fakeApiAsset(), arbiterAsset: fakeApiAsset(), executorAsset: fakeApiAsset(), scorerAsset: fakeApiAsset(), appsAsset: fakeApiAsset(), webDist: fakeApiAsset(), version: 'abc1234' } });
  const assembly = buildApp(app).synth();
  const fns = assembly.stacks.flatMap((s) => Object.values(Template.fromJSON(s.template).findResources('AWS::Lambda::Function')));
  expect(fns.length).toBeGreaterThan(0);
  for (const f of fns) {
    expect(f.Properties.ReservedConcurrentExecutions).toBeUndefined();
  }
});
