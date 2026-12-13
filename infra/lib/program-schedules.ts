import { Aws } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import { Construct } from 'constructs';
import { StageConfig } from './stage-config';

export function apiFunctionArn(config: StageConfig): string {
  return `arn:${Aws.PARTITION}:lambda:${config.region}:${config.account}:function:ceap-${config.stage}-api`;
}

export function programScheduleArns(config: StageConfig): string {
  return `arn:${Aws.PARTITION}:scheduler:${config.region}:${config.account}:schedule/default/ceap-${config.stage}-program-*`;
}

export class ProgramSchedules extends Construct {
  readonly role: iam.Role;

  constructor(scope: Construct, id: string, config: StageConfig) {
    super(scope, id);
    this.role = new iam.Role(this, 'Role', {
      roleName: `ceap-${config.stage}-program-scheduler-${config.region}`,
      assumedBy: new iam.ServicePrincipal('scheduler.amazonaws.com', { conditions: { StringEquals: { 'aws:SourceAccount': config.account } } }),
    });
    this.role.addToPolicy(new iam.PolicyStatement({ actions: ['lambda:InvokeFunction'], resources: [apiFunctionArn(config)] }));
  }

  buildApiStatements(config: StageConfig): iam.PolicyStatement[] {
    return [
      new iam.PolicyStatement({ actions: ['scheduler:CreateSchedule', 'scheduler:UpdateSchedule', 'scheduler:DeleteSchedule'], resources: [programScheduleArns(config)] }),
      new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [this.role.roleArn], conditions: { StringEquals: { 'iam:PassedToService': 'scheduler.amazonaws.com' } } }),
    ];
  }
}
