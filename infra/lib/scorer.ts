import { Duration, Stack, Validations } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as scheduler from 'aws-cdk-lib/aws-scheduler';
import { Construct } from 'constructs';
import { programSecretArn } from './api-access';
import { StageConfig } from './stage-config';

export const MODELS_PREFIX = 'models/';
export const CHECK_ROUTE = '/programs/{id}/check';
export const SCORE_ROUTE = '/programs/{id}/score';

export interface ScorerProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  bus: events.IEventBus;
  artifacts: s3.IBucket;
  executor: lambda.IFunction;
  api: apigw.HttpApi;
  code: lambda.Code;
  logGroup: logs.ILogGroup;
}

export class Scorer extends Construct {
  readonly fn: lambda.Function;
  readonly group: scheduler.CfnScheduleGroup;

  constructor(scope: Construct, id: string, props: ScorerProps) {
    super(scope, id);
    const name = `ceap-${props.config.stage}-scorer`;
    this.group = new scheduler.CfnScheduleGroup(this, 'Holds', { name: `ceap-${props.config.stage}-holds` });
    const timerRole = new iam.Role(this, 'TimerRole', { assumedBy: new iam.ServicePrincipal('scheduler.amazonaws.com') });
    timerRole.addToPolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [props.executor.functionArn] }));
    const role = this.createRole(props, name, timerRole);
    this.fn = new lambda.Function(this, 'Fn', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap',
      code: props.code,
      memorySize: 512,
      timeout: Duration.seconds(10),
      role,
      logGroup: props.logGroup,
      environment: {
        CEAP_STAGE: props.config.stage,
        CEAP_TABLE_NAME: props.table.tableName,
        CEAP_BUS_NAME: props.bus.eventBusName,
        CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
        CEAP_HOLD_GROUP: this.group.ref,
        CEAP_EXECUTOR_ARN: props.executor.functionArn,
        CEAP_SCHEDULER_ROLE_ARN: timerRole.roleArn,
      },
    });
    const integration = new HttpLambdaIntegration('Scorer', this.fn);
    props.api.addRoutes({ path: CHECK_ROUTE, methods: [apigw.HttpMethod.POST], integration });
    props.api.addRoutes({ path: SCORE_ROUTE, methods: [apigw.HttpMethod.POST], integration });
  }

  private createRole(props: ScorerProps, name: string, timerRole: iam.IRole): iam.Role {
    const stack = Stack.of(this);
    const role = new iam.Role(this, 'Role', { roleName: `${name}-${stack.region}`, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    const statements = [
      new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [props.logGroup.logGroupArn] }),
      new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${MODELS_PREFIX}*`)] }),
      new iam.PolicyStatement({
        actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:ConditionCheckItem'],
        resources: [props.table.tableArn],
      }),
      new iam.PolicyStatement({ actions: ['dynamodb:Query'], resources: [`${props.table.tableArn}/index/gsi1`] }),
      new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
      new iam.PolicyStatement({ actions: ['events:PutEvents'], resources: [props.bus.eventBusArn] }),
      new iam.PolicyStatement({ actions: ['secretsmanager:GetSecretValue'], resources: [programSecretArn(props.config)] }),
      new iam.PolicyStatement({
        actions: ['scheduler:CreateSchedule'],
        resources: [`arn:aws:scheduler:${stack.region}:${stack.account}:schedule/${this.group.ref}/*`],
      }),
      new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [timerRole.roleArn] }),
      new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [props.executor.functionArn] }),
    ];
    for (const statement of statements) {
      role.addToPolicy(statement);
    }
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Wildcards are limited to the models/ prefix, the program secrets and the hold schedule group.' });
    return role;
  }
}
