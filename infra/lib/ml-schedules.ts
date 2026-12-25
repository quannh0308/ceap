import * as iam from 'aws-cdk-lib/aws-iam';
import * as scheduler from 'aws-cdk-lib/aws-scheduler';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import type { RankedProgram } from './ml-stack';
import { apiFunctionArn } from './program-schedules';
import { StageConfig } from './stage-config';

export const TRAIN_CRON = 'cron(0 3 ? * MON *)';
export const SCORE_CRON = 'cron(0 2 * * ? *)';
export const RECIPE_TICK = 'rate(15 minutes)';
export const RECIPE_FILER = 'rate(1 hour)';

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
    role.addToPolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [apiFunctionArn(config)] }));
    for (const p of props.programs) {
      this.addSchedule(`${p.program}Train`, `ceap-${config.stage}-train-${p.program}`, TRAIN_CRON, {
        arn: props.stateMachine.stateMachineArn, roleArn: role.roleArn, input: JSON.stringify({ model: p.model, program: p.program }),
      });
    }
    this.addSchedule('RecipeTick', `ceap-${config.stage}-recipe-tick`, RECIPE_TICK, {
      arn: apiFunctionArn(config), roleArn: role.roleArn, input: JSON.stringify({ recipeTick: 'tick' }),
    });
    this.addSchedule('RecipeFiler', `ceap-${config.stage}-recipe-filer`, RECIPE_FILER, {
      arn: apiFunctionArn(config), roleArn: role.roleArn, input: JSON.stringify({ fileRecipes: 'hourly' }),
    }, 3);
    this.addSchedule('Score', `ceap-${config.stage}-score-daily`, SCORE_CRON, {
      arn: apiFunctionArn(config), roleArn: role.roleArn, input: JSON.stringify({ scoreDaily: { job: props.scoreJobName, programs: props.programs } }),
    });
  }

  private addSchedule(id: string, name: string, cron: string, target: { arn: string; roleArn: string; input: string }, retries = 0): void {
    new scheduler.CfnSchedule(this, id, {
      name,
      scheduleExpression: cron,
      scheduleExpressionTimezone: 'UTC',
      flexibleTimeWindow: { mode: 'OFF' },
      target: { ...target, retryPolicy: { maximumRetryAttempts: retries } },
    });
  }
}
