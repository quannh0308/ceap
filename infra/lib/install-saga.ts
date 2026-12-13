import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as s3 from 'aws-cdk-lib/aws-s3';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import { Construct } from 'constructs';
import { buildAppArns } from './app-templates';
import { StageConfig } from './stage-config';

export interface InstallSagaProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  artifacts: s3.IBucket;
  code: lambda.Code;
  deployerRoleArn: string;
  codePrefix: string;
  removalPolicy: RemovalPolicy;
}

export const FORWARD = [
  { state: 'Record', step: 'record', undoFrom: 'DeleteRecord' },
  { state: 'CreateStack', step: 'createStack', undoFrom: 'DeleteStack' },
  { state: 'PutSecrets', step: 'putSecrets', undoFrom: 'DeleteSecrets' },
  { state: 'MarkInstalled', step: 'markInstalled', undoFrom: 'DeleteSecrets' },
];

export const UNDO = [
  { state: 'DeleteSecrets', step: 'deleteSecrets', next: 'DeleteStack' },
  { state: 'DeleteStack', step: 'deleteStack', next: 'WaitStackGone' },
  { state: 'DeleteRecord', step: 'deleteRecord', next: 'MarkFailed' },
];

const RETRY = [{ ErrorEquals: ['Lambda.ServiceException', 'Lambda.TooManyRequestsException', 'Lambda.SdkClientException'], IntervalSeconds: 2, MaxAttempts: 3, BackoffRate: 2 }];

function invoke(fn: string, step: string, next: string, extra: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke', Retry: RETRY, Next: next,
    Arguments: { FunctionName: fn, Payload: `{% $merge([$ev, {'step': '${step}'}]) %}` },
    Output: '{% $states.result.Payload %}', ...extra,
  };
}

function catchTo(next: string, assign: Record<string, string>): Record<string, unknown> {
  return { Catch: [{ ErrorEquals: ['States.ALL'], Assign: assign, Next: next }] };
}

function buildForward(fn: string): Record<string, unknown> {
  const states: Record<string, unknown> = {};
  FORWARD.forEach((f, i) => {
    const next = f.step === 'createStack' ? 'WaitStack' : FORWARD[i + 1]?.state ?? 'Installed';
    states[f.state] = invoke(fn, f.step, next, catchTo(f.undoFrom, { failedStep: f.step, reason: '{% $states.errorOutput.Cause %}' }));
  });
  states.WaitStack = { Type: 'Wait', Seconds: 10, Next: 'CheckStack' };
  states.CheckStack = invoke(fn, 'checkStack', 'StackReady', catchTo('DeleteStack', { failedStep: 'createStack', reason: '{% $states.errorOutput.Cause %}' }));
  states.StackReady = {
    Type: 'Choice', Default: 'StackFailed',
    Choices: [
      { Condition: "{% $states.input.stackStatus = 'CREATE_COMPLETE' %}", Next: 'PutSecrets' },
      { Condition: "{% $states.input.stackStatus = 'CREATE_IN_PROGRESS' %}", Next: 'WaitStack' },
    ],
  };
  states.StackFailed = { Type: 'Pass', Assign: { failedStep: 'createStack', reason: "{% $states.input.stackStatus & ': ' & $states.input.reason %}" }, Next: 'DeleteStack' };
  states.Installed = { Type: 'Succeed' };
  return states;
}

function buildUndo(fn: string): Record<string, unknown> {
  const states: Record<string, unknown> = {};
  for (const u of UNDO) states[u.state] = invoke(fn, u.step, u.next, catchTo(u.next, { cleanup: '{% true %}' }));
  states.WaitStackGone = { Type: 'Wait', Seconds: 10, Next: 'CheckStackGone' };
  states.CheckStackGone = invoke(fn, 'checkStackGone', 'StackGone', catchTo('DeleteRecord', { cleanup: '{% true %}' }));
  states.StackGone = {
    Type: 'Choice', Default: 'WaitStackGone',
    Choices: [
      { Condition: "{% $states.input.stackStatus = 'DELETE_COMPLETE' %}", Next: 'DeleteRecord' },
      { Condition: "{% $states.input.stackStatus = 'DELETE_FAILED' %}", Next: 'DeleteRecord', Assign: { cleanup: '{% true %}' } },
    ],
  };
  states.MarkFailed = {
    Type: 'Task', Resource: 'arn:aws:states:::lambda:invoke', Retry: RETRY, Next: 'InstallFailed',
    Arguments: { FunctionName: fn, Payload: "{% $merge([$ev, {'step': 'markFailed', 'failedStep': $failedStep, 'reason': $reason, 'cleanupFailed': $cleanup}]) %}" },
    Catch: [{ ErrorEquals: ['States.ALL'], Next: 'InstallFailed' }],
  };
  states.InstallFailed = { Type: 'Fail', Error: 'InstallFailed', Cause: 'The install failed and its steps were undone' };
  return states;
}

