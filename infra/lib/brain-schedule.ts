import * as events from 'aws-cdk-lib/aws-events';
import * as targets from 'aws-cdk-lib/aws-events-targets';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const BRAIN_CRON = { minute: '0', hour: '3', weekDay: 'MON' };

export function brainRuleName(config: StageConfig): string {
  return `ceap-${config.stage}-brain-weekly`;
}

export function addBrainSchedule(scope: Construct, config: StageConfig, handler: lambda.IFunction): events.Rule {
  return new events.Rule(scope, 'BrainWeekly', {
    ruleName: brainRuleName(config),
    description: 'Relearn every family brain once a week',
    schedule: events.Schedule.cron(BRAIN_CRON),
    targets: [new targets.LambdaFunction(handler, { event: events.RuleTargetInput.fromObject({ learnBrains: 'weekly' }), retryAttempts: 0 })],
  });
}
