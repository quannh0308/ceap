import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { FoundationStack } from '../lib/foundation-stack';
import { env, expectNagClean, newCheckedApp, testConfig } from './helpers';

function build(app: App): FoundationStack {
  return new FoundationStack(app, 'ceap-test-foundation', { env, config: testConfig });
}

const template = Template.fromStack(build(new App()));

test('creates one KMS key with rotation and a stage alias', () => {
  template.resourceCountIs('AWS::KMS::Key', 1);
  template.hasResourceProperties('AWS::KMS::Key', { EnableKeyRotation: true });
  template.hasResourceProperties('AWS::KMS::Alias', { AliasName: 'alias/ceap-test' });
});

test.each(['landing', 'artifacts'])('the %s bucket is KMS encrypted and private', (purpose) => {
  template.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: `ceap-test-${purpose}-123456789012`,
    BucketEncryption: {
      ServerSideEncryptionConfiguration: [
        Match.objectLike({
          ServerSideEncryptionByDefault: { SSEAlgorithm: 'aws:kms', KMSMasterKeyID: Match.anyValue() },
        }),
      ],
    },
    PublicAccessBlockConfiguration: {
      BlockPublicAcls: true,
      BlockPublicPolicy: true,
      IgnorePublicAcls: true,
      RestrictPublicBuckets: true,
    },
  });
});

test('every bucket denies requests without TLS', () => {
  const policies = template.findResources('AWS::S3::BucketPolicy');
  expect(Object.keys(policies)).toHaveLength(2);
  for (const policy of Object.values(policies)) {
    expect(policy.Properties.PolicyDocument.Statement).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          Effect: 'Deny',
          Condition: { Bool: { 'aws:SecureTransport': 'false' } },
        }),
      ]),
    );
  }
});

test('the user pool has self sign-up off and a strong password policy', () => {
  template.hasResourceProperties('AWS::Cognito::UserPool', {
    UserPoolName: 'ceap-test-users',
    AdminCreateUserConfig: { AllowAdminCreateUserOnly: true },
    Policies: {
      PasswordPolicy: Match.objectLike({
        MinimumLength: 12,
        RequireLowercase: true,
        RequireUppercase: true,
        RequireNumbers: true,
      }),
    },
  });
});

test('the user pool has one approvers group that gates app installs', () => {
  template.resourceCountIs('AWS::Cognito::UserPoolGroup', 1);
  template.hasResourceProperties('AWS::Cognito::UserPoolGroup', { GroupName: 'approvers', UserPoolId: Match.anyValue() });
});

test('the app client signs in with a password and has no secret', () => {
  template.hasResourceProperties('AWS::Cognito::UserPoolClient', {
    ClientName: 'ceap-test-cli',
    GenerateSecret: false,
    ExplicitAuthFlows: Match.arrayWith(['ALLOW_USER_PASSWORD_AUTH']),
  });
});

test('the monthly budget emails the alarm address at 80% and 100%', () => {
  const subscriber = [{ SubscriptionType: 'EMAIL', Address: 'ops@example.com' }];
  template.hasResourceProperties('AWS::Budgets::Budget', {
    Budget: {
      BudgetName: 'ceap-test-monthly',
      BudgetType: 'COST',
      TimeUnit: 'MONTHLY',
      BudgetLimit: { Amount: 20, Unit: 'USD' },
    },
    NotificationsWithSubscribers: [
      { Notification: Match.objectLike({ Threshold: 80, ThresholdType: 'PERCENTAGE' }), Subscribers: subscriber },
      { Notification: Match.objectLike({ Threshold: 100, ThresholdType: 'PERCENTAGE' }), Subscribers: subscriber },
    ],
  });
});

test('exports the outputs the CLI reads', () => {
  for (const key of ['UserPoolId', 'UserPoolClientId', 'LandingBucket', 'ArtifactsBucket']) {
    template.hasOutput(key, {});
  }
});

test('passes cdk-nag AwsSolutions', () => {
  const app = newCheckedApp();
  build(app);
  expectNagClean(app);
});

test('a retain stage keeps the key, buckets and user pool', () => {
  const stack = new FoundationStack(new App(), 'ceap-test-foundation', {
    env,
    config: { ...testConfig, removal: 'retain' },
  });
  const retained = Template.fromStack(stack);
  for (const type of ['AWS::KMS::Key', 'AWS::S3::Bucket', 'AWS::Cognito::UserPool']) {
    retained.allResources(type, { DeletionPolicy: 'Retain' });
  }
  retained.resourceCountIs('Custom::S3AutoDeleteObjects', 0);
});

test('the landing bucket lets the web page post and put parts and read their ETag', () => {
  const withWeb = Template.fromStack(new FoundationStack(new App(), 'ceap-test-foundation', { env, config: testConfig, webUrl: 'https://web.example.com' }));
  withWeb.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: 'ceap-test-landing-123456789012',
    CorsConfiguration: { CorsRules: [{ AllowedOrigins: ['https://web.example.com'], AllowedMethods: ['POST', 'PUT'], AllowedHeaders: ['*'], ExposedHeaders: ['ETag'], MaxAge: 3600 }] },
  });
  template.hasResourceProperties('AWS::S3::Bucket', { BucketName: 'ceap-test-landing-123456789012', CorsConfiguration: Match.absent() });
});
