import { Duration, RemovalPolicy, Stack, Validations } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import { HttpLambdaIntegration } from 'aws-cdk-lib/aws-apigatewayv2-integrations';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const DEV_LOGIN_STAGE = 'dev';
export const DEV_LOGIN_ROUTE = 'POST /dev/login';
export const DEV_LOGIN_THROTTLE = { ThrottlingRateLimit: 1, ThrottlingBurstLimit: 5 };

export const hasDevLogin = (config: StageConfig): boolean => config.stage === DEV_LOGIN_STAGE;
export const devLoginSecretName = (config: StageConfig): string => `ceap/${config.stage}/admin-login`;
export const devLoginName = (config: StageConfig): string => `ceap-${config.stage}-dev-login`;

export interface DevLoginProps {
  config: StageConfig;
  code: lambda.Code;
  api: apigw.HttpApi;
  stage: apigw.HttpStage;
  userPool: cognito.IUserPool;
  webClientId: string;
  cliClientId: string;
  removalPolicy: RemovalPolicy;
}

/** DevLogin is the dev stage's short sign-in: POST /dev/login checks the short pair in the admin login secret and returns the admin user's tokens. */
export class DevLogin extends Construct {
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: DevLoginProps) {
    super(scope, id);
    const { config } = props;
    const name = devLoginName(config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    this.fn = new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role: this.createRole(props, logGroup),
      memorySize: 256,
      timeout: Duration.seconds(10),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: {
        CEAP_LOGIN_SECRET: devLoginSecretName(config),
        CEAP_USER_POOL_ID: props.userPool.userPoolId,
        CEAP_WEB_CLIENT_ID: props.webClientId,
        CEAP_CLI_CLIENT_ID: props.cliClientId,
      },
    });
    this.addRoute(props);
  }

  private createRole(props: DevLoginProps, logGroup: logs.ILogGroup): iam.Role {
    const { region, account } = Stack.of(this);
    const role = new iam.Role(this, 'Role', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['secretsmanager:GetSecretValue'],
      resources: [`arn:aws:secretsmanager:${region}:${account}:secret:${devLoginSecretName(props.config)}-*`],
    }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['cognito-idp:AdminInitiateAuth'], resources: [props.userPool.userPoolArn] }));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'A secret ARN ends in a random suffix, the function writes only its own log streams, and X-Ray needs *.' });
    return role;
  }

  private addRoute(props: DevLoginProps): void {
    const integration = new HttpLambdaIntegration('DevLogin', this.fn);
    const [route] = props.api.addRoutes({ path: '/dev/login', methods: [apigw.HttpMethod.POST], integration, authorizer: new apigw.HttpNoneAuthorizer() });
    Validations.of(route).acknowledge({ id: 'AwsSolutions-APIG4', reason: 'The dev sign-in route is the credential check itself; it exists only on the dev stage and is throttled.' });
    const cfnStage = props.stage.node.defaultChild as apigw.CfnStage;
    cfnStage.routeSettings = { ...(cfnStage.routeSettings as Record<string, unknown>), [DEV_LOGIN_ROUTE]: DEV_LOGIN_THROTTLE };
    cfnStage.node.addDependency(route);
  }
}
