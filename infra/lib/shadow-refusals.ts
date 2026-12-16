import * as iam from 'aws-cdk-lib/aws-iam';
import * as logs from 'aws-cdk-lib/aws-logs';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const SHADOW_METRIC = 'ShadowRefusals';

export function shadowNamespace(config: StageConfig): string {
  return `ceap-${config.stage}/access`;
}

export function addShadowRefusalFilter(scope: Construct, id: string, logGroup: logs.ILogGroup, config: StageConfig): logs.MetricFilter {
  return new logs.MetricFilter(scope, id, {
    logGroup,
    filterPattern: logs.FilterPattern.stringValue('$.msg', '=', 'access_denied_shadow'),
    metricNamespace: shadowNamespace(config),
    metricName: SHADOW_METRIC,
    metricValue: '1',
    dimensions: { operation: '$.operation' },
  });
}

export function buildShadowReadStatement(): iam.PolicyStatement {
  return new iam.PolicyStatement({ actions: ['cloudwatch:GetMetricData'], resources: ['*'] });
}
