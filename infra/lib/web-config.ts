import { Duration, Stack, Validations } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as s3deploy from 'aws-cdk-lib/aws-s3-deployment';
import { Construct } from 'constructs';
import type { WebAccess } from './control-stack';
import { StageConfig } from './stage-config';

export function buildCors(webUrl: string): apigw.CorsPreflightOptions {
  return {
    allowOrigins: [webUrl],
    allowMethods: [apigw.CorsHttpMethod.ANY],
    allowHeaders: ['Authorization', 'Content-Type'],
    maxAge: Duration.hours(1),
  };
}

export function publishWebConfig(scope: Construct, web: WebAccess, apiUrl: string, config: StageConfig, runMachineArn: string): void {
  const body = {
    stage: config.stage,
    apiUrl,
    region: config.region,
    runMachineArn,
    clientId: web.clientId,
    hostedUiDomain: web.hostedUiDomain,
    redirectUri: `${web.url}/callback`,
  };
  const deployment = new s3deploy.BucketDeployment(scope, 'WebConfig', {
    sources: [s3deploy.Source.jsonData('config.json', body)],
    destinationBucket: web.bucket,
    prune: false,
  });
  acknowledgeDeploymentLambda(deployment);
}

export function acknowledgeDeploymentLambda(deployment: Construct): void {
  const stack = Stack.of(deployment);
  const lambdas = stack.node.children.filter((child) => child.node.id.startsWith('Custom::CDKBucketDeployment'));
  for (const target of lambdas) {
    for (const id of ['AwsSolutions-L1', 'AwsSolutions-IAM4', 'AwsSolutions-IAM5']) {
      Validations.of(target).acknowledge({ id, reason: 'The BucketDeployment Lambda, its runtime and its copy role come from aws-cdk-lib.' });
    }
  }
}
