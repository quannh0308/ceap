import { CfnOutput, Duration, Stack, StackProps } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpJwtAuthorizer } from 'aws-cdk-lib/aws-apigatewayv2-authorizers';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import { AccessLogFormat } from 'aws-cdk-lib/aws-apigateway';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as events from 'aws-cdk-lib/aws-events';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { pickRemovalPolicy } from './foundation-stack';
import { StageConfig } from './stage-config';

export interface ControlStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  userPool: cognito.IUserPool;
  userPoolClient: cognito.IUserPoolClient;
  apiCode: lambda.Code;
  version: string;
}

export class ControlStack extends Stack {
  readonly table: dynamodb.ITableV2;
  readonly bus: events.IEventBus;
  readonly api: apigw.HttpApi;

  constructor(scope: Construct, id: string, props: ControlStackProps) {
    super(scope, id, props);
    const { config } = props;
    this.table = new dynamodb.TableV2(this, 'State', {
      tableName: `ceap-${config.stage}-state`,
      partitionKey: { name: 'pk', type: dynamodb.AttributeType.STRING },
      sortKey: { name: 'sk', type: dynamodb.AttributeType.STRING },
      billing: dynamodb.Billing.onDemand(),
      pointInTimeRecoverySpecification: { pointInTimeRecoveryEnabled: true },
      encryption: dynamodb.TableEncryptionV2.customerManagedKey(props.key),
      removalPolicy: pickRemovalPolicy(config),
    });
    this.bus = new events.EventBus(this, 'Bus', { eventBusName: `ceap-${config.stage}` });
    const handler = this.createApiFunction(props);
    this.api = this.createHttpApi(props, handler);
    new CfnOutput(this, 'ApiUrl', { key: 'ApiUrl', value: this.api.apiEndpoint });
    new CfnOutput(this, 'StateTableName', { key: 'StateTableName', value: this.table.tableName });
    new CfnOutput(this, 'BusName', { key: 'BusName', value: this.bus.eventBusName });
  }

  private createLogGroup(id: string, name: string, config: StageConfig): logs.LogGroup {
    return new logs.LogGroup(this, id, {
      logGroupName: name,
      retention: logs.RetentionDays.ONE_MONTH,
      removalPolicy: pickRemovalPolicy(config),
    });
  }

  private createApiFunction(props: ControlStackProps): lambda.Function {
    const { config } = props;
    const name = `ceap-${config.stage}-api`;
    const logGroup = this.createLogGroup('ApiLogs', `/aws/lambda/${name}`, config);
    const role = new iam.Role(this, 'ApiRole', {
      roleName: `${name}-${config.region}`,
      assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com'),
    });
    role.addToPolicy(
      new iam.PolicyStatement({
        actions: ['logs:CreateLogStream', 'logs:PutLogEvents'],
        resources: [logGroup.logGroupArn],
      }),
    );
    return new lambda.Function(this, 'Api', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.apiCode,
      memorySize: 128,
      timeout: Duration.seconds(10),
      role,
      logGroup,
      environment: {
        CEAP_STAGE: config.stage,
        CEAP_TABLE_NAME: this.table.tableName,
        CEAP_BUS_NAME: this.bus.eventBusName,
        CEAP_VERSION: props.version,
      },
    });
  }

  private createHttpApi(props: ControlStackProps, handler: lambda.IFunction): apigw.HttpApi {
    const { config } = props;
    const issuer = `https://cognito-idp.${config.region}.amazonaws.com/${props.userPool.userPoolId}`;
    const api = new apigw.HttpApi(this, 'HttpApi', {
      apiName: `ceap-${config.stage}-api`,
      createDefaultStage: false,
      defaultAuthorizer: new HttpJwtAuthorizer('CognitoJwt', issuer, {
        authorizerName: `ceap-${config.stage}-jwt`,
        jwtAudience: [props.userPoolClient.userPoolClientId],
      }),
    });
    const accessLogs = this.createLogGroup('AccessLogs', `/aws/apigateway/ceap-${config.stage}-api`, config);
    new apigw.HttpStage(this, 'DefaultStage', {
      httpApi: api,
      stageName: '$default',
      autoDeploy: true,
      throttle: { rateLimit: 50, burstLimit: 100 },
      accessLogSettings: {
        destination: new apigw.LogGroupLogDestination(accessLogs),
        format: AccessLogFormat.jsonWithStandardFields(),
      },
    });
    api.addRoutes({
      path: '/health',
      methods: [apigw.HttpMethod.GET],
      integration: new HttpLambdaIntegration('Health', handler),
    });
    return api;
  }
}
