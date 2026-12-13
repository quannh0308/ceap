import { Duration } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as actions from 'aws-cdk-lib/aws-cloudwatch-actions';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as sns from 'aws-cdk-lib/aws-sns';
import * as subs from 'aws-cdk-lib/aws-sns-subscriptions';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const AVAILABILITY_TARGET = 0.999;
export const LATENCY_P95_MS = 300;
export const QUEUE_AGE_SECONDS = 15 * 60;

export interface SloAlarmsProps {
  config: StageConfig;
  key: kms.IKey;
  api: apigw.HttpApi;
  queues: sqs.IQueue[];
  deadLetters: sqs.IQueue[];
}

export function alarmPrefix(config: StageConfig): string {
  return `ceap-${config.stage}-`;
}

export class SloAlarms extends Construct {
  readonly topic: sns.Topic;
  readonly alarms: cloudwatch.Alarm[] = [];

  constructor(scope: Construct, id: string, props: SloAlarmsProps) {
    super(scope, id);
    const { config } = props;
    this.topic = new sns.Topic(this, 'Topic', { topicName: `ceap-${config.stage}-alarms`, enforceSSL: true, masterKey: props.key });
    this.topic.addSubscription(new subs.EmailSubscription(config.alarmEmail));
    this.addAvailability(props);
    this.addLatency(props);
    props.queues.forEach((q, i) => this.addQueueAge(props, q, i));
    props.deadLetters.forEach((q, i) => this.addDeadLetters(props, q, i));
  }

  private add(name: string, props: SloAlarmsProps, alarm: Omit<cloudwatch.AlarmProps, 'alarmName'>): void {
    const created = new cloudwatch.Alarm(this, name, { ...alarm, alarmName: `${alarmPrefix(props.config)}slo-${name}` });
    created.addAlarmAction(new actions.SnsAction(this.topic));
    this.alarms.push(created);
  }

  private addAvailability(props: SloAlarmsProps): void {
    const hour = Duration.hours(1);
    const availability = new cloudwatch.MathExpression({
      expression: 'IF(requests > 0, 1 - errors / requests, 1)',
      usingMetrics: { errors: props.api.metricServerError({ period: hour, statistic: 'Sum' }), requests: props.api.metricCount({ period: hour, statistic: 'Sum' }) },
      period: hour,
    });
    this.add('availability', props, {
      alarmDescription: 'The API answered fewer than 99.9% of requests without a server error over the last hour.',
      metric: availability, threshold: AVAILABILITY_TARGET, evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.LESS_THAN_THRESHOLD, treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
  }

  private addLatency(props: SloAlarmsProps): void {
    this.add('latency', props, {
      alarmDescription: 'The API p95 latency was above 300 ms over the last hour.',
      metric: props.api.metricLatency({ period: Duration.hours(1), statistic: 'p95' }), threshold: LATENCY_P95_MS, evaluationPeriods: 1,
      comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_THRESHOLD, treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
  }

  private addQueueAge(props: SloAlarmsProps, queue: sqs.IQueue, n: number): void {
    this.add(`queue-age-${n}`, props, {
      alarmDescription: 'Work has waited in a queue for more than 15 minutes.',
      metric: queue.metricApproximateAgeOfOldestMessage({ period: Duration.minutes(5), statistic: 'Maximum' }), threshold: QUEUE_AGE_SECONDS,
      evaluationPeriods: 1, comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_THRESHOLD, treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
  }

  private addDeadLetters(props: SloAlarmsProps, queue: sqs.IQueue, n: number): void {
    this.add(`dead-letters-${n}`, props, {
      alarmDescription: 'A message is waiting in a dead-letter queue.',
      metric: queue.metricApproximateNumberOfMessagesVisible({ period: Duration.minutes(5), statistic: 'Maximum' }), threshold: 1,
      evaluationPeriods: 1, comparisonOperator: cloudwatch.ComparisonOperator.GREATER_THAN_OR_EQUAL_TO_THRESHOLD, treatMissingData: cloudwatch.TreatMissingData.NOT_BREACHING,
    });
  }
}

export function buildAlarmReadStatement(config: StageConfig): iam.PolicyStatement {
  return new iam.PolicyStatement({
    actions: ['cloudwatch:DescribeAlarms'],
    resources: [`arn:aws:cloudwatch:${config.region}:${config.account}:alarm:${alarmPrefix(config)}*`],
  });
}
