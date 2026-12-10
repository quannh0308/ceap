import * as iam from 'aws-cdk-lib/aws-iam';
import * as scheduler from 'aws-cdk-lib/aws-scheduler';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import type { RankedProgram } from './ml-stack';
import { StageConfig } from './stage-config';

export const TRAIN_CRON = 'cron(0 3 ? * MON *)';
export const SCORE_CRON = 'cron(0 2 * * ? *)';

export interface MlSchedulesProps {
  config: StageConfig;
  stateMachine: sfn.IStateMachine;
  scoreJobName: string;
  programs: RankedProgram[];
}

export class MlSchedules extends Construct {
  constructor(scope: Construct, id: string, props: MlSchedulesProps) {
    super(scope, id);
    const { config } = props;
    const role = new iam.Role(this, 'Role', {
      roleName: `ceap-${config.stage}-ml-schedule-${config.region}`,
      assumedBy: new iam.ServicePrincipal('scheduler.amazonaws.com'),
    });
    props.stateMachine.grantStartExecution(role);
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['glue:StartJobRun'],
      resources: [`arn:aws:glue:${config.region}:${config.account}:job/${props.scoreJobName}`],
    }));
    for (const p of props.programs) {
      this.addSchedule(`${p.program}Train`, `ceap-${config.stage}-train-${p.program}`, TRAIN_CRON, {
        arn: props.stateMachine.stateMachineArn, roleArn: role.roleArn, input: JSON.stringify({ model: p.model, program: p.program }),
      });
    }
    this.addSchedule('Score', `ceap-${config.stage}-score-daily`, SCORE_CRON, {
      arn: 'arn:aws:scheduler:::aws-sdk:glue:startJobRun', roleArn: role.roleArn, input: JSON.stringify({ JobName: props.scoreJobName, Arguments: { '--programs_json': JSON.stringify(props.programs) } }),
    });
  }

  private addSchedule(id: string, name: string, cron: string, target: { arn: string; roleArn: string; input: string }): void {
    new scheduler.CfnSchedule(this, id, {
      name,
      scheduleExpression: cron,
      scheduleExpressionTimezone: 'UTC',
      flexibleTimeWindow: { mode: 'OFF' },
      target: { ...target, retryPolicy: { maximumRetryAttempts: 0 } },
    });
  }
}
