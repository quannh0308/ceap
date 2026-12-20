import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { buildContentSecurityPolicy } from '../lib/web-stack';
import { buildStacks, expectNagClean, newCheckedApp } from './helpers';

const stacks = buildStacks(new App());
const web = Template.fromStack(stacks.web);
const foundation = Template.fromStack(stacks.foundation);
const control = Template.fromStack(stacks.control);

test('the GUI bucket blocks all public access', () => {
  web.hasResourceProperties('AWS::S3::Bucket', {
    BucketName: 'ceap-test-web-123456789012',
    PublicAccessBlockConfiguration: {
      BlockPublicAcls: true,
      BlockPublicPolicy: true,
      IgnorePublicAcls: true,
      RestrictPublicBuckets: true,
    },
  });
});

test('CloudFront reads the bucket through origin access control', () => {
  web.resourceCountIs('AWS::CloudFront::OriginAccessControl', 1);
  web.hasResourceProperties('AWS::CloudFront::Distribution', {
    DistributionConfig: Match.objectLike({
      DefaultRootObject: 'index.html',
      Origins: [Match.objectLike({ OriginAccessControlId: Match.anyValue() })],
      DefaultCacheBehavior: Match.objectLike({ ViewerProtocolPolicy: 'redirect-to-https' }),
    }),
  });
});

test('the headers policy sets CSP, HSTS and nosniff', () => {
  web.hasResourceProperties('AWS::CloudFront::ResponseHeadersPolicy', {
    ResponseHeadersPolicyConfig: Match.objectLike({
      SecurityHeadersConfig: Match.objectLike({
        ContentSecurityPolicy: { ContentSecurityPolicy: buildContentSecurityPolicy('eu-west-1', 'ceap-test-landing-123456789012'), Override: true },
        StrictTransportSecurity: Match.objectLike({ AccessControlMaxAgeSec: 31536000, Override: true }),
        ContentTypeOptions: { Override: true },
      }),
    }),
  });
});

test('the build output is deployed without the mock worker', () => {
  web.resourceCountIs('Custom::CDKBucketDeployment', 1);
});

test('the web client uses the code flow with no secret', () => {
  foundation.hasResourceProperties('AWS::Cognito::UserPoolClient', {
    ClientName: 'ceap-test-web',
    GenerateSecret: false,
    AllowedOAuthFlows: ['code'],
    AllowedOAuthFlowsUserPoolClient: true,
    CallbackURLs: [Match.anyValue()],
  });
  foundation.hasResourceProperties('AWS::Cognito::UserPoolDomain', { Domain: 'ceap-test-123456789012' });
});

test('the web client keeps a sign-in for 7 days and may log out to the GUI', () => {
  foundation.hasResourceProperties('AWS::Cognito::UserPoolClient', {
    ClientName: 'ceap-test-web',
    RefreshTokenValidity: 7 * 24 * 60,
    LogoutURLs: [Match.anyValue()],
  });
});

test('the API allows CORS only for the CloudFront domain', () => {
  const apis = control.findResources('AWS::ApiGatewayV2::Api');
  const cors = Object.values(apis)[0].Properties.CorsConfiguration;
  expect(cors.AllowOrigins).toHaveLength(1);
  expect(JSON.stringify(cors.AllowOrigins)).toContain('ceap-test-web');
});

test('the control stack writes the GUI config file', () => {
  control.resourceCountIs('Custom::CDKBucketDeployment', 2);
  control.hasResourceProperties('Custom::CDKBucketDeployment', { DestinationBucketName: Match.anyValue(), Prune: false });
});

test('the content security policy allows only the API, the hosted UI and the landing bucket', () => {
  const csp = buildContentSecurityPolicy('us-east-1', 'ceap-test-landing-123456789012');
  expect(csp).toContain("default-src 'self'");
  expect(csp).toContain('https://*.execute-api.us-east-1.amazonaws.com');
  expect(csp).toContain('https://ceap-test-landing-123456789012.s3.us-east-1.amazonaws.com');
  expect(csp).not.toMatch(/https:\/\/\*\.s3/);
  expect(csp).not.toContain('*;');
});

test('cdk-nag passes on the web stack', () => {
  const app = newCheckedApp();
  buildStacks(app);
  expectNagClean(app);
});

test.each(['GET /datasets', 'GET /programs', 'GET /programs/{id}/runs', 'GET /tokens', 'POST /tokens', 'DELETE /tokens/{id}'])('the list route %s sits behind the JWT authorizer', (key) => {
  control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: key, AuthorizationType: 'JWT' });
});
