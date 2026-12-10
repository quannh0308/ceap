import * as iam from 'aws-cdk-lib/aws-iam';
import * as scheduler from 'aws-cdk-lib/aws-scheduler';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export const SCHEDULES = [
  { name: 'replay', cron: 'cron(30 1 * * ? *)' },
  { name: 'outcomes', cron: 'cron(0 2 * * ? *)' },
];

export interface OutcomeSchedulesProps {
  config: StageConfig;
  jobNames: string[];
}

export class OutcomeSchedules extends Construct {
  constructor(scope: Construct, id: string, props: OutcomeSchedulesProps) {
    super(scope, id);
    const { config } = props;
    const jobArn = (job: string) => `arn:aws:glue:${config.region}:${config.account}:job/${job}`;
    const role = new iam.Role(this, 'Role', {
      roleName: `ceap-${config.stage}-outcomes-schedule-${config.region}`,
      assumedBy: new iam.ServicePrincipal('scheduler.amazonaws.com'),
    });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['glue:StartJobRun'], resources: props.jobNames.map(jobArn) }));
    SCHEDULES.forEach(({ name, cron }, n) => {
      new scheduler.CfnSchedule(this, `${name}Schedule`, {
        name: `ceap-${config.stage}-${name}-daily`,
        scheduleExpression: cron,
        scheduleExpressionTimezone: 'UTC',
        flexibleTimeWindow: { mode: 'OFF' },
        target: {
          arn: 'arn:aws:scheduler:::aws-sdk:glue:startJobRun',
          roleArn: role.roleArn,
          input: JSON.stringify({ JobName: props.jobNames[n] }),
          retryPolicy: { maximumRetryAttempts: 0 },
        },
      });
    });
  }
}
