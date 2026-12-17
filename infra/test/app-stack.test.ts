import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { AppStack, appStackName, listLambdaApps, synthAppTemplate } from '../lib/app-stack';
import { buildStacks, expectNagClean, newCheckedApp, TEST_APPS } from './helpers';

type Statement = { Action: string | string[]; Resource: unknown };

function buildAppStack(app: App, id: string, hosts: string[]): Template {
  return Template.fromStack(new AppStack(app, appStackName('test', id), { stage: 'test', app: { id, hosts } }));
}

function listStatements(template: Template): Statement[] {
  return Object.values(template.findResources('AWS::IAM::Policy')).flatMap((p) => p.Properties.PolicyDocument.Statement);
}

function listSecretResources(template: Template): string[] {
  return listStatements(template)
    .filter((s) => [s.Action].flat().some((a) => a.startsWith('secretsmanager:')))
    .map((s) => JSON.stringify(s.Resource));
}

test('the app stack holds one arm64 Lambda named after the app with its allowed hosts', () => {
  const template = buildAppStack(new App(), 'slack-ask', ['slack.com']);
  template.resourceCountIs('AWS::Lambda::Function', 1);
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-app-slack-ask',
    Architectures: ['arm64'],
    Environment: { Variables: Match.objectLike({ CEAP_ALLOWED_HOSTS: 'slack.com', CEAP_APP_ID: 'slack-ask' }) },
  });
  template.hasParameter('CodeBucket', { Type: 'String' });
});

test('no app role can read another app\'s secrets', () => {
  const ids = ['slack-ask', 'github-route'];
  const templates = ids.map((id) => buildAppStack(new App(), id, []));
  templates.forEach((template, i) => {
    const resources = listSecretResources(template);
    expect(resources).toHaveLength(1);
    expect(resources[0]).toContain(`secret:ceap/test/app/${ids[i]}/*`);
    ids.filter((other) => other !== ids[i]).forEach((other) => expect(resources[0]).not.toContain(`/app/${other}/`));
  });
});

test('an app role has no access to the state table, the lake or the bus', () => {
  const actions = listStatements(buildAppStack(new App(), 'slack-ask', [])).flatMap((s) => [s.Action].flat());
  expect(actions.filter((a) => /^(s3|s3tables|glue|athena|events|firehose|kms):/.test(a))).toEqual([]);
  expect(actions.sort()).toEqual(['dynamodb:DeleteItem', 'dynamodb:GetItem', 'dynamodb:PutItem', 'logs:CreateLogStream', 'logs:PutLogEvents', 'secretsmanager:GetSecretValue', 'xray:PutTelemetryRecords', 'xray:PutTraceSegments']);
});

test('the app stack owns a keys table with a 24 hour TTL that only its role can use', () => {
  const template = buildAppStack(new App(), 'slack-ask', ['slack.com']);
  template.hasResourceProperties('AWS::DynamoDB::Table', {
    TableName: 'ceap-test-app-slack-ask-keys',
    KeySchema: [{ AttributeName: 'key', KeyType: 'HASH' }],
    TimeToLiveSpecification: { AttributeName: 'expiresAt', Enabled: true },
    BillingMode: 'PAY_PER_REQUEST',
  });
  const tableId = Object.keys(template.findResources('AWS::DynamoDB::Table'))[0];
  const ddb = listStatements(template).filter((s) => [s.Action].flat().some((a) => a.startsWith('dynamodb:')));
  expect(ddb).toHaveLength(1);
  expect(JSON.stringify(ddb[0].Resource)).toContain(tableId);
});

test('the app stack passes cdk-nag', () => {
  const app = newCheckedApp();
  new AppStack(app, appStackName('test', 'slack-ask'), { stage: 'test', app: { id: 'slack-ask', hosts: ['slack.com'] } });
  expectNagClean(app);
});

test('the synthesized template carries no bootstrap rule and no assets', () => {
  const template = synthAppTemplate('test', TEST_APPS[0]) as { Rules?: unknown; Parameters: Record<string, unknown> };
  expect(template.Rules).toBeUndefined();
  expect(Object.keys(template.Parameters).sort()).toEqual(['CodeBucket', 'CodeKey']);
});

test('the catalog lists the lambda apps with their network hosts', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ceap-apps-'));
  const write = (id: string, body: string) => {
    fs.mkdirSync(path.join(dir, id));
    fs.writeFileSync(path.join(dir, id, 'app.yaml'), body);
  };
  write('slack-ask', 'provides:\n  channels:\n    - kind: ask\n      runtime: lambda\npermissions:\n  - network: [slack.com, files.slack.com]\n');
  write('catalog-fill', 'provides:\n  templates: []\n');
  write('hook-app', 'provides:\n  channels:\n    - runtime: external\n');
  expect(listLambdaApps(dir)).toEqual([{ id: 'slack-ask', hosts: ['slack.com', 'files.slack.com'], connector: false }]);
});

