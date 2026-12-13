import * as fs from 'fs';
import * as path from 'path';
import { App, Aws, CfnParameter, DefaultStackSynthesizer, Duration, RemovalPolicy, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as s3vectors from 'aws-cdk-lib/aws-s3vectors';
import { Construct } from 'constructs';

export const APPS_DIR = path.join(__dirname, '..', '..', 'apps');
export const APP_CODE_PREFIX = 'apps/';
export const APP_TEMPLATE_FILE = 'template.json';
export const APP_HANDLER_FILE = 'handler.zip';

export interface LambdaApp {
  id: string;
  hosts: string[];
  connector?: boolean;
  models?: string[];
  vectors?: boolean;
  config?: Record<string, string>;
}

export const APP_TIMEOUT_SECONDS = 25;
export const CONNECTOR_APP_TIMEOUT_SECONDS = 600;

export interface AppStackProps extends StackProps {
  stage: string;
  app: LambdaApp;
}

export function appStackName(stage: string, id: string): string {
  return `ceap-${stage}-app-${id}`;
}

export function appSecretPrefix(stage: string, id: string): string {
  return `ceap/${stage}/app/${id}/`;
}

export function listLambdaApps(dir: string = APPS_DIR): LambdaApp[] {
  return fs.readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isDirectory() && fs.existsSync(path.join(dir, entry.name, 'app.yaml')))
    .map((entry) => readLambdaApp(entry.name, fs.readFileSync(path.join(dir, entry.name, 'app.yaml'), 'utf8')))
    .filter((app): app is LambdaApp => app !== undefined)
    .sort((a, b) => a.id.localeCompare(b.id));
}

function readList(manifest: string, key: string): string[] {
  const found = new RegExp(`${key}:\\s*\\[([^\\]]*)\\]`).exec(manifest);
  return found ? found[1].split(',').map((h) => h.trim()).filter((h) => h !== '') : [];
}

function readConfigDefaults(manifest: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const m of manifest.matchAll(/^\s+- key:\s*([a-z0-9_]+)\s*\n\s+default:\s*"?([^"\n]+)"?\s*$/gm)) out[m[1]] = m[2].trim();
  return out;
}

function readLambdaApp(id: string, manifest: string): LambdaApp | undefined {
  if (!/^\s+runtime:\s*lambda\s*$/m.test(manifest)) return undefined;
  const app: LambdaApp = { id, hosts: readList(manifest, 'network'), connector: /^\s+connectors:\s*$/m.test(manifest) };
  const models = readList(manifest, 'bedrock');
  if (models.length > 0) app.models = models;
  if (/^\s+- vectors:\s*own\s*$/m.test(manifest)) app.vectors = true;
  const config = readConfigDefaults(manifest);
  if (Object.keys(config).length > 0) app.config = config;
  return app;
}

export function buildAppEnvironment(stage: string, app: LambdaApp): Record<string, string> {
  const env: Record<string, string> = { CEAP_STAGE: stage, CEAP_APP_ID: app.id, CEAP_ALLOWED_HOSTS: app.hosts.join(',') };
  if (app.vectors) env.CEAP_VECTOR_BUCKET = appStackName(stage, app.id);
  for (const [key, value] of Object.entries(app.config ?? {})) env[`CEAP_CONFIG_${key.toUpperCase()}`] = value;
  return env;
}

export function appKeysTableName(stage: string, id: string): string {
  return `${appStackName(stage, id)}-keys`;
}

export class AppStack extends Stack {
  readonly role: iam.Role;
  readonly fn: lambda.Function;
  readonly keys: dynamodb.Table;

  constructor(scope: Construct, id: string, props: AppStackProps) {
    super(scope, id, props);
    const name = appStackName(props.stage, props.app.id);
    const bucket = new CfnParameter(this, 'CodeBucket', { type: 'String' });
    const key = new CfnParameter(this, 'CodeKey', { type: 'String' });
    const logGroup = new logs.LogGroup(this, 'Logs', {
      logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: RemovalPolicy.DESTROY,
    });
    this.role = new iam.Role(this, 'Role', { roleName: `${name}-${Aws.REGION}`, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    this.role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logGroup.logGroupArn] }));
    this.role.addToPolicy(new iam.PolicyStatement({
      actions: ['secretsmanager:GetSecretValue'],
      resources: [`arn:${Aws.PARTITION}:secretsmanager:${Aws.REGION}:${Aws.ACCOUNT_ID}:secret:${appSecretPrefix(props.stage, props.app.id)}*`],
    }));
    this.keys = new dynamodb.Table(this, 'Keys', {
      tableName: appKeysTableName(props.stage, props.app.id),
      partitionKey: { name: 'key', type: dynamodb.AttributeType.STRING },
      billingMode: dynamodb.BillingMode.PAY_PER_REQUEST,
      timeToLiveAttribute: 'expiresAt',
      pointInTimeRecoverySpecification: { pointInTimeRecoveryEnabled: true },
      removalPolicy: RemovalPolicy.DESTROY,
    });
    this.role.addToPolicy(new iam.PolicyStatement({ actions: ['dynamodb:PutItem', 'dynamodb:GetItem', 'dynamodb:DeleteItem'], resources: [this.keys.tableArn] }));
    Validations.of(this.role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'The wildcards cover only this app\'s own secret prefix and the indexes of its own vector bucket.' });
    this.fn = new lambda.Function(this, 'Handler', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: lambda.Code.fromBucket(s3.Bucket.fromBucketName(this, 'Code', bucket.valueAsString), key.valueAsString),
      memorySize: 256,
      timeout: Duration.seconds(props.app.connector ? CONNECTOR_APP_TIMEOUT_SECONDS : APP_TIMEOUT_SECONDS),
      role: this.role,
      logGroup,
      environment: buildAppEnvironment(props.stage, props.app),
    });
    this.grantModels(props.app.models ?? []);
    if (props.app.vectors) this.createVectorBucket(name);
  }

  private grantModels(models: string[]): void {
    if (models.length === 0) return;
    this.role.addToPolicy(new iam.PolicyStatement({
      actions: ['bedrock:InvokeModel'],
      resources: models.map((id) => `arn:${Aws.PARTITION}:bedrock:${Aws.REGION}::foundation-model/${id}`),
    }));
  }

  private createVectorBucket(name: string): void {
    new s3vectors.CfnVectorBucket(this, 'Vectors', { vectorBucketName: name });
    const arn = `arn:${Aws.PARTITION}:s3vectors:${Aws.REGION}:${Aws.ACCOUNT_ID}:bucket/${name}`;
    this.role.addToPolicy(new iam.PolicyStatement({ actions: VECTOR_ACTIONS, resources: [arn, `${arn}/index/*`] }));
  }
}

export const VECTOR_ACTIONS = [
  's3vectors:CreateIndex', 's3vectors:GetIndex', 's3vectors:ListIndexes', 's3vectors:DeleteIndex',
  's3vectors:PutVectors', 's3vectors:GetVectors', 's3vectors:QueryVectors', 's3vectors:DeleteVectors', 's3vectors:ListVectors',
];

export function synthAppTemplate(stage: string, app: LambdaApp): object {
  const scope = new App();
  const stack = new AppStack(scope, appStackName(stage, app.id), {
    stage, app, synthesizer: new DefaultStackSynthesizer({ generateBootstrapVersionRule: false }),
  });
  return scope.synth().getStackArtifact(stack.artifactId).template;
}
