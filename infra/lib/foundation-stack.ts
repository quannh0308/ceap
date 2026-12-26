import { CfnOutput, Duration, RemovalPolicy, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as budgets from 'aws-cdk-lib/aws-budgets';
import * as cognito from 'aws-cdk-lib/aws-cognito';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { hasDevLogin } from './dev-login';
import { StageConfig } from './stage-config';

/** An app's input copy and raw output are kept a week; the checked output lives under executions/. */
export const BLOCK_APP_COPY_DAYS = 7;

export const APPROVER_GROUP = 'approvers';

export interface FoundationStackProps extends StackProps {
  config: StageConfig;
  webUrl?: string;
}

export const RECIPE_RUNS_PREFIX = 'executions/';
export const RECIPE_RUNS_DAYS = 90;

export function pickRemovalPolicy(config: StageConfig): RemovalPolicy {
  return config.removal === 'destroy' ? RemovalPolicy.DESTROY : RemovalPolicy.RETAIN;
}

export class FoundationStack extends Stack {
  readonly key: kms.IKey;
  readonly userPool: cognito.IUserPool;
  readonly userPoolClient: cognito.IUserPoolClient;
  readonly webClient?: cognito.IUserPoolClient;
  readonly hostedUiDomain?: string;
  readonly landing: s3.IBucket;
  readonly artifacts: s3.IBucket;

  constructor(scope: Construct, id: string, props: FoundationStackProps) {
    super(scope, id, props);
    const { config } = props;
    this.key = this.createKey(config);
    const landing = this.createBucket(config, 'landing', true);
    addLandingLifecycle(landing);
    if (props.webUrl) addUploadCors(landing, props.webUrl);
    this.landing = landing;
    const artifacts = this.createBucket(config, 'artifacts', true);
    artifacts.addLifecycleRule({ id: 'RecipeRunOutputs', prefix: RECIPE_RUNS_PREFIX, expiration: Duration.days(RECIPE_RUNS_DAYS), noncurrentVersionExpiration: Duration.days(1) });
    for (const [id, prefix] of [['BlockAppInputs', 'block-in/'], ['BlockAppOutputs', 'block-out/']]) {
      artifacts.addLifecycleRule({ id, prefix, expiration: Duration.days(BLOCK_APP_COPY_DAYS), noncurrentVersionExpiration: Duration.days(1) });
    }
    artifacts.addLifecycleRule({ id: 'AbortIncompleteUploads', abortIncompleteMultipartUploadAfter: Duration.days(1) });
    this.artifacts = artifacts;
    const pool = this.createUserPool(config);
    this.userPool = pool;
    this.userPoolClient = pool.addClient('CliClient', {
      userPoolClientName: `ceap-${config.stage}-cli`,
      authFlows: { userPassword: true, adminUserPassword: hasDevLogin(config) },
      generateSecret: false,
      preventUserExistenceErrors: true,
      idTokenValidity: Duration.hours(1),
      refreshTokenValidity: Duration.days(30),
    });
    if (props.webUrl) {
      this.webClient = this.createWebClient(pool, config, props.webUrl);
      this.hostedUiDomain = this.createHostedUi(pool, config);
    }
    this.createBudget(config);
    this.createOutputs();
  }

  private createKey(config: StageConfig): kms.Key {
    const key = new kms.Key(this, 'Key', {
      alias: `ceap-${config.stage}`,
      description: `ceap-${config.stage} data key`,
      enableKeyRotation: true,
      removalPolicy: pickRemovalPolicy(config),
    });
    key.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'AllowS3TablesMaintenance',
        principals: [new iam.ServicePrincipal('maintenance.s3tables.amazonaws.com')],
        actions: ['kms:GenerateDataKey', 'kms:Decrypt'],
        resources: ['*'],
        conditions: {
          StringLike: {
            'kms:EncryptionContext:aws:s3:arn': [
              `arn:aws:s3tables:${config.region}:${config.account}:bucket/ceap-${config.stage}-tables/*`,
              `arn:aws:s3tables:${config.region}:${config.account}:bucket/ceap-${config.stage}-personal/*`,
              `arn:aws:s3tables:${config.region}:${config.account}:bucket/ceap-${config.stage}-slot/*`,
            ],
          },
        },
      }),
    );
    key.addToResourcePolicy(
      new iam.PolicyStatement({
        sid: 'AllowGlueLogEncryption',
        principals: [new iam.ServicePrincipal(`logs.${config.region}.amazonaws.com`)],
        actions: ['kms:Encrypt', 'kms:Decrypt', 'kms:ReEncrypt*', 'kms:GenerateDataKey*', 'kms:Describe*'],
        resources: ['*'],
        conditions: {
          ArnLike: {
            'kms:EncryptionContext:aws:logs:arn': `arn:aws:logs:${config.region}:${config.account}:log-group:/aws-glue/*`,
          },
        },
      }),
    );
    return key;
  }

  private createBucket(config: StageConfig, purpose: string, eventBridgeEnabled: boolean): s3.Bucket {
    const bucket = new s3.Bucket(this, `${purpose}Bucket`, {
      bucketName: `ceap-${config.stage}-${purpose}-${config.account}`,
      encryption: s3.BucketEncryption.KMS,
      encryptionKey: this.key,
      bucketKeyEnabled: true,
      blockPublicAccess: s3.BlockPublicAccess.BLOCK_ALL,
      enforceSSL: true,
      versioned: true,
      removalPolicy: pickRemovalPolicy(config),
      autoDeleteObjects: config.removal === 'destroy',
    });
    if (eventBridgeEnabled) {
      const cfn = bucket.node.defaultChild as s3.CfnBucket;
      cfn.notificationConfiguration = { eventBridgeConfiguration: { eventBridgeEnabled: true } };
    }
    Validations.of(bucket).acknowledge({
      id: 'AwsSolutions-S1',
      reason:
        'Server access logs need a log bucket that cannot use the stage KMS key; CloudTrail data events cover audit when a stage needs it.',
    });
    return bucket;
  }

  private createUserPool(config: StageConfig): cognito.UserPool {
    const pool = new cognito.UserPool(this, 'UserPool', {
      userPoolName: `ceap-${config.stage}-users`,
      selfSignUpEnabled: false,
      signInAliases: { email: true },
      autoVerify: { email: true },
      passwordPolicy: {
        minLength: 12,
        requireLowercase: true,
        requireUppercase: true,
        requireDigits: true,
        requireSymbols: true,
      },
      accountRecovery: cognito.AccountRecovery.EMAIL_ONLY,
      removalPolicy: pickRemovalPolicy(config),
    });
    new cognito.CfnUserPoolGroup(this, 'Approvers', {
      userPoolId: pool.userPoolId,
      groupName: APPROVER_GROUP,
      description: 'People who may install, configure, enable and uninstall apps',
    });
    Validations.of(pool).acknowledge({
      id: 'AwsSolutions-COG2',
      reason: 'MFA arrives with the web GUI in milestone 13; admins are created by hand.',
    });
    Validations.of(pool).acknowledge({
      id: 'AwsSolutions-COG3',
      reason: 'Advanced security needs a paid feature plan; an idle stage must cost near zero.',
    });
    Validations.of(pool).acknowledge({
      id: 'AwsSolutions-COG8',
      reason: 'The plus feature plan is paid; an idle stage must cost near zero.',
    });
    return pool;
  }

  private createWebClient(pool: cognito.UserPool, config: StageConfig, webUrl: string): cognito.UserPoolClient {
    return pool.addClient('WebClient', {
      userPoolClientName: `ceap-${config.stage}-web`,
      generateSecret: false,
      preventUserExistenceErrors: true,
      authFlows: hasDevLogin(config) ? { adminUserPassword: true } : {},
      oAuth: {
        flows: { authorizationCodeGrant: true },
        scopes: [cognito.OAuthScope.OPENID, cognito.OAuthScope.EMAIL],
        callbackUrls: [`${webUrl}/callback`],
        logoutUrls: [`${webUrl}/`],
      },
      idTokenValidity: Duration.hours(1),
      refreshTokenValidity: Duration.days(7),
    });
  }

  private createHostedUi(pool: cognito.UserPool, config: StageConfig): string {
    const domain = pool.addDomain('HostedUi', {
      cognitoDomain: { domainPrefix: `ceap-${config.stage}-${config.account}` },
    });
    new CfnOutput(this, 'HostedUiDomain', { key: 'HostedUiDomain', value: domain.baseUrl() });
    return domain.baseUrl();
  }

  private createBudget(config: StageConfig): void {
    const notify = (threshold: number): budgets.CfnBudget.NotificationWithSubscribersProperty => ({
      notification: {
        notificationType: 'ACTUAL',
        comparisonOperator: 'GREATER_THAN',
        threshold,
        thresholdType: 'PERCENTAGE',
      },
      subscribers: [{ subscriptionType: 'EMAIL', address: config.alarmEmail }],
    });
    new budgets.CfnBudget(this, 'Budget', {
      budget: {
        budgetName: `ceap-${config.stage}-monthly`,
        budgetType: 'COST',
        timeUnit: 'MONTHLY',
        budgetLimit: { amount: config.monthlyBudgetUsd, unit: 'USD' },
      },
      notificationsWithSubscribers: [notify(80), notify(100)],
    });
  }

  private createOutputs(): void {
    new CfnOutput(this, 'UserPoolId', { key: 'UserPoolId', value: this.userPool.userPoolId });
    new CfnOutput(this, 'UserPoolClientId', { key: 'UserPoolClientId', value: this.userPoolClient.userPoolClientId });
    new CfnOutput(this, 'LandingBucket', { key: 'LandingBucket', value: this.landing.bucketName });
    new CfnOutput(this, 'ArtifactsBucket', { key: 'ArtifactsBucket', value: this.artifacts.bucketName });
  }
}

