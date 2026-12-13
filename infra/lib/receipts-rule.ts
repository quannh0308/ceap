import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as s3 from 'aws-cdk-lib/aws-s3';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const RECEIPTS_PATTERN = 'handoff/*.receipts.jsonl';

export function addReceiptsRule(scope: Construct, config: StageConfig, artifacts: s3.IBucket, handler: lambda.IFunction): events.Rule {
  handler.addToRolePolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [artifacts.arnForObjects(RECEIPTS_PATTERN)] }));
  return new events.Rule(scope, 'ReceiptsRule', {
    ruleName: `ceap-${config.stage}-receipts`,
    eventPattern: {
      source: ['aws.s3'],
      detailType: ['Object Created'],
      detail: { bucket: { name: [artifacts.bucketName] }, object: { key: [{ wildcard: RECEIPTS_PATTERN }] } },
    },
    targets: [new targets.LambdaFunction(handler, {
      event: events.RuleTargetInput.fromObject({ receiptsFile: events.EventField.fromPath('$.detail.object.key') }),
      retryAttempts: 2,
    })],
  });
}
