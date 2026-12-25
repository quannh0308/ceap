import { Match, Template } from 'aws-cdk-lib/assertions';
import { App } from 'aws-cdk-lib';
import { MIN_PILLOW_HEIF } from '../lib/ingest-jobs';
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
    DefaultArguments: Match.objectLike({ '--datalake-formats': 'iceberg', '--catalog': 's3tablescatalog', '--additional-python-modules': 'av==12.3.0,pillow==11.3.0,pillow-heif==1.9.0' }),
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

function versionAtLeast(v: string, floor: string): boolean {
  const a = v.split('.').map(Number);
  const b = floor.split('.').map(Number);
  for (let i = 0; i < Math.max(a.length, b.length); i++) {
    if ((a[i] ?? 0) !== (b[i] ?? 0)) return (a[i] ?? 0) > (b[i] ?? 0);
  }
  return true;
}

test('no Glue job installs a pillow-heif release older than the one that fixed PYSEC-2026-2258', () => {
  const pins = Object.values(buildStacks(new App())).flatMap((stack) =>
    Object.values(Template.fromStack(stack).findResources('AWS::Glue::Job'))
      .map((job) => String(job.Properties?.DefaultArguments?.['--additional-python-modules'] ?? ''))
      .flatMap((list) => list.split(',').filter((m) => m.trim().toLowerCase().startsWith('pillow-heif'))));
  expect(pins.length).toBeGreaterThan(0);
  for (const pin of pins) {
    const version = pin.split(/==|>=/)[1] ?? '';
    expect({ pin, ok: versionAtLeast(version, MIN_PILLOW_HEIF) }).toEqual({ pin, ok: true });
  }
  expect(versionAtLeast('1.0.0', MIN_PILLOW_HEIF)).toBe(false);
});
