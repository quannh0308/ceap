import { Stack } from 'aws-cdk-lib';
import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface FixResourcesProps {
  config: StageConfig;
  executor: lambda.Function;
}

export function rerunJobArn(scope: Construct, config: StageConfig): string {
  return Stack.of(scope).formatArn({ service: 'glue', resource: 'job', resourceName: `ceap-${config.stage}-*` });
}

export class FixResources extends Construct {
  readonly rule: events.Rule;

  constructor(scope: Construct, id: string, props: FixResourcesProps) {
    super(scope, id);
    const { config, executor } = props;
    executor.addToRolePolicy(
      new iam.PolicyStatement({
        actions: ['glue:StartJobRun', 'glue:GetJobRun', 'glue:GetJobRuns', 'glue:GetJob'],
        resources: [rerunJobArn(this, config)],
      }),
    );
    this.rule = new events.Rule(this, 'GlueState', {
      ruleName: `ceap-${config.stage}-glue-job-state`,
      eventPattern: {
        source: ['aws.glue'],
        detailType: ['Glue Job State Change'],
        detail: { jobName: events.Match.prefix(`ceap-${config.stage}-`) },
      },
    });
    this.rule.addTarget(
      new targets.LambdaFunction(executor, {
        event: events.RuleTargetInput.fromObject({
          kind: 'fix',
          event: 'job_state',
          jobName: events.EventField.fromPath('$.detail.jobName'),
          jobRunId: events.EventField.fromPath('$.detail.jobRunId'),
          state: events.EventField.fromPath('$.detail.state'),
        }),
        retryAttempts: 3,
      }),
    );
  }
}
