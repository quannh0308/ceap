import { App } from 'aws-cdk-lib';
import { Match, Template } from 'aws-cdk-lib/assertions';
import { DEV_LOGIN_ROUTE, DEV_LOGIN_THROTTLE } from '../lib/dev-login';
import { MCP_THROTTLE } from '../lib/control-stack';
import { buildStacks, expectNagClean, newCheckedApp, testConfig } from './helpers';

const devConfig = { ...testConfig, stage: 'dev' };

function templates(config = devConfig, app: App = new App()) {
  const stacks = buildStacks(app, config);
  return { control: Template.fromStack(stacks.control), foundation: Template.fromStack(stacks.foundation) };
}

describe('on the dev stage', () => {
  const { control, foundation } = templates();

  test('POST /dev/login is open, so the short pair itself is the credential', () => {
    control.hasResourceProperties('AWS::ApiGatewayV2::Route', { RouteKey: DEV_LOGIN_ROUTE, AuthorizationType: 'NONE' });
  });

  test('the route is throttled next to the MCP route', () => {
    control.hasResourceProperties('AWS::ApiGatewayV2::Stage', {
      RouteSettings: { 'ANY /mcp': MCP_THROTTLE, [DEV_LOGIN_ROUTE]: DEV_LOGIN_THROTTLE },
    });
  });

  test('the function reads only the admin login secret and signs in only to the stage pool', () => {
    control.hasResourceProperties('AWS::Lambda::Function', {
      FunctionName: 'ceap-dev-dev-login',
      Environment: { Variables: Match.objectLike({ CEAP_LOGIN_SECRET: 'ceap/dev/admin-login' }) },
    });
    control.hasResourceProperties('AWS::IAM::Policy', {
      PolicyDocument: {
        Statement: Match.arrayWith([
          Match.objectLike({ Action: 'secretsmanager:GetSecretValue', Resource: 'arn:aws:secretsmanager:eu-west-1:123456789012:secret:ceap/dev/admin-login-*' }),
          Match.objectLike({ Action: 'cognito-idp:AdminInitiateAuth', Resource: Match.anyValue() }),
        ]),
      },
    });
  });

  test.each(['web', 'cli'])('the %s client allows the admin sign-in the function makes', (client) => {
    foundation.hasResourceProperties('AWS::Cognito::UserPoolClient', {
      ClientName: `ceap-dev-${client}`,
      ExplicitAuthFlows: Match.arrayWith(['ALLOW_ADMIN_USER_PASSWORD_AUTH']),
    });
  });

  test('cdk-nag passes', () => {
    const app = newCheckedApp();
    buildStacks(app, devConfig);
    expectNagClean(app);
  });
});

describe.each(['test', 'prod'])('on the %s stage', (stage) => {
  const { control, foundation } = templates({ ...testConfig, stage });

  test('there is no dev login route or function', () => {
    const routes = Object.values(control.findResources('AWS::ApiGatewayV2::Route')).map((r) => r.Properties.RouteKey);
    expect(routes.length).toBeGreaterThan(0);
    expect(routes).not.toContain(DEV_LOGIN_ROUTE);
    expect(Object.keys(control.findResources('AWS::Lambda::Function', { Properties: { FunctionName: `ceap-${stage}-dev-login` } }))).toHaveLength(0);
  });

  test('no client allows the admin sign-in', () => {
    const clients = Object.values(foundation.findResources('AWS::Cognito::UserPoolClient'));
    expect(clients).toHaveLength(2);
    expect(JSON.stringify(clients.map((c) => c.Properties.ExplicitAuthFlows ?? []))).not.toContain('ADMIN_USER_PASSWORD');
  });
});
