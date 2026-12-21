import { App } from 'aws-cdk-lib';
import { Template } from 'aws-cdk-lib/assertions';
import { BLOCK_APP_DENIED_PREFIXES, BLOCK_APP_DENIED_SERVICES } from '../lib/block-app';
import { buildStacks } from './helpers';

const stacks = buildStacks(new App());
const data = Template.fromStack(stacks.data);

type Statement = { Effect: string; Action: string | string[]; Resource: unknown; Sid?: string };

function statementsOf(template: Template, roleMatch: (name: string, logical: string) => boolean): Statement[] {
  const roles = template.findResources('AWS::IAM::Role');
  const logical = Object.keys(roles).filter((k) => roleMatch(String(roles[k].Properties.RoleName), k));
  expect(logical.length).toBeGreaterThan(0);
  const policies = template.findResources('AWS::IAM::Policy');
  return Object.values(policies)
    .filter((p) => logical.some((l) => JSON.stringify(p.Properties.Roles).includes(l)))
    .flatMap((p) => p.Properties.PolicyDocument.Statement as Statement[]);
}

const actions = (s: Statement) => (Array.isArray(s.Action) ? s.Action : [s.Action]);
const text = (v: unknown) => JSON.stringify(v);
const blockRole = () => statementsOf(data, (name) => name.startsWith('ceap-test-block-'));

test('the block role writes only block-out/ and reads only bundles and input copies', () => {
  const allows = blockRole().filter((s) => s.Effect === 'Allow');
  const writes = allows.filter((s) => actions(s).some((a) => /^s3:(Put|Delete)/.test(a)));
  expect(writes.map((s) => s.Sid)).toEqual(['Output']);
  expect(text(writes[0].Resource)).toContain('/block-out/*');
  const reads = allows.filter((s) => s.Sid === 'Inputs');
  expect(text(reads[0].Resource)).toMatch(/block-apps\/\*.*block-in\/\*/);
  for (const s of allows) {
    expect(actions(s).some((a) => /^(secretsmanager|dynamodb|lambda|states|athena|s3tables):/.test(a))).toBe(false);
    expect(text(s.Resource)).not.toMatch(/executions\/|recipes\/|uploads\//);
  }
});

test('the block role denies the arm secrets, the run outputs, the lake and every send path', () => {
  const denies = blockRole().filter((s) => s.Effect === 'Deny');
  const sids = denies.map((s) => s.Sid);
  expect(sids).toEqual(expect.arrayContaining(['DenyLanding', 'DenyModels', 'DenyLakeTables', 'DenyLakeCatalog', 'DenyPersonal', 'DenyRunPrefixes', 'DenyServices']));
  const services = denies.find((s) => s.Sid === 'DenyServices') as Statement;
  expect(actions(services)).toEqual(BLOCK_APP_DENIED_SERVICES.map((s) => `${s}:*`));
  expect(actions(services)).toContain('secretsmanager:*');
  expect(services.Resource).toBe('*');
  const prefixes = text(denies.find((s) => s.Sid === 'DenyRunPrefixes')?.Resource);
  for (const p of BLOCK_APP_DENIED_PREFIXES) expect(prefixes).toContain(`/${p}*`);
});

test('the block app job runs three at a time, queues the rest, and runs in the slot connection with no internet', () => {
  const jobs = data.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-block-app' } });
  const job = Object.values(jobs)[0];
  expect(job.Properties.ExecutionProperty).toEqual({ MaxConcurrentRuns: 3 });
  expect(job.Properties.JobRunQueuingEnabled).toBe(true);
  expect(job.Properties.Connections).toEqual({ Connections: ['ceap-test-slot'] });
  expect(job.Properties.DefaultArguments['--additional-python-modules']).toBeUndefined();
  expect(text(job.Properties.Command.ScriptLocation)).toBeDefined();
});

test('the API writes uploaded bundles only under block-apps/', () => {
  const control = Template.fromStack(stacks.control);
  const docs = Object.values(control.toJSON().Resources as Record<string, { Properties?: { PolicyDocument?: { Statement: Statement[] } } }>);
  const statements = docs.flatMap((r) => r.Properties?.PolicyDocument?.Statement ?? []);
  const bundle = statements.filter((s) => text(s.Resource).includes('block-apps/'));
  expect(bundle.length).toBe(1);
  expect(actions(bundle[0]).sort()).toEqual(['s3:GetObject', 's3:PutObject']);
  expect(text(bundle[0].Resource)).toContain('/block-apps/*');
  expect(text(bundle[0].Resource)).not.toMatch(/[^-]\/apps\//);
});

test('the block runner writes input copies and reads app outputs, and still reads no arm secret', () => {
  const ml = Template.fromStack(stacks.ml);
  const statements = statementsOf(ml, (name) => name === 'ceap-test-blockrun');
  const copy = statements.find((s) => text(s.Resource).includes('block-in/'));
  expect(actions(copy as Statement)).toEqual(expect.arrayContaining(['s3:PutObject']));
  expect(statements.some((s) => s.Effect === 'Deny' && actions(s).includes('secretsmanager:*'))).toBe(true);
});

test('the recipe jobs write a features app copy, start only the block app job and read what the app wrote', () => {
  const statements = statementsOf(data, (name) => name === 'ceap-test-glue-eu-west-1');
  const job = statements.find((s) => s.Sid === 'FeaturesAppJob') as Statement;
  expect(actions(job).sort()).toEqual(['glue:BatchStopJobRun', 'glue:GetJobRun', 'glue:StartJobRun']);
  expect(text(job.Resource)).toContain('job/ceap-test-block-app');
  expect(text(statements.find((s) => s.Sid === 'FeaturesAppCopy')?.Resource)).toContain('/block-in/*');
  expect(text(statements.find((s) => s.Sid === 'FeaturesAppOutput')?.Resource)).toContain('/block-out/*');
  const recipe = Object.values(data.findResources('AWS::Glue::Job', { Properties: { Name: 'ceap-test-recipe-trial' } }))[0];
  expect(recipe.Properties.DefaultArguments['--block_app_job']).toBe('ceap-test-block-app');
});
