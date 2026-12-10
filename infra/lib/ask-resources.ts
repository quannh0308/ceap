import { RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as secretsmanager from 'aws-cdk-lib/aws-secretsmanager';
import * as ses from 'aws-cdk-lib/aws-ses';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const PUBLIC_ROUTES: [string, apigw.HttpMethod][] = [
  ['/answer', apigw.HttpMethod.GET],
  ['/results', apigw.HttpMethod.POST],
];

export const TEST_WEBHOOK_PATH = '/test/webhook';

export function listPublicRoutes(config: StageConfig): [string, apigw.HttpMethod][] {
  if (config.stage === 'prod') {
    return PUBLIC_ROUTES;
  }
  return [...PUBLIC_ROUTES, [TEST_WEBHOOK_PATH, apigw.HttpMethod.POST]];
}

export function answerKeyName(config: StageConfig): string {
  return `ceap/${config.stage}/answer-token-key`;
}

export interface AskResourcesProps {
  config: StageConfig;
  key: kms.IKey;
  removalPolicy: RemovalPolicy;
}

export class AskResources extends Construct {
  readonly answerKey: secretsmanager.Secret;
  readonly configSet: ses.ConfigurationSet;

  constructor(scope: Construct, id: string, props: AskResourcesProps) {
    super(scope, id);
    const { config } = props;
    this.answerKey = new secretsmanager.Secret(this, 'AnswerTokenKey', {
      secretName: answerKeyName(config),
      encryptionKey: props.key,
      generateSecretString: { passwordLength: 64, excludePunctuation: true },
      removalPolicy: props.removalPolicy,
    });
    Validations.of(this.answerKey).acknowledge({
      id: 'AwsSolutions-SMG4',
      reason: 'The key signs answer tokens that stay valid for 14 days; rotating it would void every open ask, so it rotates by a new key id instead.',
    });
    this.configSet = new ses.ConfigurationSet(this, 'Asks', {
      configurationSetName: `ceap-${config.stage}-asks`,
      sendingEnabled: true,
    });
  }
}