export function buildSagaDefinition(fn: string): Record<string, unknown> {
  return {
    QueryLanguage: 'JSONata', StartAt: 'Start',
    States: {
      Start: { Type: 'Pass', Assign: { ev: '{% $states.input %}', failedStep: '', reason: '', cleanup: '{% false %}' }, Next: 'Record' },
      ...buildForward(fn),
      ...buildUndo(fn),
    },
  };
}

export class InstallSaga extends Construct {
  readonly stateMachine: sfn.StateMachine;
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: InstallSagaProps) {
    super(scope, id);
    const name = `ceap-${props.config.stage}-installer`;
    this.fn = this.createFunction(props, name);
    const logGroup = new logs.LogGroup(this, 'SagaLogs', {
      logGroupName: `/aws/vendedlogs/states/ceap-${props.config.stage}-install`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy,
    });
    this.stateMachine = new sfn.StateMachine(this, 'StateMachine', {
      stateMachineName: `ceap-${props.config.stage}-install`,
      definitionBody: sfn.DefinitionBody.fromString(JSON.stringify(buildSagaDefinition(this.fn.functionArn))),
      timeout: Duration.minutes(30), tracingEnabled: true,
      logs: { destination: logGroup, level: sfn.LogLevel.ALL, includeExecutionData: false },
    });
    this.fn.grantInvoke(this.stateMachine);
    Validations.of(this.stateMachine.role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'X-Ray and log delivery need *, and the installer invoke covers its versions.' });
  }

  private createFunction(props: InstallSagaProps, name: string): lambda.Function {
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { roleName: `${name}-${props.config.region}`, assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [logGroup.logGroupArn] }));
    for (const st of buildInstallerStatements(props)) role.addToPolicy(st);
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:PutItem', 'dynamodb:UpdateItem', 'dynamodb:DeleteItem', 'dynamodb:Query'], resources: [props.table.tableArn],
      conditions: { 'ForAllValues:StringLike': { 'dynamodb:LeadingKeys': [`INSTALL#${props.config.stage}`, 'APP#*'] } },
    }));
    Validations.of(role).acknowledge({ id: 'AwsSolutions-IAM5', reason: 'Wildcards cover only the ceap-<stage>-app- stacks, the app secrets, the apps/ code prefix and the table index.' });
    return new lambda.Function(this, 'Fn', {
      functionName: name, runtime: lambda.Runtime.PROVIDED_AL2023, architecture: lambda.Architecture.ARM_64, tracing: lambda.Tracing.ACTIVE,
      handler: 'bootstrap', code: props.code, memorySize: 256, timeout: Duration.minutes(1), role, logGroup,
      environment: {
        CEAP_STAGE: props.config.stage, CEAP_TABLE_NAME: props.table.tableName, CEAP_ARTIFACTS_BUCKET: props.artifacts.bucketName,
        CEAP_APP_CODE_PREFIX: props.codePrefix, CEAP_APP_DEPLOYER_ROLE: props.deployerRoleArn,
      },
    });
  }
}

export function buildInstallerStatements(props: InstallSagaProps): iam.PolicyStatement[] {
  const arns = buildAppArns(props.config);
  return [
    new iam.PolicyStatement({ actions: ['cloudformation:CreateStack', 'cloudformation:DeleteStack', 'cloudformation:DescribeStacks'], resources: [arns.stacks] }),
    new iam.PolicyStatement({ actions: ['iam:PassRole'], resources: [props.deployerRoleArn] }),
    new iam.PolicyStatement({ actions: ['s3:GetObject'], resources: [props.artifacts.arnForObjects(`${props.codePrefix}*`)] }),
    new iam.PolicyStatement({ actions: ['secretsmanager:CreateSecret', 'secretsmanager:RestoreSecret', 'secretsmanager:PutSecretValue', 'secretsmanager:DeleteSecret', 'secretsmanager:DescribeSecret'], resources: [arns.secrets] }),
    new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }),
  ];
}
