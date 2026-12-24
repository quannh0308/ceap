import { Duration, RemovalPolicy, Validations } from 'aws-cdk-lib';
import * as dynamodb from 'aws-cdk-lib/aws-dynamodb';
import * as iam from 'aws-cdk-lib/aws-iam';
import * as kms from 'aws-cdk-lib/aws-kms';
import * as lambda from 'aws-cdk-lib/aws-lambda';
import * as logs from 'aws-cdk-lib/aws-logs';
import * as sfn from 'aws-cdk-lib/aws-stepfunctions';
import * as tasks from 'aws-cdk-lib/aws-stepfunctions-tasks';
import { Construct } from 'constructs';
import { StageConfig, computeEnv } from './stage-config';

export const BUDGET_REFUSED = 'BudgetRefused';
export const GATE_PREFIX = 'Gate';

export function gateName(config: StageConfig): string {
  return `ceap-${config.stage}-gate`;
}

export function gateArn(config: StageConfig): string {
  return `arn:aws:lambda:${config.region}:${config.account}:function:${gateName(config)}`;
}

export interface GateFunctionProps {
  config: StageConfig;
  key: kms.IKey;
  table: dynamodb.ITableV2;
  code: lambda.Code;
  removalPolicy: RemovalPolicy;
}

/** GateFunction is the one budget check every state machine runs just before a Glue job, a copy or a heavy query. */
export class GateFunction extends Construct {
  readonly fn: lambda.Function;

  constructor(scope: Construct, id: string, props: GateFunctionProps) {
    super(scope, id);
    const name = gateName(props.config);
    const logGroup = new logs.LogGroup(this, 'Logs', { logGroupName: `/aws/lambda/${name}`, retention: logs.RetentionDays.ONE_MONTH, removalPolicy: props.removalPolicy });
    const role = new iam.Role(this, 'Role', { assumedBy: new iam.ServicePrincipal('lambda.amazonaws.com') });
    role.addToPolicy(new iam.PolicyStatement({ actions: ['logs:CreateLogStream', 'logs:PutLogEvents'], resources: [`${logGroup.logGroupArn}:*`] }));
    role.addToPolicy(new iam.PolicyStatement({
      actions: ['dynamodb:GetItem', 'dynamodb:Query', 'dynamodb:UpdateItem', 'dynamodb:TransactWriteItems', 'dynamodb:PutItem'],
      resources: [props.table.tableArn, `${props.table.tableArn}/index/*`],
    }));
    role.addToPolicy(new iam.PolicyStatement({ actions: ['kms:Decrypt', 'kms:Encrypt', 'kms:GenerateDataKey'], resources: [props.key.keyArn] }));
    Validations.of(role).acknowledge({
      id: 'AwsSolutions-IAM5',
      reason: 'The gate writes its own log streams, reads the units through the state table indexes, and X-Ray needs *.',
    });
    this.fn = new lambda.Function(this, 'Function', {
      functionName: name,
      runtime: lambda.Runtime.PROVIDED_AL2023,
      architecture: lambda.Architecture.ARM_64,
      handler: 'bootstrap',
      code: props.code,
      role,
      memorySize: 256,
      timeout: Duration.seconds(30),
      logGroup,
      tracing: lambda.Tracing.ACTIVE,
      environment: { CEAP_TABLE_NAME: props.table.tableName, CEAP_DATA_JOBS_USD: String(props.config.limits.dataJobsUsd), ...computeEnv(props.config) },
    });
  }
}

/** GateInput names one gated step. Values are JSONata expressions inside {% %} or plain values. */
export interface GateInput {
  step: string;
  job?: string;
  workers?: number | string;
  workerType?: string;
  executionClass?: string;
  timeoutMinutes: number | string;
  usd?: string;
  /** JSONata expression (without braces) for the run's own cap in USD; the gate refuses a larger reservation. */
  capUsd?: string;
  record?: { pk: string; sk: string };
}

function gatePayload(input: GateInput): Record<string, unknown> {
  return {
    op: 'reserve',
    unit: '{% $unit %}',
    step: input.step,
    ...(input.job ? { job: input.job } : {}),
    ...(input.workers !== undefined ? { workers: input.workers, workerType: input.workerType ?? 'G.1X' } : {}),
    ...(input.executionClass ? { executionClass: input.executionClass } : {}),
    timeoutMinutes: input.timeoutMinutes,
    ...(input.usd ? { usd: input.usd } : {}),
    ...(input.capUsd ? { capUsd: `{% ${input.capUsd} %}` } : {}),
    ...(input.record ? { record: { pk: `{% ${input.record.pk} %}`, sk: `{% ${input.record.sk} %}` } } : {}),
  };
}

/** gateState reserves the next step's largest cost and assigns $reservation; the input passes through unchanged. */
export function gateState(scope: Construct, id: string, gate: lambda.IFunction, input: GateInput): tasks.LambdaInvoke {
  return tasks.LambdaInvoke.jsonata(scope, `${GATE_PREFIX}${id}`, {
    lambdaFunction: gate,
    payload: sfn.TaskInput.fromObject(gatePayload(input)),
    taskTimeout: sfn.Timeout.duration(Duration.seconds(60)),
    assign: { reservation: '{% $states.result.Payload.reservation %}' },
    outputs: '{% $states.input %}',
  });
}

/** gateJson is gateState for a state machine written as plain JSONata JSON. */
export function gateJson(gate: string, input: GateInput, next: string, catchTo: string): Record<string, unknown> {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::lambda:invoke',
    Arguments: { FunctionName: gate, Payload: gatePayload(input) },
    Assign: { reservation: '{% $states.result.Payload.reservation %}' },
    Output: '{% $states.input %}',
    Retry: [{ ErrorEquals: ['Lambda.TooManyRequestsException', 'Lambda.ServiceException', 'Lambda.SdkClientException'], IntervalSeconds: 2, BackoffRate: 2, MaxAttempts: 3 }],
    Catch: [{ ErrorEquals: ['States.ALL'], Next: catchTo, Output: '{% $states.errorOutput %}' }],
    Next: next,
  };
}

/** gatedArgs are the Glue arguments that tie a run to its reservation and to the item that keeps its cost. */
export function gatedArgs(step: string, record?: { pk: string; sk: string }): Record<string, string> {
  return {
    '--reservation': '{% $reservation %}',
    '--cost_step': step,
    ...(record ? { '--cost_pk': `{% ${record.pk} %}`, '--cost_sk': `{% ${record.sk} %}` } : {}),
  };
}

/** settleJson settles a copy or a query with its estimate at the end of its state; a Glue run settles from its event. */
export function settleJson(gate: string, step: string, usd: string, next: string, record?: { pk: string; sk: string }): Record<string, unknown> {
  return {
    Type: 'Task',
    Resource: 'arn:aws:states:::lambda:invoke',
    Arguments: {
      FunctionName: gate,
      Payload: { op: 'settle', reservation: '{% $reservation %}', cost: usd, step, ...(record ? { record: { pk: `{% ${record.pk} %}`, sk: `{% ${record.sk} %}` } } : {}) },
    },
    Output: '{% $states.input %}',
    Retry: [{ ErrorEquals: ['States.ALL'], IntervalSeconds: 2, BackoffRate: 2, MaxAttempts: 3 }],
    Catch: [{ ErrorEquals: ['States.ALL'], Next: next, Output: '{% $states.input %}' }],
    Next: next,
  };
}