describe('the control stack', () => {
  const template = Template.fromStack(buildStacks(new App()).control);
  const policies = Object.values(template.findResources('AWS::IAM::Policy'));

  test('publishes each app template under the version prefix', () => {
    template.hasResourceProperties('Custom::CDKBucketDeployment', { DestinationBucketKeyPrefix: 'apps/abc1234/' });
  });

  test('lets CloudFormation deploy only ceap-test-app- resources through the deployer role', () => {
    template.hasResourceProperties('AWS::IAM::Role', {
      RoleName: 'ceap-test-app-deployer-eu-west-1',
      AssumeRolePolicyDocument: { Statement: [Match.objectLike({ Principal: { Service: 'cloudformation.amazonaws.com' } })] },
    });
    const creates = policies.flatMap((p) => p.Properties.PolicyDocument.Statement)
      .filter((s: Statement) => [s.Action].flat().some((a) => a === 'lambda:CreateFunction' || a === 'iam:CreateRole' || a === 'dynamodb:CreateTable'));
    expect(creates).toHaveLength(3);
    const buckets = policies.flatMap((p) => p.Properties.PolicyDocument.Statement)
      .filter((s: Statement) => [s.Action].flat().includes('s3vectors:CreateVectorBucket'));
    expect(buckets).toHaveLength(1);
    expect(JSON.stringify(buckets[0].Resource)).toContain('bucket/ceap-test-app-');
    expect(creates.every((s: Statement) => JSON.stringify(s.Resource).includes('ceap-test-app-'))).toBe(true);
  });

  test('lets the executor invoke only app functions and read only signing keys', () => {
    const executor = policies.filter((p) => JSON.stringify(p.Properties.Roles).includes('ExecutorRole'))
      .flatMap((p) => p.Properties.PolicyDocument.Statement);
    const invoke = executor.filter((s: Statement) => s.Action === 'lambda:InvokeFunction').map((s: Statement) => JSON.stringify(s.Resource));
    const secrets = executor.filter((s: Statement) => JSON.stringify(s.Resource).includes('secret:ceap/test/app/'));
    expect(invoke).toHaveLength(1);
    expect(invoke[0]).toContain(':function:ceap-test-app-*');
    expect(secrets.map((s: Statement) => s.Action)).toEqual(['secretsmanager:GetSecretValue']);
    expect(JSON.stringify(secrets[0].Resource)).toContain('signing-key-*');
  });

  test('gives the api the deployer role and the code prefix', () => {
    template.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'ceap-test-api',
      Environment: { Variables: Match.objectLike({ CEAP_APP_CODE_PREFIX: 'apps/abc1234/', CEAP_APP_DEPLOYER_ROLE: Match.anyValue() }) },
    });
  });
});

test('the repository ships slack-ask, github-route, csv-url-connector, log-connector and rag-enrich as Lambda apps', () => {
  expect(listLambdaApps()).toEqual([
    { id: 'csv-url-connector', hosts: ['raw.githubusercontent.com'], connector: true },
    { id: 'github-route', hosts: ['api.github.com'], connector: false },
    { id: 'log-connector', hosts: [], connector: true },
    {
      id: 'rag-enrich', hosts: [], connector: true, vectors: true,
      models: ['amazon.titan-embed-text-v2:0', 'amazon.nova-lite-v1:0'],
      config: { embedding_model: 'amazon.titan-embed-text-v2:0', text_model: 'amazon.nova-lite-v1:0', top_k: '5' },
    },
    { id: 'slack-ask', hosts: ['slack.com'], connector: false },
  ]);
});

describe('the rag-enrich stack', () => {
  const app = listLambdaApps().find((a) => a.id === 'rag-enrich');
  const template = Template.fromJSON(synthAppTemplate('test', app!));
  const statements = Object.values(template.findResources('AWS::IAM::Policy')).flatMap((p) => p.Properties.PolicyDocument.Statement) as Statement[];

  test('owns one vector bucket named after the app', () => {
    template.resourceCountIs('AWS::S3Vectors::VectorBucket', 1);
    template.hasResourceProperties('AWS::S3Vectors::VectorBucket', { VectorBucketName: 'ceap-test-app-rag-enrich' });
  });

  test('may invoke only the two configured Bedrock models', () => {
    const bedrock = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('bedrock:')));
    expect(bedrock).toHaveLength(1);
    expect(bedrock[0].Action).toEqual('bedrock:InvokeModel');
    const resources = JSON.stringify(bedrock[0].Resource);
    expect(resources).toContain('foundation-model/amazon.titan-embed-text-v2:0');
    expect(resources).toContain('foundation-model/amazon.nova-lite-v1:0');
    expect(resources).not.toContain('*');
  });

  test('may use vectors only in its own bucket', () => {
    const vectors = statements.filter((s) => [s.Action].flat().some((a) => a.startsWith('s3vectors:')));
    expect(vectors).toHaveLength(1);
    expect(JSON.stringify(vectors[0].Resource)).toContain('bucket/ceap-test-app-rag-enrich');
    expect([vectors[0].Action].flat()).toEqual(expect.arrayContaining(['s3vectors:PutVectors', 's3vectors:QueryVectors', 's3vectors:CreateIndex']));
  });

  test('passes the bucket and the config defaults to its function', () => {
    template.hasResourceProperties('AWS::Lambda::Function', {
      Environment: { Variables: Match.objectLike({
        CEAP_VECTOR_BUCKET: 'ceap-test-app-rag-enrich', CEAP_CONFIG_EMBEDDING_MODEL: 'amazon.titan-embed-text-v2:0',
        CEAP_CONFIG_TEXT_MODEL: 'amazon.nova-lite-v1:0', CEAP_CONFIG_TOP_K: '5',
      }) },
    });
  });

  test('passes cdk-nag', () => {
    const checked = newCheckedApp();
    new AppStack(checked, appStackName('test', 'rag-enrich'), { stage: 'test', app: app! });
    expectNagClean(checked);
  });
});

test('the csv-url-connector stack reaches only the hosts its manifest lists', () => {
  const app = listLambdaApps().find((a) => a.id === 'csv-url-connector');
  expect(app).toBeDefined();
  const template = Template.fromJSON(synthAppTemplate('test', app!));
  template.hasResourceProperties('AWS::Lambda::Function', {
    FunctionName: 'ceap-test-app-csv-url-connector',
    Environment: { Variables: { CEAP_STAGE: 'test', CEAP_APP_ID: 'csv-url-connector', CEAP_ALLOWED_HOSTS: 'raw.githubusercontent.com' } },
  });
});
