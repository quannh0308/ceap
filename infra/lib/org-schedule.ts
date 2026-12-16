import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const ORG_DAILY_CRON = { minute: '30', hour: '4' };

export function orgDailyRuleName(config: StageConfig): string {
  return `ceap-${config.stage}-org-daily`;
}

export function addOrgDailySchedule(scope: Construct, config: StageConfig, handler: lambda.IFunction): events.Rule {
  return new events.Rule(scope, 'OrgDaily', {
    ruleName: orgDailyRuleName(config),
    description: 'Warn about grants that expire within 7 days, delete expired grants and release lost Glue reservations',
    schedule: events.Schedule.cron(ORG_DAILY_CRON),
    targets: [new targets.LambdaFunction(handler, { event: events.RuleTargetInput.fromObject({ orgDaily: 'daily' }), retryAttempts: 0 })],
  });
}

export function addGlueEndTarget(rule: events.Rule, handler: lambda.IFunction): void {
  rule.addTarget(new targets.LambdaFunction(handler, {
    event: events.RuleTargetInput.fromObject({
      glueEnded: {
        jobName: events.EventField.fromPath('$.detail.jobName'),
        jobRunId: events.EventField.fromPath('$.detail.jobRunId'),
        state: events.EventField.fromPath('$.detail.state'),
      },
    }),
    retryAttempts: 3,
  }));
}
