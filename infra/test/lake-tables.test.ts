import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { ACTIONS_COLUMNS, GAPS_COLUMNS, OUTCOMES_COLUMNS, RESULTS_COLUMNS } from '../lib/lake-tables';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const template = Template.fromStack(buildStacks(new App()).data);

function findTable(name: string): Record<string, unknown> {
  const tables = template.findResources('AWS::S3Tables::Table', { Properties: { TableName: name } });
  return Object.values(tables)[0].Properties;
}

test.each([
  ['gaps', GAPS_COLUMNS.length, [['program', 'identity'], ['run_day', 'identity']]],
  ['actions', ACTIONS_COLUMNS.length, [['program', 'identity'], ['chosen_at', 'day']]],
  ['results', RESULTS_COLUMNS.length, [['program', 'identity'], ['captured_at', 'day']]],
  ['outcomes', OUTCOMES_COLUMNS.length, [['program', 'identity'], ['run_day', 'identity']]],
])('the %s table is Iceberg in the ceap namespace with its partitions', (name, width, parts) => {
  const props = findTable(name) as {
    Namespace: string;
    OpenTableFormat: string;
    IcebergMetadata: { IcebergSchema: { SchemaFieldList: { Id: number; Name: string }[] }; IcebergPartitionSpec: { Fields: { SourceId: number; Transform: string }[] } };
  };
  expect(props.Namespace).toBe('ceap');
  expect(props.OpenTableFormat).toBe('ICEBERG');
  const fields = props.IcebergMetadata.IcebergSchema.SchemaFieldList;
  expect(fields).toHaveLength(width as number);
  const byId = new Map(fields.map((f) => [f.Id, f.Name]));
  const got = props.IcebergMetadata.IcebergPartitionSpec.Fields.map((f) => [byId.get(f.SourceId), f.Transform]);
  expect(got).toEqual(parts);
});

test('the gaps table keeps the eligibility and the reason', () => {
  const names = GAPS_COLUMNS.map(([name, type]) => `${name}:${type}`);
  expect(names).toEqual(expect.arrayContaining(['eligible:boolean', 'excluded_reason:string', 'run_day:date', 'found_at:timestamp']));
});

test('the actions table holds the expected value parts and the person key, empty on dry-run rows', () => {
  const live = ACTIONS_COLUMNS.filter(([name]) => ['p_success', 'cost', 'ev', 'person_key'].includes(name));
  expect(live).toEqual([
    ['p_success', 'double', false],
    ['cost', 'double', false],
    ['ev', 'double', false],
    ['person_key', 'string', false],
  ]);
});

test('the actions table keeps the arm, empty on dry-run rows', () => {
  expect(ACTIONS_COLUMNS.find(([name]) => name === 'arm')).toEqual(['arm', 'string', false]);
});

test('the fraud program adds the hold score and status to actions and amount and fraud to outcomes', () => {
  expect(ACTIONS_COLUMNS.slice(-2)).toEqual([['score', 'double', false], ['hold_status', 'string', false]]);
  expect(OUTCOMES_COLUMNS.slice(-2)).toEqual([['amount', 'double', false], ['fraud_confirmed', 'boolean', false]]);
});

test('a replayed answer names only its gap, so the results action id is optional', () => {
  expect(RESULTS_COLUMNS.find(([name]) => name === 'action_id')).toEqual(['action_id', 'string', false]);
});

test('the outcomes table holds one measured row per run and gap', () => {
  const names = OUTCOMES_COLUMNS.map(([name, type, required]) => `${name}:${type}:${required}`);
  expect(names).toEqual(
    expect.arrayContaining(['arm:string:true', 'success:boolean:true', 'final:boolean:true', 'replayed:boolean:true', 'closed_by:string:false', 'time_to_fix_hours:double:false', 'window_end:date:true']),
  );
});

test('an answer row has no confidence, so the results confidence is optional', () => {
  expect(RESULTS_COLUMNS.find(([name]) => name === 'confidence')).toEqual(['confidence', 'double', false]);
});

test('the results table holds the fill, its source and its confidence', () => {
  const names = RESULTS_COLUMNS.map(([name, type]) => `${name}:${type}`);
  expect(names).toEqual(expect.arrayContaining(['result_id:string', 'value:string', 'source:string', 'confidence:double', 'captured_at:timestamp']));
});

test.each(['actions', 'results'])('the %s stream delivers into its Iceberg table with the stage key', (table) => {
  template.hasResourceProperties('AWS::KinesisFirehose::DeliveryStream', {
    DeliveryStreamName: `ceap-test-${table}`,
    DeliveryStreamType: 'DirectPut',
    DeliveryStreamEncryptionConfigurationInput: { KeyType: 'CUSTOMER_MANAGED_CMK', KeyARN: Match.anyValue() },
    IcebergDestinationConfiguration: Match.objectLike({
      CatalogConfiguration: { CatalogArn: 'arn:aws:glue:eu-west-1:123456789012:catalog/s3tablescatalog/ceap-test-tables' },
      DestinationTableConfigurationList: [{ DestinationDatabaseName: 'ceap', DestinationTableName: table }],
      s3BackupMode: 'FailedDataOnly',
      S3Configuration: Match.objectLike({ ErrorOutputPrefix: `firehose/${table}-errors/` }),
    }),
  });
});

test.each(['actions', 'results'])('the %s stream role writes only failed records under its error prefix', (table) => {
  const roles = template.findResources('AWS::IAM::Role', { Properties: { RoleName: `ceap-test-${table}-firehose-eu-west-1` } });
  const roleId = Object.keys(roles)[0];
  const statements = Object.values(template.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(roleId))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown }[]);
  const put = statements.find((s) => [s.Action].flat().includes('s3:PutObject'));
  expect(JSON.stringify(put?.Resource)).toContain(`/firehose/${table}-errors/*`);
});

test('the data stack with the lake tables passes cdk-nag', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});
