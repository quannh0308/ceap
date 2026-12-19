import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { FINDER_MODULES, FINDER_TIMEOUT_MINUTES } from '../lib/ingest-jobs';
import { buildStacks } from './helpers';

const data = Template.fromStack(buildStacks(new App()).data);

function roleOf(name: string): string {
  return Object.keys(data.findResources('AWS::IAM::Role', { Properties: { RoleName: name } }))[0];
}

test.each(Object.entries(FINDER_MODULES))('the %s job runs as the ingest role with its pinned modules', (name, modules) => {
  data.hasResourceProperties('AWS::Glue::Job', {
    Name: `ceap-test-${name}`,
    GlueVersion: '5.0',
    Timeout: FINDER_TIMEOUT_MINUTES,
    Role: { 'Fn::GetAtt': [roleOf('ceap-test-glue-ingest-eu-west-1'), 'Arn'] },
    DefaultArguments: Match.objectLike({
      '--personal_catalog_id': '123456789012:s3tablescatalog/ceap-test-personal',
      '--state_table': 'ceap-test-state',
      '--additional-python-modules': modules || Match.absent(),
    }),
  });
});

test('the finder modules pin statsmodels and ruptures to exact versions', () => {
  expect(FINDER_MODULES['find-anomalies']).toBe('statsmodels==0.14.4,scikit-learn==1.5.2');
  expect(FINDER_MODULES['find-changes']).toBe('ruptures==1.1.9');
  expect(FINDER_MODULES['find-forecast']).toBe('xgboost==2.1.3');
});

test('the ingest role reads analyst records only under hypotheses/ and writes run records under MODELRUN#', () => {
  const role = roleOf('ceap-test-glue-ingest-eu-west-1');
  const statements = Object.values(data.findResources('AWS::IAM::Policy'))
    .filter((p) => JSON.stringify(p.Properties.Roles).includes(role))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as { Action: string | string[]; Resource: unknown; Condition?: unknown }[]);
  const reads = statements.filter((s) => JSON.stringify(s.Resource).includes('/hypotheses/*'));
  expect(reads.map((s) => s.Action)).toEqual(['s3:GetObject']);
  expect(JSON.stringify(statements)).toContain('MODELRUN#*');
});
