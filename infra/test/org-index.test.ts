import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { ORG_ROUTES, UNIT_INDEX } from '../lib/control-stack';
import { buildStacks } from './helpers';

const control = Template.fromStack(buildStacks(new App()).control);

test('the state table has gsi2 keyed by gsi2pk and gsi2sk, so one query lists the objects of a unit', () => {
  const table = Object.values(control.findResources('AWS::DynamoDB::GlobalTable'))[0];
  const indexes = table.Properties.GlobalSecondaryIndexes as { IndexName: string; KeySchema: unknown; Projection: unknown }[];
  expect(indexes.map((i) => i.IndexName)).toEqual(['gsi1', UNIT_INDEX]);
  expect(indexes[1]).toEqual({
    IndexName: 'gsi2',
    KeySchema: [{ AttributeName: 'gsi2pk', KeyType: 'HASH' }, { AttributeName: 'gsi2sk', KeyType: 'RANGE' }],
    Projection: { ProjectionType: 'ALL' },
  });
});

test('every org route sits behind the JWT authorizer', () => {
  for (const [path, method] of ORG_ROUTES) {
    control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: `${method} ${path}`, AuthorizationType: 'JWT' });
  }
  expect(ORG_ROUTES).toHaveLength(23);
});
