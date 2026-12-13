import { Duration } from 'aws-cdk-lib';
import * as apigw from 'aws-cdk-lib/aws-apigatewayv2';
import * as cloudwatch from 'aws-cdk-lib/aws-cloudwatch';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as sqs from 'aws-cdk-lib/aws-sqs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export interface OpsDashboardProps {
  config: StageConfig;
  api: apigw.HttpApi;
  functions: Record<string, lambda.Function>;
  queue: sqs.IQueue;
  deadLetters: sqs.IQueue;
  appCallLogs: string[];
}

const PERIOD = Duration.minutes(5);

export const APP_CALL_QUERY = 'fields status | filter msg = "app call" | stats count() as calls by status';

function buildServiceWidgets(functions: Record<string, lambda.Function>): cloudwatch.IWidget[] {
  const entries = Object.entries(functions);
  const errors = entries.map(([name, fn]) => fn.metricErrors({ period: PERIOD, label: name }));
  const calls = entries.map(([name, fn]) => fn.metricInvocations({ period: PERIOD, label: name }));
  const p95 = entries.map(([name, fn]) => fn.metricDuration({ period: PERIOD, statistic: 'p95', label: name }));
  return [
    new cloudwatch.GraphWidget({ title: 'Invocations per service', left: calls, width: 8 }),
    new cloudwatch.GraphWidget({ title: 'Errors per service', left: errors, width: 8 }),
    new cloudwatch.GraphWidget({ title: 'p95 latency per service (ms)', left: p95, width: 8 }),
  ];
}

function buildApiWidget(api: apigw.HttpApi): cloudwatch.IWidget {
  return new cloudwatch.GraphWidget({
    title: 'API requests and errors',
    left: [api.metricCount({ period: PERIOD, label: 'requests' })],
    right: [api.metricServerError({ period: PERIOD, label: '5xx' }), api.metricClientError({ period: PERIOD, label: '4xx' })],
    width: 12,
  });
}

function buildQueueWidget(queue: sqs.IQueue, deadLetters: sqs.IQueue): cloudwatch.IWidget {
  return new cloudwatch.GraphWidget({
    title: 'Work queue depth and DLQ size',
    left: [queue.metricApproximateNumberOfMessagesVisible({ period: PERIOD, label: 'queue depth', statistic: 'Maximum' })],
    right: [deadLetters.metricApproximateNumberOfMessagesVisible({ period: PERIOD, label: 'DLQ size', statistic: 'Maximum' })],
    width: 12,
  });
}

export class OpsDashboard extends Construct {
  readonly dashboard: cloudwatch.Dashboard;

  constructor(scope: Construct, id: string, props: OpsDashboardProps) {
    super(scope, id);
    this.dashboard = new cloudwatch.Dashboard(this, 'Dashboard', {
      dashboardName: `ceap-${props.config.stage}`,
      defaultInterval: Duration.days(1),
    });
    this.dashboard.addWidgets(...buildServiceWidgets(props.functions));
    this.dashboard.addWidgets(buildApiWidget(props.api), buildQueueWidget(props.queue, props.deadLetters));
    this.dashboard.addWidgets(new cloudwatch.LogQueryWidget({
      title: 'App call outcomes', logGroupNames: props.appCallLogs, queryString: APP_CALL_QUERY, width: 24,
      view: cloudwatch.LogQueryVisualizationType.BAR,
    }));
  }
}
