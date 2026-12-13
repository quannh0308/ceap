import { Duration, Stack, StackProps, Validations } from 'aws-cdk-lib';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { FEATURES_PREFIX, MODELS_PREFIX } from './ingest-jobs';
import { MlSchedules } from './ml-schedules';
import { StageConfig } from './stage-config';
import { buildTrainStates } from './train-states';

export const TRAIN_TIMEOUT_SECONDS = 3 * 3600;
export const TRAIN_INSTANCE = 'ml.m5.large';
export const TRAIN_MAX_SECONDS = 3600;

export interface RankedProgram {
  program: string;
  model: string;
  dataset: string;
  featuresSql: string;
  label: string;
  budgetPerDay: number;
  minLift: number;
  serving: string;
}

export interface MlStackProps extends StackProps {
  config: StageConfig;
  key: kms.IKey;
  artifacts: s3.IBucket;
  featuresJobName: string;
  trainJobName: string;
  scoreJobName: string;
  programs: RankedProgram[];
}

export function trainMachineName(config: StageConfig): string {
  return `ceap-${config.stage}-train`;
}

export class MlStack extends Stack {
  readonly stateMachine: sfn.StateMachine;
  readonly sagemakerRole: iam.Role;

  constructor(scope: Construct, id: string, props: MlStackProps) {
    super(scope, id, props);
    const { config } = props;
    this.sagemakerRole = this.createSageMakerRole(props);
    const logGroup = new logs.LogGroup(this, 'TrainLogs', {
      logGroupName: `/aws/vendedlogs/states/${trainMachineName(config)}`,
      retention: logs.RetentionDays.ONE_MONTH,
    });
    this.stateMachine = new sfn.StateMachine(this, 'TrainMachine', {
      stateMachineName: trainMachineName(config),
      queryLanguage: sfn.QueryLanguage.JSONATA,
      definitionBody: sfn.DefinitionBody.fromChainable(buildTrainStates(this, { ...props, sagemakerRole: this.sagemakerRole })),
      timeout: Duration.seconds(TRAIN_TIMEOUT_SECONDS),
      tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: true },
    });
    this.grantWorkflow(props);
    new MlSchedules(this, 'Schedules', { config, stateMachine: this.stateMachine, scoreJobName: props.scoreJobName, programs: props.programs });
  }

  private createSageMakerRole(props: MlStackProps): iam.Role {
    const role = new iam.Role(this, 'SageMakerRole', {
      roleName: `ceap-${props.config.stage}-sagemaker-${props.config.region}`,
      assumedBy: new iam.ServicePrincipal('sagemaker.amazonaws.com'),
    });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${FEATURES_PREFIX}*`)] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:GetObject', 's3:PutObject'], resources: [props.artifacts.arnForObjects(`${MODELS_PREFIX}*`)] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:PutObject'], resources: [props.artifacts.arnForObjects(`${FEATURES_PREFIX}*/predictions/*`)] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['s3:ListBucket'], resources: [props.artifacts.bucketArn] }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey', 'kms:Encrypt'], resources: [props.key.keyArn] }));
    role.addToPolicy(volumeGrant(props.key));
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'cloudwatch:PutMetricData', 'ecr:GetAuthorizationToken'],
      resources: ['*'],
    }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['ecr:BatchGetImage', 'ecr:GetDownloadUrlForLayer'], resources: ['arn:aws:ecr:*:*:repository/sagemaker-xgboost'] }));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'SageMaker reads only the features prefix and writes only the models prefix and validation predictions; logs, metrics and the ECR token need *, and the built-in XGBoost image lives in an AWS-owned account.',
    });
    return role;
  }

  private grantWorkflow(props: MlStackProps): void {
    const { config } = props;
    const arn = (service: string, resource: string) => `arn:aws:${service}:${config.region}:${config.account}:${resource}`;
    const role = this.stateMachine.role;
    role.addToPrincipalPolicy(new iam.PolicyStatement({
      actions: ['sagemaker:CreateTrainingJob', 'sagemaker:DescribeTrainingJob', 'sagemaker:StopTrainingJob', 'sagemaker:CreateTransformJob',
        'sagemaker:DescribeTransformJob', 'sagemaker:StopTransformJob', 'sagemaker:CreateModel', 'sagemaker:DeleteModel', 'sagemaker:AddTags'],
      resources: [arn('sagemaker', 'training-job/ceap-*'), arn('sagemaker', 'transform-job/ceap-*'), arn('sagemaker', 'model/ceap-*')],
    }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [this.sagemakerRole.roleArn] }));
    role.addToPrincipalPolicy(new iam.PolicyStatement({
      actions: ['events:PutTargets', 'events:PutRule', 'events:DescribeRule'],
      resources: [arn('events', 'rule/StepFunctionsGetEventsForSageMaker*')],
    }));
    props.key.grantEncryptDecrypt(this.stateMachine);
    this.stateMachine.addToRolePolicy(volumeGrant(props.key));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'SageMaker job and model names carry the ceap- prefix and a per-run suffix, Step Functions manages its SageMaker event rules by prefix, Glue job runs and the model items need wildcards, and X-Ray and log delivery need *.',
    });
  }
}

export function volumeGrant(key: kms.IKey): iam.PolicyStatement {
  return new iam.PolicyStatement({
    actions: ['kms:CreateGrant', 'kms:DescribeKey'],
    resources: [key.keyArn],
    conditions: { Bool: { 'kms:GrantIsForAWSResource': 'true' } },
  });
}