/** addUploadCors lets the web page post a file and put its parts on presigned URLs, and read each part's ETag. */
export function addUploadCors(landing: s3.Bucket, webUrl: string): void {
  landing.addCorsRule({
    allowedOrigins: [webUrl],
    allowedMethods: [s3.HttpMethods.POST, s3.HttpMethods.PUT],
    allowedHeaders: ['*'],
    exposedHeaders: ['ETag'],
    maxAge: 3600,
  });
}

/** addLandingLifecycle removes import copies after 7 days and old versions after 1, so the versioned bucket keeps no bytes. */
export function addLandingLifecycle(landing: s3.Bucket): void {
  const versions = { noncurrentVersionExpiration: Duration.days(1) };
  landing.addLifecycleRule({ id: 'imports', prefix: 'imports/', expiration: Duration.days(7), abortIncompleteMultipartUploadAfter: Duration.days(2), ...versions });
  landing.addLifecycleRule({ id: 'imports-markers', prefix: 'imports/', expiredObjectDeleteMarker: true });
  landing.addLifecycleRule({ id: 'uploads', prefix: 'uploads/', abortIncompleteMultipartUploadAfter: Duration.days(2), expiredObjectDeleteMarker: true, ...versions });
  landing.addLifecycleRule({ id: 'logwork', prefix: 'logwork/', expiration: Duration.days(2), ...versions });
  landing.addLifecycleRule({ id: 'logwork-markers', prefix: 'logwork/', expiredObjectDeleteMarker: true });
}
