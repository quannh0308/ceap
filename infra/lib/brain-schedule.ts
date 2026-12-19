import { Duration } from 'aws-cdk-lib';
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

export const UNDERSTAND_RATE_MINUTES = 60;

export function understandRuleName(config: StageConfig): string {
  return `ceap-${config.stage}-understand-hourly`;
}

/** addUnderstandSchedule catches up every ready family whose cube or questions never ran, such as a version loaded before the ingest ran those steps. */
export function addUnderstandSchedule(scope: Construct, config: StageConfig, handler: lambda.IFunction): events.Rule {
  return new events.Rule(scope, 'UnderstandHourly', {
    ruleName: understandRuleName(config),
    description: 'Build the missing cube and questions of every ready family',
    schedule: events.Schedule.rate(Duration.minutes(UNDERSTAND_RATE_MINUTES)),
    targets: [new targets.LambdaFunction(handler, { event: events.RuleTargetInput.fromObject({ understandAll: 'hourly' }), retryAttempts: 0 })],
  });
}
