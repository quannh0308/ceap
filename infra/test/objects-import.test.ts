import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const app = newCheckedApp();
const { data } = buildStacks(app);
expectNagClean(app);
const template = Template.fromStack(data);

test('the object set load is its own Glue job with its own role', () => {
  template.hasResourceProperties('AWS::Glue::Job', {
    Name: 'ceap-test-objects',
    Role: Match.anyValue(),
    Command: Match.objectLike({ Name: 'glueetl' }),
    DefaultArguments: Match.objectLike({ '--datalake-formats': 'iceberg', '--catalog': 's3tablescatalog', '--additional-python-modules': 'pillow==11.3.0,av==12.3.0' }),
  });
  template.hasResourceProperties('AWS::IAM::Role', { RoleName: Match.stringLikeRegexp('^ceap-test-glue-objects-') });
});

test('the object role reads owner sources in place and writes only summaries, the warehouse and lake tables', () => {
  const policies = Object.values(template.findResources('AWS::IAM::Policy')).filter((p) =>
    JSON.stringify(p.Properties.Roles).includes('ObjectsImportRole'),
  );
  const puts = policies.flatMap((p) => p.Properties.PolicyDocument.Statement).filter((s: { Action: string | string[] }) => [s.Action].flat().includes('s3:PutObject'));
  for (const s of puts) {
    const where = JSON.stringify(s.Resource);
    expect(where.includes('ingest/*') || where.includes('warehouse/*')).toBe(true);
  }
});

test('the object role gets lake grants after the namespace', () => {
  const grants = Object.entries(template.findResources('AWS::LakeFormation::PrincipalPermissions')).filter(([id]) => id.startsWith('ObjectsImport'));
  expect(grants).toHaveLength(2);
  for (const [, g] of grants) expect(JSON.stringify(g.DependsOn)).toContain('Namespace');
});
