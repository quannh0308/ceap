import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { stateTableName } from './ingest-jobs';
import { APP_RUNS_PREFIX } from './app-roles';
import { StageConfig } from './stage-config';

export const REGISTRY_SYNC_TIMEOUT_SECONDS = 300;

export function registrySyncName(config: StageConfig): string {
  return `ceap-${config.stage}-registry-sync`;
}

export function registrySyncArn(config: StageConfig): string {
  return `arn:aws:lambda:${config.region}:${config.account}:function:${registrySyncName(config)}`;
}

export interface RegistrySyncProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

// RegistrySync mirrors CEAP's model versions into SageMaker model packages, after each move and once a day, when it
// sets back approvals changed outside CEAP. It is the only writer of package approval. It reserves no concurrency, which
// a new account cannot grant; two runs at once are safe because a package create is idempotent per group and version.
export class RegistrySync extends Construct {
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: RegistrySyncProps) {
    super(scope, id);
    const { config } = props;
    const name = registrySyncName(config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    this.fn = new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role: this.createRole(props, name, logGroup),
      memorySize: 512,
      timeout: Duration.seconds(REGISTRY_SYNC_TIMEOUT_SECONDS),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: { CEAP_STAGE: config.stage, CEAP_TABLE_NAME: stateTableName(config) },
    });
    new events.Rule(this, 'Daily', {
      ruleName: `${name}-daily`,
      schedule: events.Schedule.cron({ minute: '30', hour: '3' }),
      targets: [new targets.LambdaFunction(this.fn, { event: events.RuleTargetInput.fromObject({ check: 'daily' }), retryAttempts: 2 })],
    });
  }

  // createRole may read recipes, write only the family check record, and change only the stage's model packages.
  private createRole(props: RegistrySyncProps, name: string, logGroup: logs.LogGroup): iam.Role {
    const { config } = props;
    const role = new iam.Role(this, 'Role', { roleName: name, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    const table = `arn:aws:dynamodb:${config.region}:${config.account}:table/${stateTableName(config)}`;
    const sm = `arn:aws:sagemaker:${config.region}:${config.account}`;
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['dynamodb:GetItem', 'dynamodb:Query'], resources: [table] }));
    role.addToPolicy(new iam.PolicyStatement({
      sid: 'RegistryCheckRecord', actions: ['dynamodb:PutItem', 'dynamodb:UpdateItem'], resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPES#*'] } },
    }));
    role.addToPolicy(new iam.PolicyStatement({
      sid: 'LinkVersionPackage', actions: ['dynamodb:UpdateItem'], resources: [table],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': ['RECIPE#*'] }, 'ForAllValues:StringEquals': { 'dynamodb:Attributes': ['pk', 'sk', 'packageArn'] } },
    }));
    role.addToPolicy(new iam.PolicyStatement({
      sid: 'ModelPackages',
      actions: ['sagemaker:CreateModelPackageGroup', 'sagemaker:DescribeModelPackageGroup', 'sagemaker:CreateModelPackage',
        'sagemaker:DescribeModelPackage', 'sagemaker:UpdateModelPackage', 'sagemaker:ListModelPackages', 'sagemaker:AddTags'],
      resources: [`${sm}:model-package-group/ceap-${config.stage}-*`, `${sm}:model-package/ceap-${config.stage}-*/*`],
    }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['sagemaker:ListModelPackageGroups'], resources: ['*'] }));
    role.addToPolicy(new iam.PolicyStatement({ sid: 'ReadTrainingJobs', actions: ['sagemaker:DescribeTrainingJob'], resources: [`${sm}:training-job/ceap-${config.stage}-*`] }));
    role.addToPolicy(new iam.PolicyStatement({ sid: 'ReadModelArchives', actions: ['s3:GetObject'],
      resources: [props.artifacts.arnForObjects('models/*'), props.artifacts.arnForObjects('sagemaker/*'), props.artifacts.arnForObjects(`${APP_RUNS_PREFIX}/*`)] }));
    props.key.grantDecrypt(role);
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Packages are scoped to the stage prefix, model archives to two artifact prefixes, ListModelPackageGroups takes no resource, and X-Ray needs *.' });
    return role;
  }
}
